package course

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Bank5y/keine/internal/auth"
)

const (
	// MaxProjectNameRunes is the maximum length of a custom exploration project name.
	MaxProjectNameRunes = 40
	summaryMaxRunes     = 100
)

var (
	// ErrInvalidProjectName: project name is blank or exceeds MaxProjectNameRunes.
	ErrInvalidProjectName = errors.New("invalid exploration project name")
	// ErrProjectNameTaken: the user already has a project with that name.
	ErrProjectNameTaken = errors.New("exploration project name already exists")
	// ErrDefaultProjectProtected: the built-in 「默认」 project cannot be renamed or deleted.
	ErrDefaultProjectProtected = errors.New("default exploration project is protected")
	// ErrCannotMoveExploration: course and paper explorations cannot be moved into free projects.
	ErrCannotMoveExploration = errors.New("only free explorations can be moved")
)

// ValidateProjectName normalizes whitespace and validates a custom project name.
func ValidateProjectName(raw string) (string, error) {
	s := strings.Join(strings.Fields(raw), " ")
	if s == "" || utf8.RuneCountInString(s) > MaxProjectNameRunes {
		return "", ErrInvalidProjectName
	}
	return s, nil
}

// CreateExplorationProject creates a new custom free-exploration project for viewer (#310).
func (s *Service) CreateExplorationProject(ctx context.Context, viewer auth.User, rawName string) (ExplorationProject, error) {
	name, err := ValidateProjectName(rawName)
	if err != nil {
		return ExplorationProject{}, err
	}
	var p ExplorationProject
	err = s.tx(ctx, func(tx pgx.Tx) error {
		// Ensure built-in 「默认」 exists first so naming a custom project 「默认」
		// hits the per-user unique name constraint cleanly.
		if _, err := ensureDefaultProject(ctx, tx, viewer.ID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `
			INSERT INTO exploration_projects (user_id, name, is_default)
			VALUES ($1, $2, false)
			RETURNING id, name, is_default, created_at, updated_at`,
			viewer.ID, name).Scan(&p.ID, &p.Name, &p.IsDefault, &p.CreatedAt, &p.UpdatedAt)
		if isUniqueViolation(err) {
			return ErrProjectNameTaken
		}
		return err
	})
	return p, err
}

// lockEditableProject locks viewer's custom project for update, returning
// ErrProjectNotFound if missing or ErrDefaultProjectProtected if it is 「默认」.
func lockEditableProject(ctx context.Context, tx pgx.Tx, userID, projectID int64) error {
	var isDefault bool
	err := tx.QueryRow(ctx, `
		SELECT is_default FROM exploration_projects
		WHERE id = $1 AND user_id = $2
		FOR UPDATE`, projectID, userID).Scan(&isDefault)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrProjectNotFound
	}
	if err != nil {
		return err
	}
	if isDefault {
		return ErrDefaultProjectProtected
	}
	return nil
}

// RenameExplorationProject renames one of viewer's custom projects (#310).
// The built-in 「默认」 project returns ErrDefaultProjectProtected.
func (s *Service) RenameExplorationProject(ctx context.Context, viewer auth.User, projectID int64, rawName string) (ExplorationProject, error) {
	name, err := ValidateProjectName(rawName)
	if err != nil {
		return ExplorationProject{}, err
	}
	var p ExplorationProject
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if err := lockEditableProject(ctx, tx, viewer.ID, projectID); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `
			UPDATE exploration_projects
			SET name = $3, updated_at = now()
			WHERE id = $1 AND user_id = $2
			RETURNING id, name, is_default, created_at, updated_at`,
			projectID, viewer.ID, name).Scan(&p.ID, &p.Name, &p.IsDefault, &p.CreatedAt, &p.UpdatedAt)
		if isUniqueViolation(err) {
			return ErrProjectNameTaken
		}
		return err
	})
	return p, err
}

// DeleteProjectResult summarizes a custom project deletion (#310).
type DeleteProjectResult struct {
	Moved            int64 `json:"moved"`
	DefaultProjectID int64 `json:"defaultProjectId"`
}

// DeleteExplorationProject deletes one of viewer's custom projects, moving any
// free explorations under it back to viewer's built-in 「默认」 project inside
// the same transaction without deleting any dialogues (#310, ADR 0019).
func (s *Service) DeleteExplorationProject(ctx context.Context, viewer auth.User, projectID int64) (DeleteProjectResult, error) {
	var res DeleteProjectResult
	err := s.tx(ctx, func(tx pgx.Tx) error {
		if err := lockEditableProject(ctx, tx, viewer.ID, projectID); err != nil {
			return err
		}
		def, err := ensureDefaultProject(ctx, tx, viewer.ID)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE explorations
			SET project_id = $1, updated_at = now()
			WHERE user_id = $2 AND project_id = $3`,
			def.ID, viewer.ID, projectID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			DELETE FROM exploration_projects
			WHERE id = $1 AND user_id = $2`, projectID, viewer.ID); err != nil {
			return err
		}
		res = DeleteProjectResult{Moved: tag.RowsAffected(), DefaultProjectID: def.ID}
		return nil
	})
	return res, err
}

// UpdateExploration atomically renames and/or moves one of viewer's free
// explorations inside a single transaction without altering its recent
// dialogue activity timestamp (#309, #310).
func (s *Service) UpdateExploration(ctx context.Context, viewer auth.User, explorationID int64, rawTitle *string, targetProjectID *int64) (ExplorationDetail, error) {
	if rawTitle == nil && targetProjectID == nil {
		return ExplorationDetail{}, ErrBadInput
	}
	var title string
	if rawTitle != nil {
		var err error
		title, err = ValidateExplorationTitle(*rawTitle)
		if err != nil {
			return ExplorationDetail{}, err
		}
	}
	if targetProjectID != nil && *targetProjectID <= 0 {
		return ExplorationDetail{}, ErrProjectNotFound
	}
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var curProjectID *int64
		err := tx.QueryRow(ctx, `
			SELECT project_id FROM explorations
			WHERE id = $1 AND user_id = $2
			FOR UPDATE`, explorationID, viewer.ID).Scan(&curProjectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrExplorationNotFound
		}
		if err != nil {
			return err
		}
		if curProjectID == nil {
			if targetProjectID != nil {
				return ErrCannotMoveExploration
			}
			return ErrCannotRenameExploration
		}
		if targetProjectID != nil {
			if _, err := resolveProject(ctx, tx, viewer.ID, *targetProjectID); err != nil {
				return err
			}
		}
		if rawTitle != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE explorations SET title = $3, updated_at = now()
				WHERE id = $1 AND user_id = $2`, explorationID, viewer.ID, title); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE exploration_nodes SET name = $2
				WHERE exploration_id = $1 AND kind = 'main'`, explorationID, title); err != nil {
				return err
			}
		}
		if targetProjectID != nil {
			if _, err := tx.Exec(ctx, `
				UPDATE explorations
				SET project_id = $3, updated_at = now()
				WHERE id = $1 AND user_id = $2`, explorationID, viewer.ID, *targetProjectID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return ExplorationDetail{}, err
	}
	return s.ExplorationDetail(ctx, viewer, explorationID)
}

// MoveExploration moves a free exploration into another of viewer's free
// projects without altering its recent dialogue activity timestamp (#310).
// Course and paper explorations return ErrCannotMoveExploration.
func (s *Service) MoveExploration(ctx context.Context, viewer auth.User, explorationID, targetProjectID int64) (ExplorationDetail, error) {
	return s.UpdateExploration(ctx, viewer, explorationID, nil, &targetProjectID)
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// ---- Sidebar 3-category project tree (#310) ----

// SidebarExploration is one compact exploration item in the sidebar tree.
type SidebarExploration struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Nodes     int       `json:"nodes"`
	ActiveAt  time.Time `json:"activeAt"`
	CreatedAt time.Time `json:"createdAt"`
}

// SidebarFreeProject is a free exploration project with its explorations.
type SidebarFreeProject struct {
	ExplorationProject
	Count        int                  `json:"count"`
	Explorations []SidebarExploration `json:"explorations"`
}

// SidebarCourseLesson is one lesson branch in the read-only course tree.
type SidebarCourseLesson struct {
	LessonID     int64                `json:"lessonId"`
	LessonKey    string               `json:"lessonKey"`
	Title        string               `json:"title"`
	Explorations []SidebarExploration `json:"explorations"`
}

// SidebarCourseProject is a course grouping in the read-only 3-level course tree.
type SidebarCourseProject struct {
	CourseID int64                 `json:"courseId"`
	Title    string                `json:"title"`
	Count    int                   `json:"count"`
	ActiveAt time.Time             `json:"activeAt"`
	Lessons  []SidebarCourseLesson `json:"lessons"`
}

// SidebarPaperProject is a paper grouping in the read-only 2-level paper tree.
type SidebarPaperProject struct {
	PaperID      int64                `json:"paperId"`
	Title        string               `json:"title"`
	Count        int                  `json:"count"`
	ActiveAt     time.Time            `json:"activeAt"`
	Explorations []SidebarExploration `json:"explorations"`
}

// SidebarProjects bundles all three project categories for the 「探索」 sidebar (#310).
type SidebarProjects struct {
	Free    []SidebarFreeProject   `json:"free"`
	Courses []SidebarCourseProject `json:"courses"`
	Papers  []SidebarPaperProject  `json:"papers"`
}

// ExplorationSidebar returns viewer's free projects, read-only course tree
// (course -> lesson -> explorations), and read-only paper tree (paper -> explorations).
func (s *Service) ExplorationSidebar(ctx context.Context, viewer auth.User) (SidebarProjects, error) {
	if _, err := ensureDefaultProject(ctx, s.db, viewer.ID); err != nil {
		return SidebarProjects{}, err
	}
	out := SidebarProjects{
		Free:    []SidebarFreeProject{},
		Courses: []SidebarCourseProject{},
		Papers:  []SidebarPaperProject{},
	}

	// 1. Load all free projects (default first, then by id ASC).
	projRows, err := s.db.Query(ctx, `
		SELECT id, name, is_default, created_at, updated_at
		FROM exploration_projects
		WHERE user_id = $1
		ORDER BY is_default DESC, id ASC`, viewer.ID)
	if err != nil {
		return SidebarProjects{}, err
	}
	defer projRows.Close()
	freeIdx := map[int64]int{}
	for projRows.Next() {
		var fp SidebarFreeProject
		if err := projRows.Scan(&fp.ID, &fp.Name, &fp.IsDefault, &fp.CreatedAt, &fp.UpdatedAt); err != nil {
			return SidebarProjects{}, err
		}
		fp.Explorations = []SidebarExploration{}
		freeIdx[fp.ID] = len(out.Free)
		out.Free = append(out.Free, fp)
	}
	if err := projRows.Err(); err != nil {
		return SidebarProjects{}, err
	}

	// 2. Load all of viewer's explorations with source metadata in active_at DESC order.
	expRows, err := s.db.Query(ctx, `
		SELECT e.id,
		       coalesce(e.course_id, 0),
		       coalesce(c.title, ''),
		       coalesce(l.id, 0),
		       e.lesson_key,
		       coalesce(l.title, ''),
		       coalesce(ch.position, 999999),
		       coalesce(l.position, 999999),
		       coalesce(e.paper_id, 0),
		       coalesce(p.title, ''),
		       coalesce(e.project_id, 0),
		       e.title,
		       GREATEST((SELECT count(*) FROM exploration_nodes n WHERE n.exploration_id = e.id) - 1, 0),
		       e.active_at,
		       e.created_at
		FROM explorations e
		LEFT JOIN courses c ON c.id = e.course_id
		LEFT JOIN lessons l ON l.course_id = e.course_id AND l.key = e.lesson_key
		LEFT JOIN chapters ch ON ch.id = l.chapter_id
		LEFT JOIN papers p ON p.id = e.paper_id
		WHERE e.user_id = $1
		ORDER BY e.active_at DESC, e.id DESC`, viewer.ID)
	if err != nil {
		return SidebarProjects{}, err
	}
	defer expRows.Close()

	type lessonOrder struct {
		chPos int
		lPos  int
		item  SidebarCourseLesson
	}
	type courseBuild struct {
		proj      SidebarCourseProject
		lessonIdx map[string]int
		lessons   []lessonOrder
	}
	coursesByID := map[int64]*courseBuild{}
	var courseOrder []int64
	papersByID := map[int64]*SidebarPaperProject{}
	var paperOrder []int64

	for expRows.Next() {
		var (
			id, courseID, lessonID, paperID, projectID int64
			courseTitle, lessonKey, lessonTitle        string
			chPos, lPos                                int
			paperTitle, title                          string
			nodes                                      int
			activeAt, createdAt                        time.Time
		)
		if err := expRows.Scan(
			&id, &courseID, &courseTitle, &lessonID, &lessonKey, &lessonTitle,
			&chPos, &lPos, &paperID, &paperTitle, &projectID, &title, &nodes, &activeAt, &createdAt,
		); err != nil {
			return SidebarProjects{}, err
		}
		item := SidebarExploration{ID: id, Title: title, Nodes: nodes, ActiveAt: activeAt, CreatedAt: createdAt}
		switch {
		case projectID != 0:
			if idx, ok := freeIdx[projectID]; ok {
				out.Free[idx].Explorations = append(out.Free[idx].Explorations, item)
				out.Free[idx].Count++
			}
		case paperID != 0:
			pb, ok := papersByID[paperID]
			if !ok {
				pb = &SidebarPaperProject{
					PaperID:      paperID,
					Title:        paperTitle,
					ActiveAt:     activeAt,
					Explorations: []SidebarExploration{},
				}
				papersByID[paperID] = pb
				paperOrder = append(paperOrder, paperID)
			}
			pb.Explorations = append(pb.Explorations, item)
			pb.Count++
		case courseID != 0:
			cb, ok := coursesByID[courseID]
			if !ok {
				cb = &courseBuild{
					proj: SidebarCourseProject{
						CourseID: courseID,
						Title:    courseTitle,
						ActiveAt: activeAt,
					},
					lessonIdx: map[string]int{},
				}
				coursesByID[courseID] = cb
				courseOrder = append(courseOrder, courseID)
			}
			lIdx, ok := cb.lessonIdx[lessonKey]
			if !ok {
				lTitle := lessonTitle
				if lTitle == "" {
					lTitle = lessonKey
				}
				if lTitle == "" {
					lTitle = "原讲已移除"
				}
				lIdx = len(cb.lessons)
				cb.lessonIdx[lessonKey] = lIdx
				cb.lessons = append(cb.lessons, lessonOrder{
					chPos: chPos,
					lPos:  lPos,
					item: SidebarCourseLesson{
						LessonID:     lessonID,
						LessonKey:    lessonKey,
						Title:        lTitle,
						Explorations: []SidebarExploration{},
					},
				})
			}
			cb.lessons[lIdx].item.Explorations = append(cb.lessons[lIdx].item.Explorations, item)
			cb.proj.Count++
		}
	}
	if err := expRows.Err(); err != nil {
		return SidebarProjects{}, err
	}

	for _, cid := range courseOrder {
		cb := coursesByID[cid]
		slices.SortStableFunc(cb.lessons, func(a, b lessonOrder) int {
			if c := cmp.Compare(a.chPos, b.chPos); c != 0 {
				return c
			}
			if c := cmp.Compare(a.lPos, b.lPos); c != 0 {
				return c
			}
			return cmp.Compare(a.item.LessonKey, b.item.LessonKey)
		})
		cb.proj.Lessons = make([]SidebarCourseLesson, len(cb.lessons))
		for i, lo := range cb.lessons {
			cb.proj.Lessons[i] = lo.item
		}
		out.Courses = append(out.Courses, cb.proj)
	}
	for _, pid := range paperOrder {
		out.Papers = append(out.Papers, *papersByID[pid])
	}
	return out, nil
}

// ---- Project homepage & in-project search (#310) ----

// ProjectLessonFilter is one lesson option in a course project's filter bar.
type ProjectLessonFilter struct {
	LessonID  int64  `json:"lessonId"`
	LessonKey string `json:"lessonKey"`
	Title     string `json:"title"`
	Count     int    `json:"count"`
}

// ProjectExplorationItem is one exploration card on a project homepage.
type ProjectExplorationItem struct {
	ID           int64             `json:"id"`
	Source       ExplorationSource `json:"source"`
	Title        string            `json:"title"`
	Summary      string            `json:"summary"`
	Quote        string            `json:"quote,omitempty"`
	LessonID     int64             `json:"lessonId,omitempty"`
	LessonKey    string            `json:"lessonKey,omitempty"`
	LessonTitle  string            `json:"lessonTitle,omitempty"`
	ProjectID    int64             `json:"projectId,omitempty"`
	ProjectName  string            `json:"projectName,omitempty"`
	Nodes        int               `json:"nodes"`
	Turns        int               `json:"turns"`
	ActiveAt     time.Time         `json:"activeAt"`
	CreatedAt    time.Time         `json:"createdAt"`
	MatchExcerpt string            `json:"matchExcerpt,omitempty"`
}

// ProjectOverview is the full data for a free, course, or paper project homepage (#310).
type ProjectOverview struct {
	Kind         ExplorationSource        `json:"kind"`
	ID           int64                    `json:"id"`
	Title        string                   `json:"title"`
	IsDefault    bool                     `json:"isDefault,omitempty"`
	OriginHref   string                   `json:"originHref,omitempty"`
	TotalCount   int                      `json:"totalCount"`
	Lessons      []ProjectLessonFilter    `json:"lessons,omitempty"`
	Explorations []ProjectExplorationItem `json:"explorations"`
}

// escapeLike escapes SQL LIKE metacharacters so user search queries are literal.
func escapeLike(q string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(q) + "%"
}

func clipExcerpt(s string, maxRunes int) string {
	clean := strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(clean) <= maxRunes {
		return clean
	}
	return string([]rune(clean)[:maxRunes]) + "…"
}

// buildMatchExcerpt extracts a readable snippet centered around the first
// case-insensitive match of query in candidate texts.
func buildMatchExcerpt(query string, texts ...string) string {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return ""
	}
	for _, raw := range texts {
		clean := strings.Join(strings.Fields(raw), " ")
		if clean == "" {
			continue
		}
		lower := strings.ToLower(clean)
		idx := strings.Index(lower, q)
		if idx < 0 {
			continue
		}
		// Compute rune window around the byte index.
		prefixRunes := utf8.RuneCountInString(lower[:idx])
		runes := []rune(clean)
		qRunes := utf8.RuneCountInString(q)
		start := max(0, prefixRunes-28)
		end := min(len(runes), prefixRunes+qRunes+52)
		var b strings.Builder
		if start > 0 {
			b.WriteString("…")
		}
		b.WriteString(string(runes[start:end]))
		if end < len(runes) {
			b.WriteString("…")
		}
		return b.String()
	}
	return ""
}

// ProjectOverview returns the homepage data for one free, course, or paper
// project, with optional in-project search (matching title, anchored quote,
// or dialogue turns) and optional course lesson filter (#310).
func (s *Service) ProjectOverview(ctx context.Context, viewer auth.User, kind ExplorationSource, id int64, query, lessonKey string) (ProjectOverview, error) {
	q := strings.TrimSpace(query)
	lessonKey = strings.TrimSpace(lessonKey)

	out := ProjectOverview{
		Kind:         kind,
		ID:           id,
		Explorations: []ProjectExplorationItem{},
	}

	var whereCol string
	switch kind {
	case SourceFree:
		p, err := resolveProject(ctx, s.db, viewer.ID, id)
		if err != nil {
			return ProjectOverview{}, err
		}
		out.Title = p.Name
		out.IsDefault = p.IsDefault
		whereCol = "e.project_id"
	case SourceCourse:
		var title string
		err := s.db.QueryRow(ctx, `
			SELECT c.title FROM courses c
			WHERE c.id = $1 AND EXISTS (
				SELECT 1 FROM explorations e WHERE e.course_id = c.id AND e.user_id = $2
			)`, id, viewer.ID).Scan(&title)
		if errors.Is(err, pgx.ErrNoRows) {
			return ProjectOverview{}, ErrProjectNotFound
		}
		if err != nil {
			return ProjectOverview{}, err
		}
		out.Title = title
		out.OriginHref = "/courses/" + strconv.FormatInt(id, 10)
		whereCol = "e.course_id"
	case SourcePaper:
		var title string
		err := s.db.QueryRow(ctx, `
			SELECT p.title FROM papers p
			WHERE p.id = $1 AND EXISTS (
				SELECT 1 FROM explorations e WHERE e.paper_id = p.id AND e.user_id = $2
			)`, id, viewer.ID).Scan(&title)
		if errors.Is(err, pgx.ErrNoRows) {
			return ProjectOverview{}, ErrProjectNotFound
		}
		if err != nil {
			return ProjectOverview{}, err
		}
		out.Title = title
		out.OriginHref = "/papers/" + strconv.FormatInt(id, 10) + "/read"
		whereCol = "e.paper_id"
	default:
		return ProjectOverview{}, ErrBadInput
	}

	// For courses, always return the full lesson filter list across the course's explorations.
	if kind == SourceCourse {
		lRows, err := s.db.Query(ctx, `
			SELECT coalesce(l.id, 0),
			       e.lesson_key,
			       coalesce(l.title, ''),
			       coalesce(ch.position, 999999),
			       coalesce(l.position, 999999),
			       COUNT(e.id)
			FROM explorations e
			LEFT JOIN lessons l ON l.course_id = e.course_id AND l.key = e.lesson_key
			LEFT JOIN chapters ch ON ch.id = l.chapter_id
			WHERE e.user_id = $1 AND e.course_id = $2
			GROUP BY l.id, e.lesson_key, l.title, ch.position, l.position
			ORDER BY coalesce(ch.position, 999999) ASC, coalesce(l.position, 999999) ASC, e.lesson_key ASC`,
			viewer.ID, id)
		if err != nil {
			return ProjectOverview{}, err
		}
		defer lRows.Close()
		out.Lessons = []ProjectLessonFilter{}
		for lRows.Next() {
			var lf ProjectLessonFilter
			var chPos, lPos int
			if err := lRows.Scan(&lf.LessonID, &lf.LessonKey, &lf.Title, &chPos, &lPos, &lf.Count); err != nil {
				return ProjectOverview{}, err
			}
			if lf.Title == "" {
				lf.Title = lf.LessonKey
			}
			if lf.Title == "" {
				lf.Title = "原讲已移除"
			}
			out.TotalCount += lf.Count
			out.Lessons = append(out.Lessons, lf)
		}
		if err := lRows.Err(); err != nil {
			return ProjectOverview{}, err
		}
	} else {
		if err := s.db.QueryRow(ctx, `SELECT COUNT(*) FROM explorations e WHERE e.user_id = $1 AND `+whereCol+` = $2`, viewer.ID, id).Scan(&out.TotalCount); err != nil {
			return ProjectOverview{}, err
		}
	}

	// Build exploration query with optional lesson filter and full-text ILIKE search
	// across title, quote, and dialogue turns (question text/attachments + reply).
	args := []any{viewer.ID, id}
	where := "e.user_id = $1 AND " + whereCol + " = $2"
	if kind == SourceCourse && lessonKey != "" {
		args = append(args, lessonKey)
		where += " AND e.lesson_key = $" + strconv.Itoa(len(args))
	}
	pat := ""
	if q != "" {
		pat = escapeLike(q)
		args = append(args, pat)
		pIdx := "$" + strconv.Itoa(len(args))
		where += ` AND (
			e.title ILIKE ` + pIdx + ` ESCAPE '\'
			OR e.quote ILIKE ` + pIdx + ` ESCAPE '\'
			OR e.translated ILIKE ` + pIdx + ` ESCAPE '\'
			OR e.concept ILIKE ` + pIdx + ` ESCAPE '\'
			OR EXISTS (
				SELECT 1 FROM exploration_nodes n
				JOIN exploration_turns t ON t.node_id = n.id
				WHERE n.exploration_id = e.id
				  AND (
					coalesce(t.question->>'text', '') ILIKE ` + pIdx + ` ESCAPE '\'
					OR EXISTS (
						SELECT 1 FROM jsonb_array_elements(coalesce(t.question->'attachments', '[]'::jsonb)) att
						WHERE coalesce(att->>'text', '') ILIKE ` + pIdx + ` ESCAPE '\'
					)
					OR t.reply ILIKE ` + pIdx + ` ESCAPE '\'
				  )
			)
		)`
	}

	sqlQuery := `
		SELECT e.id,
		       coalesce(e.course_id, 0),
		       coalesce(l.id, 0),
		       e.lesson_key,
		       coalesce(l.title, ''),
		       coalesce(e.paper_id, 0),
		       coalesce(e.project_id, 0),
		       coalesce(ep.name, ''),
		       e.title,
		       e.quote,
		       e.translated,
		       e.concept,
		       coalesce((
		           SELECT coalesce(t.question->>'text', '')
		           FROM exploration_turns t
		           JOIN exploration_nodes n ON n.id = t.node_id
		           WHERE n.exploration_id = e.id AND n.kind = 'main'
		           ORDER BY t.id ASC
		           LIMIT 1
		       ), ''),
		       GREATEST((SELECT count(*) FROM exploration_nodes n WHERE n.exploration_id = e.id) - 1, 0),
		       (SELECT count(*) FROM exploration_turns t JOIN exploration_nodes n ON n.id = t.node_id WHERE n.exploration_id = e.id),
		       e.active_at,
		       e.created_at
		FROM explorations e
		LEFT JOIN lessons l ON l.course_id = e.course_id AND l.key = e.lesson_key
		LEFT JOIN exploration_projects ep ON ep.id = e.project_id
		WHERE ` + where + `
		ORDER BY e.active_at DESC, e.id DESC`

	rows, err := s.db.Query(ctx, sqlQuery, args...)
	if err != nil {
		return ProjectOverview{}, err
	}
	defer rows.Close()

	var matchedIDs []int64
	for rows.Next() {
		var (
			item                        ProjectExplorationItem
			courseID, paperID           int64
			translated, concept, firstQ string
		)
		if err := rows.Scan(
			&item.ID, &courseID, &item.LessonID, &item.LessonKey, &item.LessonTitle,
			&paperID, &item.ProjectID, &item.ProjectName,
			&item.Title, &item.Quote, &translated, &concept, &firstQ,
			&item.Nodes, &item.Turns, &item.ActiveAt, &item.CreatedAt,
		); err != nil {
			return ProjectOverview{}, err
		}
		item.Source = explorationSource(courseID, paperID, item.ProjectID)
		switch item.Source {
		case SourceFree:
			item.Summary = clipExcerpt(firstQ, summaryMaxRunes)
		default:
			if concept != "" {
				item.Summary = clipExcerpt(concept, summaryMaxRunes)
			} else if item.Quote != "" {
				item.Summary = clipExcerpt(item.Quote, summaryMaxRunes)
			}
		}
		if q != "" {
			if ex := buildMatchExcerpt(q, item.Quote, translated, concept, firstQ); ex != "" {
				item.MatchExcerpt = ex
			} else if !strings.Contains(strings.ToLower(item.Title), strings.ToLower(q)) {
				matchedIDs = append(matchedIDs, item.ID)
			}
		}
		out.Explorations = append(out.Explorations, item)
	}
	if err := rows.Err(); err != nil {
		return ProjectOverview{}, err
	}

	// For items matched inside deeper dialogue turns or question attachments,
	// pull one matching turn excerpt.
	if q != "" && len(matchedIDs) > 0 {
		mRows, err := s.db.Query(ctx, `
			SELECT DISTINCT ON (n.exploration_id)
			       n.exploration_id,
			       coalesce(t.question->>'text', ''),
			       coalesce((
			           SELECT att->>'text'
			           FROM jsonb_array_elements(coalesce(t.question->'attachments', '[]'::jsonb)) att
			           WHERE coalesce(att->>'text', '') ILIKE $2 ESCAPE '\'
			           LIMIT 1
			       ), ''),
			       t.reply
			FROM exploration_nodes n
			JOIN exploration_turns t ON t.node_id = n.id
			WHERE n.exploration_id = ANY($1)
			  AND (
				coalesce(t.question->>'text', '') ILIKE $2 ESCAPE '\'
				OR EXISTS (
					SELECT 1 FROM jsonb_array_elements(coalesce(t.question->'attachments', '[]'::jsonb)) att
					WHERE coalesce(att->>'text', '') ILIKE $2 ESCAPE '\'
				)
				OR t.reply ILIKE $2 ESCAPE '\'
			  )
			ORDER BY n.exploration_id, t.id DESC`, matchedIDs, pat)
		if err != nil {
			return ProjectOverview{}, err
		}
		defer mRows.Close()
		excerpts := map[int64]string{}
		for mRows.Next() {
			var eid int64
			var qText, attText, reply string
			if err := mRows.Scan(&eid, &qText, &attText, &reply); err != nil {
				return ProjectOverview{}, err
			}
			excerpts[eid] = buildMatchExcerpt(q, qText, attText, reply)
		}
		if err := mRows.Err(); err != nil {
			return ProjectOverview{}, err
		}
		for i := range out.Explorations {
			if out.Explorations[i].MatchExcerpt == "" {
				out.Explorations[i].MatchExcerpt = excerpts[out.Explorations[i].ID]
			}
		}
	}

	return out, nil
}

package course

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/Bank5y/keine/internal/auth"
)

// ExplorationSource names what an exploration belongs to: a course lesson,
// a paper, or a free exploration project (#309, ADR 0019).
type ExplorationSource string

const (
	SourceCourse ExplorationSource = "course"
	SourcePaper  ExplorationSource = "paper"
	SourceFree   ExplorationSource = "free"
)

const (
	// DefaultProjectName is the name of every user's built-in immutable
	// free-exploration project.
	DefaultProjectName = "默认"
	// MaxExplorationTitleRunes is the maximum length of a manually renamed
	// free exploration title.
	MaxExplorationTitleRunes = 80
	freeTitleTruncateRunes   = 40
	DefaultRecentLimit       = 5
	MaxRecentLimit           = 20
)

var (
	// ErrProjectNotFound: the exploration project does not exist for this user.
	ErrProjectNotFound = errors.New("exploration project not found")
	// ErrDefaultProjectProtected: the built-in 「默认」 project cannot be renamed or deleted.
	ErrDefaultProjectProtected = errors.New("default exploration project is protected")
	// ErrInvalidTitle: the exploration title is empty or exceeds MaxExplorationTitleRunes.
	ErrInvalidTitle = errors.New("invalid exploration title")
	// ErrCannotRenameExploration: only free explorations support manual renaming.
	ErrCannotRenameExploration = errors.New("only free explorations can be renamed")
)

// ExplorationProject is one user's free-exploration project (#309, ADR 0019).
type ExplorationProject struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	IsDefault bool      `json:"isDefault"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// RecentExploration is one entry in the 「最近探索」 sidebar list (#309):
// spans free, course, and paper explorations ordered by recent dialogue
// activity (creation or new turn) descending.
type RecentExploration struct {
	ID          int64             `json:"id"`
	Source      ExplorationSource `json:"source"`
	Title       string            `json:"title"`
	CourseID    int64             `json:"courseId,omitempty"`
	CourseTitle string            `json:"courseTitle,omitempty"`
	LessonID    int64             `json:"lessonId,omitempty"`
	LessonTitle string            `json:"lessonTitle,omitempty"`
	PaperID     int64             `json:"paperId,omitempty"`
	PaperTitle  string            `json:"paperTitle,omitempty"`
	ProjectID   int64             `json:"projectId,omitempty"`
	ProjectName string            `json:"projectName,omitempty"`
	Nodes       int               `json:"nodes"`
	ActiveAt    time.Time         `json:"activeAt"`
	CreatedAt   time.Time         `json:"createdAt"`
}

func explorationSource(courseID, paperID, projectID int64) ExplorationSource {
	switch {
	case projectID != 0:
		return SourceFree
	case paperID != 0:
		return SourcePaper
	default:
		return SourceCourse
	}
}

// FreeExplorationTitle derives the initial title of a free exploration by
// normalizing whitespace and truncating the first question (ADR 0019).
func FreeExplorationTitle(questionText string) string {
	s := strings.Join(strings.Fields(questionText), " ")
	if s == "" {
		return "新探索"
	}
	if utf8.RuneCountInString(s) <= freeTitleTruncateRunes {
		return s
	}
	return string([]rune(s)[:freeTitleTruncateRunes]) + "…"
}

// ValidateExplorationTitle normalizes and validates a free exploration title.
func ValidateExplorationTitle(raw string) (string, error) {
	s := strings.Join(strings.Fields(raw), " ")
	if s == "" || utf8.RuneCountInString(s) > MaxExplorationTitleRunes {
		return "", ErrInvalidTitle
	}
	return s, nil
}

type execQuerier interface {
	querier
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
}

// EnsureDefaultProject returns viewer's built-in immutable 「默认」 project,
// creating it lazily on first use.
func (s *Service) EnsureDefaultProject(ctx context.Context, viewer auth.User) (ExplorationProject, error) {
	return ensureDefaultProject(ctx, s.db, viewer.ID)
}

func ensureDefaultProject(ctx context.Context, q execQuerier, userID int64) (ExplorationProject, error) {
	var p ExplorationProject
	err := q.QueryRow(ctx, `
		SELECT id, name, is_default, created_at, updated_at
		FROM exploration_projects
		WHERE user_id = $1 AND is_default = true`, userID).
		Scan(&p.ID, &p.Name, &p.IsDefault, &p.CreatedAt, &p.UpdatedAt)
	if err == nil {
		return p, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return ExplorationProject{}, err
	}
	if _, err := q.Exec(ctx, `
		INSERT INTO exploration_projects (user_id, name, is_default)
		VALUES ($1, $2, true)
		ON CONFLICT (user_id) WHERE is_default DO NOTHING`, userID, DefaultProjectName); err != nil {
		return ExplorationProject{}, err
	}
	err = q.QueryRow(ctx, `
		SELECT id, name, is_default, created_at, updated_at
		FROM exploration_projects
		WHERE user_id = $1 AND is_default = true`, userID).
		Scan(&p.ID, &p.Name, &p.IsDefault, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

func resolveProject(ctx context.Context, q execQuerier, userID, projectID int64) (ExplorationProject, error) {
	if projectID == 0 {
		return ensureDefaultProject(ctx, q, userID)
	}
	if projectID < 0 {
		return ExplorationProject{}, ErrProjectNotFound
	}
	var p ExplorationProject
	err := q.QueryRow(ctx, `
		SELECT id, name, is_default, created_at, updated_at
		FROM exploration_projects
		WHERE id = $1 AND user_id = $2`, projectID, userID).
		Scan(&p.ID, &p.Name, &p.IsDefault, &p.CreatedAt, &p.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExplorationProject{}, ErrProjectNotFound
	}
	return p, err
}

// CheckExplorationProject verifies that projectID (when non-zero) belongs to
// viewer; when projectID is 0 it returns nil (meaning the built-in 「默认」
// project will be used).
func (s *Service) CheckExplorationProject(ctx context.Context, viewer auth.User, projectID int64) error {
	if projectID == 0 {
		return nil
	}
	_, err := resolveProject(ctx, s.db, viewer.ID, projectID)
	return err
}

// CreateFreeExploration persists a new free exploration (and its empty main
// node) in the viewer's chosen project or built-in 「默认」 project when
// projectID == 0. The first turn is persisted once its background run settles
// via AddFirstTurn (#309, ADR 0019).
func (s *Service) CreateFreeExploration(ctx context.Context, viewer auth.User, projectID int64, firstQuestion Question) (ExplorationDetail, int64, error) {
	if utf8.RuneCountInString(firstQuestion.Text) > maxQuestion {
		return ExplorationDetail{}, 0, ErrQuestionTooLong
	}
	if !firstQuestion.valid() {
		return ExplorationDetail{}, 0, ErrBadInput
	}
	title := FreeExplorationTitle(firstQuestion.Text)
	var d ExplorationDetail
	var mainNodeID int64
	err := s.tx(ctx, func(tx pgx.Tx) error {
		proj, err := resolveProject(ctx, tx, viewer.ID, projectID)
		if err != nil {
			return err
		}
		d = ExplorationDetail{
			Source:      SourceFree,
			ProjectID:   proj.ID,
			ProjectName: proj.Name,
			State:       ExplorationAttached,
			Title:       title,
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO explorations (user_id, project_id, quote, title, concept, explanation, snapshot)
			VALUES ($1, $2, '', $3, '', '', '{}'::jsonb)
			RETURNING id, created_at, active_at`,
			viewer.ID, proj.ID, title).Scan(&d.ID, &d.CreatedAt, &d.ActiveAt); err != nil {
			return err
		}
		n := Node{Kind: NodeMain, Name: title, Turns: []Turn{}}
		if err := tx.QueryRow(ctx, `
			INSERT INTO exploration_nodes (exploration_id, kind, name)
			VALUES ($1, 'main', $2)
			RETURNING id, created_at`,
			d.ID, title).Scan(&n.ID, &n.CreatedAt); err != nil {
			return err
		}
		mainNodeID = n.ID
		d.Nodes = []Node{n}
		return nil
	})
	return d, mainNodeID, err
}

// AddFirstTurn persists the initial turn on a free exploration's main node.
func (s *Service) AddFirstTurn(ctx context.Context, viewer auth.User, explorationID, mainNodeID int64, in NewTurn) (Turn, error) {
	var t Turn
	err := s.tx(ctx, func(tx pgx.Tx) error {
		var kind NodeKind
		var projectID *int64
		err := tx.QueryRow(ctx, `
			SELECT n.kind, e.project_id
			FROM exploration_nodes n
			JOIN explorations e ON e.id = n.exploration_id
			WHERE n.id = $1 AND e.id = $2 AND e.user_id = $3
			FOR UPDATE OF n`, mainNodeID, explorationID, viewer.ID).Scan(&kind, &projectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNodeNotFound
		}
		if err != nil {
			return err
		}
		if kind != NodeMain || projectID == nil {
			return ErrBadInput
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM exploration_turns WHERE node_id = $1)`, mainNodeID).Scan(&exists); err != nil {
			return err
		}
		if exists {
			return ErrNotLastTurn
		}
		t, err = insertTurn(ctx, tx, viewer.ID, explorationID, mainNodeID, nil, in)
		return err
	})
	return t, err
}

// RenameExploration manually renames one of the viewer's free explorations
// without altering its recent dialogue activity timestamp (#309).
func (s *Service) RenameExploration(ctx context.Context, viewer auth.User, id int64, rawTitle string) (ExplorationDetail, error) {
	title, err := ValidateExplorationTitle(rawTitle)
	if err != nil {
		return ExplorationDetail{}, err
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		var projectID *int64
		err := tx.QueryRow(ctx, `
			SELECT project_id FROM explorations
			WHERE id = $1 AND user_id = $2
			FOR UPDATE`, id, viewer.ID).Scan(&projectID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrExplorationNotFound
		}
		if err != nil {
			return err
		}
		if projectID == nil {
			return ErrCannotRenameExploration
		}
		if _, err := tx.Exec(ctx, `
			UPDATE explorations SET title = $3, updated_at = now()
			WHERE id = $1 AND user_id = $2`, id, viewer.ID, title); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE exploration_nodes SET name = $2
			WHERE exploration_id = $1 AND kind = 'main'`, id, title)
		return err
	})
	if err != nil {
		return ExplorationDetail{}, err
	}
	return s.ExplorationDetail(ctx, viewer, id)
}

// RecentExplorations lists viewer's most recently active explorations across
// free, course, and paper sources, ordered by active_at descending (#309).
func (s *Service) RecentExplorations(ctx context.Context, viewer auth.User, limit int) ([]RecentExploration, error) {
	if limit <= 0 {
		limit = DefaultRecentLimit
	}
	if limit > MaxRecentLimit {
		limit = MaxRecentLimit
	}
	rows, err := s.db.Query(ctx, `
		SELECT e.id,
		       coalesce(e.course_id, 0),
		       coalesce(c.title, ''),
		       coalesce(l.id, 0),
		       coalesce(l.title, ''),
		       coalesce(e.paper_id, 0),
		       coalesce(p.title, ''),
		       coalesce(e.project_id, 0),
		       coalesce(ep.name, ''),
		       e.title,
		       GREATEST((SELECT count(*) FROM exploration_nodes n WHERE n.exploration_id = e.id) - 1, 0),
		       e.active_at,
		       e.created_at
		FROM explorations e
		LEFT JOIN courses c ON c.id = e.course_id
		LEFT JOIN lessons l ON l.course_id = e.course_id AND l.key = e.lesson_key
		LEFT JOIN papers p ON p.id = e.paper_id
		LEFT JOIN exploration_projects ep ON ep.id = e.project_id
		WHERE e.user_id = $1
		ORDER BY e.active_at DESC, e.id DESC
		LIMIT $2`, viewer.ID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []RecentExploration{}
	for rows.Next() {
		var r RecentExploration
		if err := rows.Scan(
			&r.ID, &r.CourseID, &r.CourseTitle, &r.LessonID, &r.LessonTitle,
			&r.PaperID, &r.PaperTitle, &r.ProjectID, &r.ProjectName,
			&r.Title, &r.Nodes, &r.ActiveAt, &r.CreatedAt,
		); err != nil {
			return nil, err
		}
		r.Source = explorationSource(r.CourseID, r.PaperID, r.ProjectID)
		out = append(out, r)
	}
	return out, rows.Err()
}

package paper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrNotFound is a paper not in the library.
var ErrNotFound = errors.New("paper not found")

// ErrBadPosition is a reading position that is no sentence id.
var ErrBadPosition = errors.New("not a sentence")

// Service keeps the paper library.
type Service struct {
	db     *pgxpool.Pool
	source Source
	// sent are the translation units with the model now
	sent inFlight
}

func NewService(db *pgxpool.Pool, source Source) *Service {
	return &Service{db: db, source: source}
}

// Summary is a paper as the library lists it.
type Summary struct {
	ID      int64  `json:"id"`
	ArxivID string `json:"arxivId"`
	Title   string `json:"title"`
	// TranslatedTitle is the title in Simplified Chinese ('' until made)
	TranslatedTitle string    `json:"translatedTitle"`
	Authors         []string  `json:"authors"`
	Category        Category  `json:"category"`
	Licence         string    `json:"licence"`
	LicenceName     string    `json:"licenceName"`
	Sharing         Sharing   `json:"sharing"`
	Submitted       time.Time `json:"submittedAt"`
	Added           time.Time `json:"addedAt"`
	Withdrawn       bool      `json:"withdrawn"`
	// Difficulty is the overall difficulty of the assessment the reader
	// sees (#289), 0 before there is one
	Difficulty int `json:"difficulty"`
}

// Detail is a paper as its card shows it.
type Detail struct {
	Summary
	Abstract   string     `json:"abstract"`
	Categories []Category `json:"categories"`
	Comments   string     `json:"comments"`
	JournalRef string     `json:"journalRef"`
	DOI        string     `json:"doi"`
	ReportNo   string     `json:"reportNo"`
	Versions   []Version  `json:"versions"`
	Version    int        `json:"version"`
	Mine       bool       `json:"mine"`
	Reading    Reading    `json:"reading"`
}

// Reading is a reader's reading of a paper: marked read or not, and the
// sentence they got to (empty before they opened it).
type Reading struct {
	Read     bool   `json:"read"`
	Position string `json:"position"`
}

// Add puts the paper input names in the library, or finds it there, and in
// the reader's papers. created tells whether it is new to the library.
func (s *Service) Add(ctx context.Context, userID int64, input string) (id int64, created bool, err error) {
	arxivID, err := ParseID(input)
	if err != nil {
		return 0, false, err
	}
	err = s.db.QueryRow(ctx, "SELECT id FROM papers WHERE arxiv_id = $1", arxivID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		var m Meta
		if m, err = s.source.Meta(ctx, arxivID); err != nil {
			return 0, false, err
		}
		if id, created, err = s.insert(ctx, userID, arxivID, m); err != nil {
			return 0, false, err
		}
		if created && SharingOf(m.Licence) != Personal {
			// the shared text comes in at once; a personal copy waits
			// until its reader asks to read
			if _, err = s.db.Exec(ctx, "INSERT INTO paper_texts (paper_id) VALUES ($1) ON CONFLICT DO NOTHING", id); err != nil {
				return 0, false, err
			}
		}
	} else if err != nil {
		return 0, false, err
	}
	_, err = s.db.Exec(ctx, `
		INSERT INTO paper_readers (user_id, paper_id, added_at) VALUES ($1, $2, now())
		ON CONFLICT (user_id, paper_id) DO UPDATE SET added_at = coalesce(paper_readers.added_at, now())`, userID, id)
	return id, created, err
}

func (s *Service) insert(ctx context.Context, userID int64, arxivID string, m Meta) (int64, bool, error) {
	versions, err := json.Marshal(m.Versions)
	if err != nil {
		return 0, false, err
	}
	if m.Versions == nil {
		versions = []byte("[]")
	}
	var id int64
	err = s.db.QueryRow(ctx, `
		INSERT INTO papers (arxiv_id, title, authors, abstract, categories, comments, journal_ref, doi, report_no,
		                    licence, versions, version, submitted_at, withdrawn, added_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (arxiv_id) DO NOTHING
		RETURNING id`,
		arxivID, m.Title, nonNil(m.Authors), m.Abstract, nonNil(m.Categories), m.Comments, m.JournalRef, m.DOI, m.ReportNo,
		m.Licence, versions, m.Latest().N, m.Submitted(), m.Withdrawn, userID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) { // another reader added it meanwhile
		err = s.db.QueryRow(ctx, "SELECT id FROM papers WHERE arxiv_id = $1", arxivID).Scan(&id)
		return id, false, err
	}
	return id, err == nil, err
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Filter narrows the library; empty fields match everything.
type Filter struct {
	// Q matches the title, the translated title, an author or the
	// abstract, ignoring case.
	Q string
	// Category matches the primary category.
	Category string
	// Sort is "added" (newest added first, the default) or "submitted"
	// (newest first submitted first).
	Sort string
}

// summaryColumns are a summary's of the paper p, for the reader $1.
const summaryColumns = "p.id, p.arxiv_id, p.title, p.translated_title, p.authors, p.categories, p.licence, p.submitted_at, p.added_at, p.withdrawn, coalesce(" + difficultyColumn + ", 0)"

func scanSummary(row pgx.Row) (Summary, error) {
	var x Summary
	var categories []string
	err := row.Scan(&x.ID, &x.ArxivID, &x.Title, &x.TranslatedTitle, &x.Authors, &categories, &x.Licence, &x.Submitted, &x.Added, &x.Withdrawn, &x.Difficulty)
	if len(categories) > 0 {
		x.Category = categoriesOf(categories[:1])[0]
	}
	x.LicenceName = LicenceName(x.Licence)
	x.Sharing = SharingOf(x.Licence)
	return x, err
}

func collect(rows pgx.Rows, err error) ([]Summary, error) {
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Summary, error) { return scanSummary(r) })
	if list == nil {
		list = []Summary{}
	}
	return list, err
}

// Window is a page of a list: Limit papers after the first Offset; a
// Limit of 0 or less is all of them.
type Window struct{ Limit, Offset int }

// MaxLimit bounds a page of a list.
const MaxLimit = 100

func (w Window) clause() string {
	if w.Limit <= 0 {
		return fmt.Sprintf(" OFFSET %d", max(w.Offset, 0))
	}
	return fmt.Sprintf(" LIMIT %d OFFSET %d", min(w.Limit, MaxLimit), max(w.Offset, 0))
}

// page lists the summaries a query's FROM and WHERE pick, in order, in
// the window, and how many there are in all.
func (s *Service) page(ctx context.Context, from, order string, w Window, args ...any) ([]Summary, int, error) {
	var total int
	if err := s.db.QueryRow(ctx, "SELECT count(*) "+from, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	list, err := collect(s.db.Query(ctx, "SELECT "+summaryColumns+" "+from+" ORDER BY "+order+w.clause(), args...))
	return list, total, err
}

// List lists the library for the reader, a window of it, and how many
// papers match in all.
func (s *Service) List(ctx context.Context, userID int64, f Filter, w Window) ([]Summary, int, error) {
	q := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(f.Q))
	order := "p.added_at DESC, p.id DESC"
	if f.Sort == "submitted" {
		order = "p.submitted_at DESC, p.id DESC"
	}
	// $1, the reader, is for the difficulty in summaryColumns
	return s.page(ctx, `FROM papers p
		WHERE ($1::bigint IS NOT NULL) AND ($2 = '' OR p.categories[1] = $2)
		  AND ($3 = '' OR p.title ILIKE '%' || $3 || '%' OR p.translated_title ILIKE '%' || $3 || '%' OR p.abstract ILIKE '%' || $3 || '%'
		       OR array_to_string(p.authors, ' ') ILIKE '%' || $3 || '%')`, order, w, userID, f.Category, q)
}

// Mine lists the reader's papers: the ones they added or marked read,
// the latest they touched first; a window of them, and how many in all.
func (s *Service) Mine(ctx context.Context, userID int64, w Window) ([]Summary, int, error) {
	return s.page(ctx, `FROM papers p
		JOIN paper_readers r ON r.paper_id = p.id AND r.user_id = $1
		WHERE r.added_at IS NOT NULL OR r.read_at IS NOT NULL`, "greatest(r.added_at, r.read_at, r.position_at) DESC, p.id DESC", w, userID)
}

// SetPosition keeps the sentence the reader got to.
func (s *Service) SetPosition(ctx context.Context, userID, paperID int64, sentence string) error {
	if len(sentence) > 200 {
		return ErrBadPosition
	}
	tag, err := s.db.Exec(ctx, `
		INSERT INTO paper_readers (user_id, paper_id, position, position_at) SELECT $1, id, $3, now() FROM papers WHERE id = $2
		ON CONFLICT (user_id, paper_id) DO UPDATE SET position = $3, position_at = now()`, userID, paperID, sentence)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// SetRead marks the paper read or not for the reader.
func (s *Service) SetRead(ctx context.Context, userID, paperID int64, read bool) error {
	tag, err := s.db.Exec(ctx, `
		INSERT INTO paper_readers (user_id, paper_id, read_at) SELECT $1, id, CASE WHEN $3 THEN now() END FROM papers WHERE id = $2
		ON CONFLICT (user_id, paper_id) DO UPDATE SET read_at = CASE WHEN $3 THEN coalesce(paper_readers.read_at, now()) END`, userID, paperID, read)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// Categories lists the primary categories of the library's papers, for
// the filter.
func (s *Service) Categories(ctx context.Context) ([]Category, error) {
	rows, err := s.db.Query(ctx, "SELECT DISTINCT categories[1] FROM papers WHERE cardinality(categories) > 0 ORDER BY 1")
	if err != nil {
		return nil, err
	}
	codes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return categoriesOf(codes), err
}

// Get is the paper's card for the reader.
func (s *Service) Get(ctx context.Context, userID, id int64) (Detail, error) {
	var d Detail
	var categories []string
	var versions []byte
	var licence string
	err := s.db.QueryRow(ctx, `
		SELECT p.id, p.arxiv_id, p.title, p.translated_title, p.authors, p.categories, p.licence, p.submitted_at, p.added_at, p.withdrawn,
		       p.abstract, p.comments, p.journal_ref, p.doi, p.report_no, p.versions, p.version,
		       coalesce(r.added_at IS NOT NULL OR r.read_at IS NOT NULL, false), coalesce(r.read_at IS NOT NULL, false), coalesce(r.position, '')
		FROM papers p LEFT JOIN paper_readers r ON r.paper_id = p.id AND r.user_id = $2
		WHERE p.id = $1`, id, userID).Scan(
		&d.ID, &d.ArxivID, &d.Title, &d.TranslatedTitle, &d.Authors, &categories, &licence, &d.Submitted, &d.Added, &d.Withdrawn,
		&d.Abstract, &d.Comments, &d.JournalRef, &d.DOI, &d.ReportNo, &versions, &d.Version, &d.Mine, &d.Reading.Read, &d.Reading.Position)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNotFound
	}
	if err != nil {
		return d, err
	}
	d.Licence, d.LicenceName, d.Sharing = licence, LicenceName(licence), SharingOf(licence)
	d.Categories = categoriesOf(categories)
	if len(d.Categories) > 0 {
		d.Category = d.Categories[0]
	}
	err = json.Unmarshal(versions, &d.Versions)
	return d, err
}

// Abstract is the abstract of a paper of the library by its arXiv
// identifier, if the library has it.
func (s *Service) Abstract(ctx context.Context, arxivID string) (string, bool) {
	var a string
	if err := s.db.QueryRow(ctx, "SELECT abstract FROM papers WHERE arxiv_id = $1", arxivID).Scan(&a); err != nil {
		return "", false
	}
	return a, true
}

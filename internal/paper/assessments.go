package paper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/html"

	"github.com/Bank5y/keine/internal/assistant"
)

// A paper's difficulty assessment (#289). Every paper has one every reader
// sees: its preliminary assessment from the abstract, made when it is
// added, replaced by one from its text once its shared text is fetched
// (and again each time the text is fetched anew). A paper whose licence
// keeps its text from being shared has only the preliminary one for all;
// a reader may assess it from their personal copy, for their eyes alone.
// The site's are made in the background at its cost; a reader's at theirs.

// ErrAssessmentShared is a reader asking to assess a paper whose text is
// shared: the site assesses it from its text for everyone.
var ErrAssessmentShared = errors.New("the paper's text is shared")

// AssessmentRetry is how long a paper the site failed to assess waits
// before it is tried again.
const AssessmentRetry = time.Hour

// Basis is what an assessment read.
type Basis string

const (
	BasisAbstract Basis = "abstract"
	BasisText     Basis = "text"
)

// Assessment is a paper's assessment as a reader sees it.
type Assessment struct {
	Overall int              `json:"overall"`
	Scores  assistant.Scores `json:"scores"`
	Basis   Basis            `json:"basis"`
	// Mine: the reader's own, from their personal copy
	Mine bool `json:"mine"`
	// Stale: the reader's own, of a copy since fetched anew
	Stale bool      `json:"stale"`
	At    time.Time `json:"createdAt"`
}

// difficultyColumn is the overall difficulty the reader ($1) sees of the
// paper p: their own assessment's, else the paper's; NULL when none.
const difficultyColumn = `(SELECT a.overall FROM paper_assessments a WHERE a.paper_id = p.id AND (a.owner_id IS NULL OR a.owner_id = $1)
	ORDER BY a.owner_id NULLS LAST LIMIT 1)`

// AssessmentFor is the paper's assessment the reader sees: their own, else
// the paper's; nil when there is none yet.
func (s *Service) AssessmentFor(ctx context.Context, userID, paperID int64) (*Assessment, error) {
	var a Assessment
	var owner *int64
	var textID *int64
	var textVersion *int
	var scores []byte
	err := s.db.QueryRow(ctx, `
		SELECT owner_id, basis, text_id, text_version, overall, scores, created_at FROM paper_assessments
		WHERE paper_id = $1 AND (owner_id IS NULL OR owner_id = $2)
		ORDER BY owner_id NULLS LAST LIMIT 1`, paperID, userID).Scan(&owner, &a.Basis, &textID, &textVersion, &a.Overall, &scores, &a.At)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(scores, &a.Scores); err != nil {
		return nil, err
	}
	if a.Mine = owner != nil; a.Mine {
		var current bool
		err := s.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM paper_texts WHERE paper_id = $1 AND owner_id = $2 AND state = 'ready'
			AND id IS NOT DISTINCT FROM $3 AND version IS NOT DISTINCT FROM $4)`, paperID, userID, textID, textVersion).Scan(&current)
		if err != nil {
			return nil, err
		}
		a.Stale = !current
	}
	return &a, nil
}

// AssessmentJob is a paper to assess: its card, and the text to read
// (none for a preliminary assessment).
type AssessmentJob struct {
	Paper Detail
	// Owner is whose assessment it is: nil for the paper's
	Owner *int64
	Text  *Text
}

// NextAssessment is the next paper the site is to assess, as of now: one
// with no assessment, or whose shared text is ready and not the one its
// assessment read; the earliest added first, leaving out those that
// failed within AssessmentRetry.
func (s *Service) NextAssessment(ctx context.Context, now time.Time) (AssessmentJob, bool, error) {
	var id int64
	var textID *int64
	err := s.db.QueryRow(ctx, `
		SELECT p.id, t.id FROM papers p
		LEFT JOIN paper_assessments a ON a.paper_id = p.id AND a.owner_id IS NULL
		LEFT JOIN paper_texts t ON t.paper_id = p.id AND t.owner_id IS NULL AND t.state = 'ready'
		WHERE (a.id IS NULL OR t.id IS NOT NULL AND (a.text_id IS DISTINCT FROM t.id OR a.text_version IS DISTINCT FROM t.version))
		  AND (p.assessment_tried_at IS NULL OR p.assessment_tried_at <= $1)
		ORDER BY p.added_at, p.id LIMIT 1`, now.Add(-AssessmentRetry)).Scan(&id, &textID)
	if errors.Is(err, pgx.ErrNoRows) {
		return AssessmentJob{}, false, nil
	}
	if err != nil {
		return AssessmentJob{}, false, err
	}
	j := AssessmentJob{}
	if j.Paper, err = s.Get(ctx, 0, id); err != nil {
		return j, false, err
	}
	if textID != nil {
		// a shared text reads the same for every reader
		t, err := s.ReadText(ctx, 0, id)
		if err != nil {
			return j, false, err
		}
		j.Text = &t
	}
	return j, true, nil
}

// ReaderAssessment is the job of the reader assessing the paper from
// their personal copy: ErrAssessmentShared when its text is shared,
// ErrNoText before their copy is ready.
func (s *Service) ReaderAssessment(ctx context.Context, userID, paperID int64) (AssessmentJob, error) {
	d, err := s.Get(ctx, userID, paperID)
	if err != nil {
		return AssessmentJob{}, err
	}
	if d.Sharing != Personal {
		return AssessmentJob{}, ErrAssessmentShared
	}
	t, err := s.ReadText(ctx, userID, paperID)
	if err != nil {
		return AssessmentJob{}, err
	}
	return AssessmentJob{Paper: d, Owner: &userID, Text: &t}, nil
}

// KeepAssessment keeps what the job's assessment came to, in place of the
// one it had.
func (s *Service) KeepAssessment(ctx context.Context, j AssessmentJob, scores assistant.Scores, prompt string) error {
	b, err := json.Marshal(scores)
	if err != nil {
		return err
	}
	basis, textID, version := BasisAbstract, (*int64)(nil), (*int)(nil)
	if j.Text != nil {
		basis, textID = BasisText, &j.Text.ID
		if j.Text.Version != 0 {
			version = &j.Text.Version
		}
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "DELETE FROM paper_assessments WHERE paper_id = $1 AND owner_id IS NOT DISTINCT FROM $2", j.Paper.ID, j.Owner); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO paper_assessments (paper_id, owner_id, basis, text_id, text_version, overall, scores, prompt)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, j.Paper.ID, j.Owner, basis, textID, version, scores["overall"].Score, b, prompt); err != nil {
		return err
	}
	if j.Owner == nil {
		if _, err := tx.Exec(ctx, "UPDATE papers SET assessment_tried_at = NULL WHERE id = $1", j.Paper.ID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// FailAssessment notes that the site failed to assess the paper at now,
// so it waits AssessmentRetry before the next try.
func (s *Service) FailAssessment(ctx context.Context, paperID int64, now time.Time) error {
	_, err := s.db.Exec(ctx, "UPDATE papers SET assessment_tried_at = $2 WHERE id = $1", paperID, now)
	return err
}

// AssessmentInput is what the job's assessment reads, its text's plain
// text cut to at most budget tokens.
func (j AssessmentJob) AssessmentInput(budget int) assistant.AssessmentInput {
	d := j.Paper
	in := assistant.AssessmentInput{Title: d.Title, Comments: d.Comments, Abstract: d.Abstract}
	for _, c := range d.Categories {
		in.Categories = append(in.Categories, c.Code)
	}
	if j.Text == nil {
		return in
	}
	root, err := html.Parse(strings.NewReader(j.Text.HTML))
	if err != nil {
		return in
	}
	body := PlainText(root)
	in.Stats = textStats(root, body)
	in.Outline = outlineText(j.Text.Outline, "")
	in.Body, in.Cut = cutToTokens(body, budget)
	return in
}

// textStats counts what makes a text long: its words, display formulas,
// figures, tables and references.
func textStats(root *html.Node, body string) string {
	var equations, figures, tables, refs int
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch {
			case hasClass(n, "ltx_equation") || hasClass(n, "ltx_equationgroup"):
				equations++
				return
			case hasClass(n, "ltx_figure"):
				figures++
			case hasClass(n, "ltx_table"):
				tables++
			case hasClass(n, "ltx_bibitem"):
				refs++
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	return fmt.Sprintf("约 %d 词；独立公式 %d 个，图 %d 幅，表 %d 张，参考文献 %d 条", len(strings.Fields(body)), equations, figures, tables, refs)
}

func outlineText(sections []Section, indent string) string {
	var b strings.Builder
	for _, s := range sections {
		b.WriteString(indent + "- " + strings.TrimSpace(s.Number+" "+s.Title) + "\n")
		b.WriteString(outlineText(s.Children, indent+"  "))
	}
	return strings.TrimRight(b.String(), "\n")
}

// cutToTokens is s cut short, at a line, to at most budget tokens; true
// when it was cut.
func cutToTokens(s string, budget int) (string, bool) {
	if assistant.EstimateTokens(s) <= budget {
		return s, false
	}
	lo, hi := 0, len(s)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if assistant.EstimateTokens(s[:mid]) <= budget {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	cut := strings.ToValidUTF8(s[:lo], "")
	if i := strings.LastIndex(cut, "\n"); i > len(cut)/2 {
		cut = cut[:i]
	}
	return cut, true
}

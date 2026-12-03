package paper

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jackc/pgx/v5"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// How a paper is translated changes in three ways, each reaching the
// translations already made in its own way:
//   - the sentence marking (Marking): the text is marked again at start
//     and its translations put in step;
//   - the unit rules (UnitRules: what of the text is sent, and how): the
//     translations are put in step at start;
//   - the translation prompt (its version, kept with each done unit): a
//     unit translated by an older one is only offered to the reader to
//     update (UpdateTranslation), at their cost.
// Putting a translation in step keeps each unit sent as before, and
// translates again, at the site's cost and with no second notice, those
// that changed or are new.

// Marking is the version of the sentence marking (#237) a text is marked
// by. A text is frozen once fetched (ADR 0018), but its sentences are
// marked again when the marking changes, so it reads and translates as one
// fetched now: 2 keeps a table set in a paragraph out of its sentences and
// marks its cells' own paragraphs (ReAct's C.1 prompts); 3 ends no
// sentence at a line break of the paper's source (HAT's appendix).
const Marking = 3

// Remark marks a stored text's sentences again, as Clean marks them now:
// the old marks undone, the text left as it was. It tells how many
// sentences the text has.
func Remark(stored string) (string, int, error) {
	root, err := html.Parse(strings.NewReader(stored))
	if err != nil {
		return "", 0, err
	}
	article := find(root, func(n *html.Node) bool { return n.DataAtom == atom.Article })
	if article == nil {
		return "", 0, ErrNoDocument
	}
	unmark(article)
	n := markSentences(article)
	var b strings.Builder
	if err := html.Render(&b, article); err != nil {
		return "", 0, err
	}
	return b.String(), n, nil
}

// unmark undoes the sentence marks under n: each span.ltx_s gives way to
// what it holds.
func unmark(n *html.Node) {
	for c := n.FirstChild; c != nil; {
		next := c.NextSibling
		if c.Type == html.ElementNode {
			unmark(c)
			if c.DataAtom == atom.Span && attr(c, "class") == "ltx_s" && attr(c, "data-s") != "" {
				for k := c.FirstChild; k != nil; k = c.FirstChild {
					c.RemoveChild(k)
					n.InsertBefore(k, c)
				}
				n.RemoveChild(c)
			}
		}
		c = next
	}
}

// UnitRules is the version of the rules that make a text's translation
// units (TranslationUnits): raise it when they change what is sent.
const UnitRules = 1

// StoredUnit is a unit of a translation as it is kept; Prompt, the
// version of the prompt it was translated with.
type StoredUnit struct {
	Unit   TranslationUnit
	State  string
	Result []byte
	Error  string
	Payer  *int64
	Round  int
	Prompt string
}

// KeepUnits are a translation's units after its text is marked or cleaned
// again: units, each keeping what the old one of its id has when it is
// sent as before. One whose text is sent as before but whose placeholders
// stand for other markup (a formula cleaned again) keeps its translation,
// the new markup in it. One that changed, or is new, is to translate at
// the site's cost, in the round.
func KeepUnits(old map[string]StoredUnit, units []TranslationUnit, round int) []StoredUnit {
	out := make([]StoredUnit, len(units))
	for i, u := range units {
		o, ok := old[u.ID]
		if ok && sameUnit(o.Unit, u) {
			out[i] = o
			continue
		}
		if ok && sameText(o.Unit, u) {
			if res, ok := remarkResult(o.Result, o.Unit.Marks, u.Marks); ok {
				o.Unit, o.Result = u, res
				out[i] = o
				continue
			}
		}
		out[i] = StoredUnit{Unit: u, State: "pending", Round: round}
	}
	return out
}

// sameText tells whether two units send the model the same: all but the
// markup their placeholders stand for.
func sameText(a, b TranslationUnit) bool {
	a.Marks, b.Marks = nil, nil
	return sameUnit(a, b)
}

// remarkResult is a translation with the markup of its placeholders as
// marks has it, where it had was's. One not translated yet has none.
func remarkResult(result []byte, was, marks map[string]string) ([]byte, bool) {
	if result == nil {
		return nil, true
	}
	var t TranslatedUnit
	if err := json.Unmarshal(result, &t); err != nil {
		return nil, false
	}
	for i := range t.Sentences {
		for p, m := range marks {
			if w := was[p]; w != "" && w != m {
				t.Sentences[i].HTML = strings.ReplaceAll(t.Sentences[i].HTML, w, m)
			}
		}
	}
	b, err := json.Marshal(t)
	return b, err == nil
}

// sameUnit tells whether two units are sent alike: as their JSON, which a
// kept unit is read back from (an empty map and none alike).
func sameUnit(a, b TranslationUnit) bool {
	x, errA := json.Marshal(a)
	y, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(x) == string(y)
}

// RefreshTranslations, at start, marks again the texts marked by an older
// marking, and puts in step the translations of those texts and those
// whose units follow older unit rules.
func (s *Service) RefreshTranslations(ctx context.Context) error {
	if err := s.remarkTexts(ctx); err != nil {
		return err
	}
	rows, err := s.db.Query(ctx, `SELECT r.id, x.html, x.outline FROM paper_translations r JOIN paper_texts x ON x.id = r.text_id
		WHERE r.units < $1`, UnitRules)
	if err != nil {
		return err
	}
	type behind struct {
		id      int64
		html    string
		outline []byte
	}
	var list []behind
	for rows.Next() {
		var b behind
		if err := rows.Scan(&b.id, &b.html, &b.outline); err != nil {
			rows.Close()
			return err
		}
		list = append(list, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, b := range list {
		var outline []Section
		if err := json.Unmarshal(b.outline, &outline); err != nil {
			return err
		}
		tx, err := s.db.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "SELECT 1 FROM paper_translations WHERE id = $1 FOR UPDATE", b.id); err != nil {
			tx.Rollback(ctx)
			return err
		}
		if err := keepTranslation(ctx, tx, b.id, TranslationUnits(b.html, outline)); err != nil {
			tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

// remarkTexts marks again the sentences of the texts marked by an older
// marking, and puts their translations in step.
func (s *Service) remarkTexts(ctx context.Context) error {
	rows, err := s.db.Query(ctx, "SELECT id, html, outline FROM paper_texts WHERE state = 'ready' AND marking < $1", Marking)
	if err != nil {
		return err
	}
	type text struct {
		id      int64
		html    string
		outline []byte
	}
	var texts []text
	for rows.Next() {
		var t text
		if err := rows.Scan(&t.id, &t.html, &t.outline); err != nil {
			rows.Close()
			return err
		}
		texts = append(texts, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range texts {
		if err := s.remarkText(ctx, t.id, t.html, t.outline); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) remarkText(ctx context.Context, id int64, stored string, rawOutline []byte) error {
	marked, n, err := Remark(stored)
	if err != nil {
		return err
	}
	var outline []Section
	if err := json.Unmarshal(rawOutline, &outline); err != nil {
		return err
	}
	return s.replaceText(ctx, id, Doc{HTML: marked, Outline: outline, Sentences: n}, false)
}

// replaceText puts doc in the place of a text's markup, marked by the
// marking now (and, cleaned, cleaned by the cleaning now), and puts the
// text's translations in step.
func (s *Service) replaceText(ctx context.Context, id int64, doc Doc, cleaned bool) error {
	outline, err := json.Marshal(doc.Outline)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `UPDATE paper_texts SET html = $2, outline = $3, sentences = $4, marking = $5,
		cleaning = CASE WHEN $6 THEN $7 ELSE cleaning END WHERE id = $1`, id, doc.HTML, outline, doc.Sentences, Marking, cleaned, Cleaning); err != nil {
		return err
	}
	var translations []int64
	rows, err := tx.Query(ctx, "SELECT id FROM paper_translations WHERE text_id = $1 FOR UPDATE", id)
	if err != nil {
		return err
	}
	for rows.Next() {
		var tr int64
		if err := rows.Scan(&tr); err != nil {
			rows.Close()
			return err
		}
		translations = append(translations, tr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	units := TranslationUnits(doc.HTML, doc.Outline)
	for _, tr := range translations {
		if err := keepTranslation(ctx, tx, tr, units); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// keepTranslation puts the translation's units in step with units.
func keepTranslation(ctx context.Context, tx pgx.Tx, id int64, units []TranslationUnit) error {
	rows, err := tx.Query(ctx, "SELECT source, state, result, error, payer_id, round, prompt FROM paper_translation_units WHERE translation_id = $1", id)
	if err != nil {
		return err
	}
	old := map[string]StoredUnit{}
	round := 0
	for rows.Next() {
		var u StoredUnit
		var src []byte
		if err := rows.Scan(&src, &u.State, &u.Result, &u.Error, &u.Payer, &u.Round, &u.Prompt); err != nil {
			rows.Close()
			return err
		}
		if err := json.Unmarshal(src, &u.Unit); err != nil {
			rows.Close()
			return err
		}
		old[u.Unit.ID] = u
		round = max(round, u.Round)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	kept := KeepUnits(old, units, round)
	if _, err := tx.Exec(ctx, "DELETE FROM paper_translation_units WHERE translation_id = $1", id); err != nil {
		return err
	}
	pending := false
	data := make([][]any, len(kept))
	for i, u := range kept {
		src, err := json.Marshal(u.Unit)
		if err != nil {
			return err
		}
		var result any
		if u.Result != nil {
			result = u.Result
		}
		data[i] = []any{id, i, u.Unit.ID, u.Unit.Section, src, u.State, u.Payer, result, u.Error, u.Round, u.Prompt}
		pending = pending || u.State == "pending"
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"paper_translation_units"},
		[]string{"translation_id", "position", "unit_id", "section", "source", "state", "payer_id", "result", "error", "round", "prompt"}, pgx.CopyFromRows(data)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE paper_translations SET units = $2 WHERE id = $1", id, UnitRules); err != nil {
		return err
	}
	if !pending {
		return nil
	}
	_, err = tx.Exec(ctx, "UPDATE paper_translations SET state = 'queued', updated_at = now() WHERE id = $1 AND state = 'done'", id)
	return err
}

package dict

import (
	"bufio"
	"context"
	"encoding/gob"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
)

// WiktionaryState returns where Wiktionary stands for the admin page.
func (s *Store) WiktionaryState(ctx context.Context) (State, error) {
	return s.stateOf(ctx, "wiktionary_state", &s.wikt)
}

// WiktionaryReady tells whether Wiktionary can be looked up.
func (s *Store) WiktionaryReady(ctx context.Context) bool {
	st, err := s.WiktionaryState(ctx)
	return err == nil && st.State == "ready"
}

// BeginWiktionary marks a Wiktionary download/import under way; ErrBusy when one is.
func (s *Store) BeginWiktionary(ctx context.Context) error {
	return s.begin(ctx, "wiktionary_state", &s.wikt)
}

// FailWiktionary marks the Wiktionary download/import failed, and why.
func (s *Store) FailWiktionary(ctx context.Context, why string) error {
	return s.fail(ctx, "wiktionary_state", &s.wikt, why)
}

// TrackWiktionary reads r, counting bytes read as progress of phase on file.
func (s *Store) TrackWiktionary(phase, file string, total int64, r io.Reader) io.Reader {
	return s.wikt.track(phase, file, total, r)
}

type stagedWiktRow struct {
	Word         string
	SW           string
	POS          string
	Phonetics    []byte
	Glosses      []string
	Translations []string
	Forms        []byte
	FormOnly     bool
}

type stagedFormRow struct {
	Form  string
	Lemma string
}

// ImportWiktionary streams a Wiktionary JSONL (or .jsonl.gz) source, prunes
// entries before acquiring DB locks, and replaces the Wiktionary tables.
func (s *Store) ImportWiktionary(ctx context.Context, r io.Reader, unpackedLimit int64) error {
	entriesTmp, err := createUnlinkedTemp("keine-wikt-entries-*")
	if err != nil {
		return err
	}
	defer entriesTmp.Close()

	formsTmp, err := createUnlinkedTemp("keine-wikt-forms-*")
	if err != nil {
		return err
	}
	defer formsTmp.Close()

	ew := bufio.NewWriterSize(entriesTmp, 256*1024)
	fw := bufio.NewWriterSize(formsTmp, 256*1024)
	eEnc := gob.NewEncoder(ew)
	fEnc := gob.NewEncoder(fw)
	var formCount int

	if err := ReadWiktionary(r, unpackedLimit, func(rec WiktionaryRecord) error {
		phonJSON, err := marshalJSONOrEmptyArray(rec.Phonetics)
		if err != nil {
			return err
		}
		formsJSON, err := marshalJSONOrEmptyArray(rec.Forms)
		if err != nil {
			return err
		}
		glosses := rec.Glosses
		if glosses == nil {
			glosses = []string{}
		}
		translations := rec.Translations
		if translations == nil {
			translations = []string{}
		}
		if err := eEnc.Encode(stagedWiktRow{
			Word:         rec.Word,
			SW:           rec.SW,
			POS:          rec.POS,
			Phonetics:    phonJSON,
			Glosses:      glosses,
			Translations: translations,
			Forms:        formsJSON,
			FormOnly:     rec.FormOnly,
		}); err != nil {
			return err
		}
		base := Normal(rec.Word)
		if base != "" {
			for _, link := range rec.FormLinks {
				if link != "" && link != base {
					if err := fEnc.Encode(stagedFormRow{Form: link, Lemma: base}); err != nil {
						return err
					}
					formCount++
				}
			}
			for _, lemma := range rec.FormOfLemmas {
				if lemma != "" && lemma != base {
					if err := fEnc.Encode(stagedFormRow{Form: base, Lemma: lemma}); err != nil {
						return err
					}
					formCount++
				}
			}
		}
		return nil
	}); err != nil {
		return err
	}
	if err := ew.Flush(); err != nil {
		return err
	}
	if err := fw.Flush(); err != nil {
		return err
	}
	if _, err := entriesTmp.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := formsTmp.Seek(0, io.SeekStart); err != nil {
		return err
	}

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, "TRUNCATE wiktionary_entries, wiktionary_forms"); err != nil {
		return err
	}
	n, err := tx.CopyFrom(
		ctx,
		pgx.Identifier{"wiktionary_entries"},
		[]string{"word", "sw", "pos", "phonetics", "glosses", "translations", "forms", "form_only"},
		&gobWiktRows{dec: gob.NewDecoder(bufio.NewReaderSize(entriesTmp, 256*1024))},
	)
	if err != nil {
		return fmt.Errorf("wiktionary entries: %w", err)
	}
	if formCount > 0 {
		if _, err := tx.Exec(ctx, "CREATE TEMP TABLE wiktionary_forms_stage (form text NOT NULL, lemma text NOT NULL) ON COMMIT DROP"); err != nil {
			return err
		}
		if _, err := tx.CopyFrom(
			ctx,
			pgx.Identifier{"wiktionary_forms_stage"},
			[]string{"form", "lemma"},
			&gobFormRows{dec: gob.NewDecoder(bufio.NewReaderSize(formsTmp, 256*1024))},
		); err != nil {
			return fmt.Errorf("wiktionary forms: %w", err)
		}
		if _, err := tx.Exec(ctx, "INSERT INTO wiktionary_forms (form, lemma) SELECT form, lemma FROM wiktionary_forms_stage ON CONFLICT (form) DO NOTHING"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, "UPDATE wiktionary_state SET state = 'ready', error = '', entries = $1, updated_at = now() WHERE id = 1", n); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.wikt.clear()
	return nil
}

func createUnlinkedTemp(pattern string) (*os.File, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return nil, err
	}
	_ = os.Remove(f.Name())
	return f, nil
}

func marshalJSONOrEmptyArray[T any](items []T) ([]byte, error) {
	if len(items) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(items)
}

type gobWiktRows struct {
	dec *gob.Decoder
	cur []any
	err error
}

func (g *gobWiktRows) Next() bool {
	var r stagedWiktRow
	err := g.dec.Decode(&r)
	if errors.Is(err, io.EOF) {
		return false
	}
	if err != nil {
		g.err = err
		return false
	}
	if r.Glosses == nil {
		r.Glosses = []string{}
	}
	if r.Translations == nil {
		r.Translations = []string{}
	}
	g.cur = []any{r.Word, r.SW, r.POS, string(r.Phonetics), r.Glosses, r.Translations, string(r.Forms), r.FormOnly}
	return true
}
func (g *gobWiktRows) Values() ([]any, error) { return g.cur, nil }
func (g *gobWiktRows) Err() error             { return g.err }

type gobFormRows struct {
	dec *gob.Decoder
	cur []any
	err error
}

func (g *gobFormRows) Next() bool {
	var r stagedFormRow
	err := g.dec.Decode(&r)
	if errors.Is(err, io.EOF) {
		return false
	}
	if err != nil {
		g.err = err
		return false
	}
	g.cur = []any{r.Form, r.Lemma}
	return true
}
func (g *gobFormRows) Values() ([]any, error) { return g.cur, nil }
func (g *gobFormRows) Err() error             { return g.err }

type wiktDBRow struct {
	word         string
	pos          string
	phonetics    []Phonetic
	glosses      []string
	translations []string
	forms        []WiktionaryForm
	formOnly     bool
}

func (s *Store) findWiktionary(ctx context.Context, lowerWord, exactWord string) ([]wiktDBRow, bool, bool, error) {
	rows, err := s.queryWiktionary(ctx, `SELECT word, pos, phonetics, glosses, translations, forms, form_only
		FROM wiktionary_entries
		WHERE lower(word) = $1
		ORDER BY (word = $2) DESC, (word = lower(word)) DESC, id`, strings.ToLower(lowerWord), exactWord)
	if err != nil {
		return nil, false, false, err
	}
	if len(rows) == 0 {
		if sw := strip(lowerWord); sw != "" {
			rows, err = s.queryWiktionary(ctx, `SELECT word, pos, phonetics, glosses, translations, forms, form_only
				FROM wiktionary_entries
				WHERE sw = $1 AND sw <> ''
				ORDER BY id`, sw)
			if err != nil {
				return nil, false, false, err
			}
		}
	}
	if len(rows) == 0 {
		return nil, false, false, nil
	}
	// Keep all POS rows of the best-matching headword casing so e.g. "Apple"
	// doesn't mix with "apple", while "give" verb+noun rows merge together.
	target := rows[0].word
	kept := rows[:0]
	allFormOnly := true
	for _, r := range rows {
		if r.word == target {
			if !r.formOnly {
				allFormOnly = false
			}
			kept = append(kept, r)
		}
	}
	return kept, allFormOnly, true, nil
}

func (s *Store) queryWiktionary(ctx context.Context, sql string, args ...any) ([]wiktDBRow, error) {
	qRows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer qRows.Close()

	var out []wiktDBRow
	for qRows.Next() {
		var r wiktDBRow
		var phonRaw, formsRaw []byte
		if err := qRows.Scan(&r.word, &r.pos, &phonRaw, &r.glosses, &r.translations, &formsRaw, &r.formOnly); err != nil {
			return nil, err
		}
		if len(phonRaw) > 0 {
			if err := json.Unmarshal(phonRaw, &r.phonetics); err != nil {
				return nil, err
			}
		}
		if len(formsRaw) > 0 {
			if err := json.Unmarshal(formsRaw, &r.forms); err != nil {
				return nil, err
			}
		}
		out = append(out, r)
	}
	return out, qRows.Err()
}

func (s *Store) wiktLemmaCandidates(ctx context.Context, form string) ([]string, error) {
	var cands []string
	for _, table := range []string{"wiktionary_forms", "dict_lemmas"} {
		var lemma string
		err := s.db.QueryRow(ctx, "SELECT lemma FROM "+table+" WHERE form = $1", form).Scan(&lemma)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if lemma != "" && !slices.Contains(cands, lemma) {
			cands = append(cands, lemma)
		}
	}
	return cands, nil
}

// LookWiktionary looks a word or phrase up in Wiktionary; false when absent.
// Inflected forms fall back to Wiktionary forms or ECDICT dict_lemmas,
// preserving Lemma when derived from a base word.
func (s *Store) LookWiktionary(ctx context.Context, selection string) (WiktionaryEntry, bool, error) {
	kind := Classify(selection)
	w := Normal(selection)
	if kind == Sentence || w == "" {
		return WiktionaryEntry{}, false, nil
	}
	shown := Shown(selection)
	rows, allFormOnly, ok, err := s.findWiktionary(ctx, w, shown)
	if err != nil {
		return WiktionaryEntry{}, false, err
	}
	lemma := ""
	if kind == Word {
		cands, err := s.wiktLemmaCandidates(ctx, w)
		if err != nil {
			return WiktionaryEntry{}, false, err
		}
		if !ok || allFormOnly {
			for _, cand := range cands {
				if cand == "" || cand == w {
					continue
				}
				if y, _, found, err := s.findWiktionary(ctx, cand, cand); err != nil {
					return WiktionaryEntry{}, false, err
				} else if found {
					rows, ok = y, true
					lemma = cand
					break
				}
			}
		} else if len(cands) > 0 {
			lemma = cands[0]
		}
	}
	if !ok {
		return WiktionaryEntry{}, false, nil
	}
	return mergeWiktionaryRows(kind, shown, w, lemma, rows), true, nil
}

func mergeWiktionaryRows(kind Kind, shown, normal, lemma string, rows []wiktDBRow) WiktionaryEntry {
	headword := shown
	if kind == Phrase {
		headword = rows[0].word
	}
	out := WiktionaryEntry{
		Kind:     kind,
		Headword: headword,
		Forms:    []WiktionaryForm{},
	}
	if lemma != "" && lemma != normal {
		out.Lemma = lemma
	}

	// Put non-form-only POS rows ahead of any form-only stub rows.
	ordered := make([]wiktDBRow, 0, len(rows))
	for _, r := range rows {
		if !r.formOnly {
			ordered = append(ordered, r)
		}
	}
	for _, r := range rows {
		if r.formOnly {
			ordered = append(ordered, r)
		}
	}

	seenPhon := map[Phonetic]bool{}
	posIndex := map[string]int{}
	seenFormWord := map[string]map[string]bool{}
	formsByLabel := map[string][]string{}

	for _, r := range ordered {
		for _, p := range r.phonetics {
			if !seenPhon[p] {
				seenPhon[p] = true
				out.Phonetics = append(out.Phonetics, p)
			}
		}
		idx, exists := posIndex[r.pos]
		if !exists {
			idx = len(out.Senses)
			posIndex[r.pos] = idx
			out.Senses = append(out.Senses, WiktionarySense{POS: r.pos})
		}
		s := &out.Senses[idx]
		for _, tr := range r.translations {
			if !slices.Contains(s.Translations, tr) {
				s.Translations = append(s.Translations, tr)
			}
		}
		for _, g := range r.glosses {
			if !slices.Contains(s.Glosses, g) {
				s.Glosses = append(s.Glosses, g)
			}
		}
		for _, f := range r.forms {
			if seenFormWord[f.Label] == nil {
				seenFormWord[f.Label] = map[string]bool{}
			}
			for _, fw := range f.Words {
				if !seenFormWord[f.Label][fw] {
					seenFormWord[f.Label][fw] = true
					formsByLabel[f.Label] = append(formsByLabel[f.Label], fw)
				}
			}
		}
	}

	for _, label := range wiktFormOrder {
		if ws := formsByLabel[label]; len(ws) > 0 {
			out.Forms = append(out.Forms, WiktionaryForm{Label: label, Words: ws})
			delete(formsByLabel, label)
		}
	}
	for label, ws := range formsByLabel {
		if len(ws) > 0 {
			out.Forms = append(out.Forms, WiktionaryForm{Label: label, Words: ws})
		}
	}
	return out
}

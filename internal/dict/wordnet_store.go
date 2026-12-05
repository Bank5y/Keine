package dict

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// WordNetStore persists WordNet entries, relations, and inflected forms in Postgres (#280).
type WordNetStore struct {
	db  *pgxpool.Pool
	box progressBox
}

// NewWordNetStore creates a WordNetStore backed by db.
func NewWordNetStore(db *pgxpool.Pool) *WordNetStore {
	return &WordNetStore{db: db}
}

// WordNetState describes the status of the WordNet dataset for the admin console.
type WordNetState struct {
	State     string    `json:"state"`
	Error     string    `json:"error,omitempty"`
	Entries   int       `json:"entries"`
	Relations int       `json:"relations"`
	HasOMW    bool      `json:"hasOmw"`
	Progress  *Progress `json:"progress,omitempty"`
}

func (s *WordNetStore) State(ctx context.Context) (WordNetState, error) {
	var st WordNetState
	err := s.db.QueryRow(ctx, "SELECT state, error, entries, relations, has_omw FROM wordnet_state WHERE id = 1").
		Scan(&st.State, &st.Error, &st.Entries, &st.Relations, &st.HasOMW)
	if err == nil && st.State == "downloading" {
		st.Progress = s.box.get()
	}
	return st, err
}

// Track wraps r to report download or import byte progress.
func (s *WordNetStore) Track(phase, file string, total int64, r io.Reader) io.Reader {
	return s.box.track(phase, file, total, r)
}

// Ready tells whether WordNet has been imported and can be queried.
func (s *WordNetStore) Ready(ctx context.Context) bool {
	st, err := s.State(ctx)
	return err == nil && st.State == "ready"
}

// Begin atomically transitions wordnet_state to downloading; ErrBusy when already active.
func (s *WordNetStore) Begin(ctx context.Context) error {
	tag, err := s.db.Exec(ctx, "UPDATE wordnet_state SET state = 'downloading', error = '', updated_at = now() WHERE id = 1 AND state <> 'downloading'")
	if err == nil && tag.RowsAffected() == 0 {
		return ErrBusy
	}
	if err == nil {
		s.box.clear()
	}
	return err
}

// Fail marks the WordNet download/import as failed with a user-facing reason.
func (s *WordNetStore) Fail(ctx context.Context, why string) error {
	s.box.clear()
	_, err := s.db.Exec(ctx, "UPDATE wordnet_state SET state = 'failed', error = $1, updated_at = now() WHERE id = 1", why)
	return err
}

// ResumeDownloads marks interrupted WordNet downloads left behind by a restart as failed.
func (s *WordNetStore) ResumeDownloads(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "UPDATE wordnet_state SET state = 'failed', error = '下载或导入被服务重启打断了' WHERE id = 1 AND state = 'downloading'")
	return err
}

// ImportData writes parsed WordNet entries, relations, and forms into Postgres in one transaction.
func (s *WordNetStore) ImportData(ctx context.Context, data *WordNetData) error {
	if data == nil || len(data.Entries) == 0 {
		return ErrNotWordNet
	}
	s.box.set("import", "wordnet", 0, int64(len(data.Entries)))

	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	if _, err := tx.Exec(ctx, "TRUNCATE wordnet_entries, wordnet_relations, wordnet_forms RESTART IDENTITY"); err != nil {
		return err
	}

	nEntries, err := tx.CopyFrom(ctx, pgx.Identifier{"wordnet_entries"},
		[]string{"word", "phonetics", "senses", "forms", "has_omw"},
		&wnEntryRows{entries: data.Entries, box: &s.box})
	if err != nil {
		return fmt.Errorf("wordnet entries: %w", err)
	}

	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"wordnet_relations"},
		[]string{"word", "rel_type", "words"},
		&wnRelRows{entries: data.Entries}); err != nil {
		return fmt.Errorf("wordnet relations: %w", err)
	}

	formRows := make([][]any, 0, len(data.Forms))
	for f, l := range data.Forms {
		formRows = append(formRows, []any{f, l})
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"wordnet_forms"},
		[]string{"form", "lemma"}, pgx.CopyFromRows(formRows)); err != nil {
		return fmt.Errorf("wordnet forms: %w", err)
	}

	if _, err := tx.Exec(ctx,
		"UPDATE wordnet_state SET state = 'ready', error = '', entries = $1, relations = $2, has_omw = $3, updated_at = now() WHERE id = 1",
		nEntries, data.RelationCount, data.HasOMW); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.box.clear()
	return nil
}

type wnEntryRows struct {
	entries []ParsedWordNetEntry
	box     *progressBox
	idx     int
	cur     []any
	err     error
}

func (r *wnEntryRows) Next() bool {
	if r.idx >= len(r.entries) {
		return false
	}
	e := r.entries[r.idx]
	r.idx++
	ph, err := marshalJSONOrEmpty(e.Phonetics)
	if err != nil {
		r.err = err
		return false
	}
	sn, err := marshalJSONOrEmpty(e.Senses)
	if err != nil {
		r.err = err
		return false
	}
	fm, err := marshalJSONOrEmpty(e.Forms)
	if err != nil {
		r.err = err
		return false
	}
	r.cur = []any{e.Word, ph, sn, fm, e.HasOMW}
	if r.box != nil && (r.idx%500 == 0 || r.idx == len(r.entries)) {
		r.box.set("import", "wordnet", int64(r.idx), int64(len(r.entries)))
	}
	return true
}

func (r *wnEntryRows) Values() ([]any, error) { return r.cur, nil }
func (r *wnEntryRows) Err() error             { return r.err }

func marshalJSONOrEmpty[T any](s []T) ([]byte, error) {
	if len(s) == 0 {
		return []byte("[]"), nil
	}
	return json.Marshal(s)
}

type wnRelRows struct {
	entries []ParsedWordNetEntry
	eIdx    int
	rIdx    int
	cur     []any
}

func (r *wnRelRows) Next() bool {
	for r.eIdx < len(r.entries) {
		e := r.entries[r.eIdx]
		for r.rIdx < len(wordNetRelationOrder) {
			rt := wordNetRelationOrder[r.rIdx]
			r.rIdx++
			if words := e.Relations[rt]; len(words) > 0 {
				r.cur = []any{e.Word, rt, words}
				return true
			}
		}
		r.eIdx++
		r.rIdx = 0
	}
	return false
}

func (r *wnRelRows) Values() ([]any, error) { return r.cur, nil }
func (r *wnRelRows) Err() error             { return nil }

type wnRow struct {
	word      string
	phonetics []byte
	senses    []byte
	forms     []byte
	hasOMW    bool
}

func (s *WordNetStore) findEntry(ctx context.Context, low, shown string) (wnRow, bool, error) {
	var row wnRow
	err := s.db.QueryRow(ctx, `SELECT word, phonetics, senses, forms, has_omw FROM wordnet_entries
		WHERE lower(word) = $1 ORDER BY (word = $2) DESC, (word = lower(word)) DESC, id LIMIT 1`, low, shown).
		Scan(&row.word, &row.phonetics, &row.senses, &row.forms, &row.hasOMW)
	if errors.Is(err, pgx.ErrNoRows) {
		return wnRow{}, false, nil
	}
	return row, err == nil, err
}

func (s *WordNetStore) resolveLemma(ctx context.Context, form string) (string, error) {
	var lemma string
	err := s.db.QueryRow(ctx, "SELECT lemma FROM wordnet_forms WHERE form = $1", form).Scan(&lemma)
	if err == nil {
		return lemma, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	err = s.db.QueryRow(ctx, "SELECT lemma FROM dict_lemmas WHERE form = $1", form).Scan(&lemma)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return lemma, err
}

func (s *WordNetStore) loadRelations(ctx context.Context, word string) ([]Relation, error) {
	rows, err := s.db.Query(ctx, `SELECT rel_type, words FROM wordnet_relations
		WHERE word = $1
		ORDER BY CASE rel_type
			WHEN 'synonym' THEN 1
			WHEN 'antonym' THEN 2
			WHEN 'hypernym' THEN 3
			WHEN 'hyponym' THEN 4
			ELSE 5
		END`, word)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Relation
	for rows.Next() {
		var rel Relation
		if err := rows.Scan(&rel.Type, &rel.Words); err != nil {
			return nil, err
		}
		if len(rel.Words) > 0 {
			out = append(out, rel)
		}
	}
	return out, rows.Err()
}

// Relations returns semantic relations for word (resolving inflected forms
// via wordnet_forms and dict_lemmas when word itself is not a base entry).
func (s *WordNetStore) Relations(ctx context.Context, word string) ([]Relation, error) {
	low := Normal(word)
	if low == "" {
		return nil, nil
	}
	shown := Shown(word)
	row, ok, err := s.findEntry(ctx, low, shown)
	if err != nil {
		return nil, err
	}
	if !ok {
		lemma, err := s.resolveLemma(ctx, low)
		if err != nil || lemma == "" {
			return nil, err
		}
		row, ok, err = s.findEntry(ctx, strings.ToLower(lemma), lemma)
		if err != nil || !ok {
			return nil, err
		}
	}
	return s.loadRelations(ctx, row.word)
}

// Look looks up a standalone WordNet entry (resolving inflected forms via
// wordnet_forms and dict_lemmas).
func (s *WordNetStore) Look(ctx context.Context, selection string) (WordNetEntry, bool, error) {
	kind := Classify(selection)
	w := Normal(selection)
	if kind == Sentence || w == "" {
		return WordNetEntry{}, false, nil
	}
	shown := Shown(selection)
	row, ok, err := s.findEntry(ctx, w, shown)
	if err != nil {
		return WordNetEntry{}, false, err
	}
	lemma := ""
	if !ok && kind == Word {
		lemma, err = s.resolveLemma(ctx, w)
		if err != nil {
			return WordNetEntry{}, false, err
		}
		if lemma != "" {
			row, ok, err = s.findEntry(ctx, strings.ToLower(lemma), lemma)
			if err != nil {
				return WordNetEntry{}, false, err
			}
		}
	}
	if !ok {
		return WordNetEntry{}, false, nil
	}

	rels, err := s.loadRelations(ctx, row.word)
	if err != nil {
		return WordNetEntry{}, false, err
	}
	var phonetics []WordNetPhonetic
	if err := json.Unmarshal(row.phonetics, &phonetics); err != nil {
		return WordNetEntry{}, false, err
	}
	var senses []WordNetSense
	if err := json.Unmarshal(row.senses, &senses); err != nil {
		return WordNetEntry{}, false, err
	}
	var forms []string
	if err := json.Unmarshal(row.forms, &forms); err != nil {
		return WordNetEntry{}, false, err
	}

	e := WordNetEntry{
		Kind:      kind,
		Headword:  shown,
		Phonetics: phonetics,
		Senses:    senses,
		Forms:     forms,
		Relations: rels,
		HasOMW:    row.hasOMW,
	}
	if kind == Phrase {
		e.Headword = row.word
	}
	if lemma != "" && lemma != w {
		e.Lemma = lemma
	}
	return e, true, nil
}

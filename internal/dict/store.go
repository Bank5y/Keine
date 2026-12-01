package dict

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrBusy: the dictionary is being downloaded already.
var ErrBusy = errors.New("the dictionary is being downloaded")

// Store keeps the dictionary.
type Store struct{ db *pgxpool.Pool }

func NewStore(db *pgxpool.Pool) *Store { return &Store{db: db} }

// State is where the dictionary stands, for the admin page.
type State struct {
	State   string `json:"state"`
	Error   string `json:"error,omitempty"`
	Entries int    `json:"entries"`
}

func (s *Store) State(ctx context.Context) (State, error) {
	var st State
	err := s.db.QueryRow(ctx, "SELECT state, error, entries FROM dict_state WHERE id = 1").Scan(&st.State, &st.Error, &st.Entries)
	return st, err
}

// Ready tells whether the dictionary can be looked up.
func (s *Store) Ready(ctx context.Context) bool {
	st, err := s.State(ctx)
	return err == nil && st.State == "ready"
}

// Begin marks a download under way; ErrBusy when one is.
func (s *Store) Begin(ctx context.Context) error {
	tag, err := s.db.Exec(ctx, "UPDATE dict_state SET state = 'downloading', error = '', updated_at = now() WHERE id = 1 AND state <> 'downloading'")
	if err == nil && tag.RowsAffected() == 0 {
		return ErrBusy
	}
	return err
}

// Fail marks the download failed, and why.
func (s *Store) Fail(ctx context.Context, why string) error {
	_, err := s.db.Exec(ctx, "UPDATE dict_state SET state = 'failed', error = $1, updated_at = now() WHERE id = 1", why)
	return err
}

// ResumeDownloads marks failed the download a stopped server left behind.
func (s *Store) ResumeDownloads(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "UPDATE dict_state SET state = 'failed', error = '下载被服务重启打断了' WHERE id = 1 AND state = 'downloading'")
	return err
}

// strip is ECDICT's stripped word: lower-case letters and digits only.
func strip(w string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(w) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Import replaces the dictionary with ECDICT's CSV and lemma list, at once.
func (s *Store) Import(ctx context.Context, entries, lemmas io.Reader) error {
	lm, err := ReadLemmas(lemmas)
	if err != nil {
		return fmt.Errorf("lemma list: %w", err)
	}
	r := csv.NewReader(entries)
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	head, err := r.Read()
	if err != nil {
		return fmt.Errorf("dictionary header: %w", err)
	}
	col := map[string]int{}
	for i, h := range head {
		col[strings.TrimSpace(h)] = i
	}
	for _, need := range []string{"word", "phonetic", "translation", "exchange", "tag"} {
		if _, ok := col[need]; !ok {
			return fmt.Errorf("dictionary has no %s column", need)
		}
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "TRUNCATE dict_entries, dict_lemmas"); err != nil {
		return err
	}
	n, err := tx.CopyFrom(ctx, pgx.Identifier{"dict_entries"}, []string{"word", "sw", "phonetic", "translation", "exchange", "tag"},
		&rows{r: r, col: col})
	if err != nil {
		return fmt.Errorf("dictionary: %w", err)
	}
	var lrows [][]any
	for f, l := range lm {
		lrows = append(lrows, []any{f, l})
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"dict_lemmas"}, []string{"form", "lemma"}, pgx.CopyFromRows(lrows)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "UPDATE dict_state SET state = 'ready', error = '', entries = $1, updated_at = now() WHERE id = 1", n); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// rows streams the CSV's records to COPY.
type rows struct {
	r   *csv.Reader
	col map[string]int
	cur []any
	err error
}

func (x *rows) Next() bool {
	for {
		rec, err := x.r.Read()
		if err == io.EOF {
			return false
		}
		if err != nil {
			x.err = err
			return false
		}
		get := func(k string) string {
			if i := x.col[k]; i < len(rec) {
				return rec[i]
			}
			return ""
		}
		w := strings.TrimSpace(get("word"))
		if w == "" {
			continue
		}
		x.cur = []any{w, strip(w), get("phonetic"), get("translation"), get("exchange"), get("tag")}
		return true
	}
}
func (x *rows) Values() ([]any, error) { return x.cur, nil }
func (x *rows) Err() error             { return x.err }

// Entry is a dictionary entry as a card shows it. Lemma is set when the
// selected word is a form of it.
type Entry struct {
	Kind     Kind    `json:"kind"`
	Headword string  `json:"headword"`
	Lemma    string  `json:"lemma,omitempty"`
	Phonetic string  `json:"phonetic,omitempty"`
	Senses   []Sense `json:"senses"`
	Forms    []Form  `json:"forms"`
	Tags     string  `json:"tags,omitempty"`
}

type row struct{ word, phonetic, translation, exchange, tag string }

func (s *Store) find(ctx context.Context, w string) (row, bool, error) {
	var x row
	err := s.db.QueryRow(ctx, `SELECT word, phonetic, translation, exchange, tag FROM dict_entries
		WHERE lower(word) = $1 ORDER BY (word = $2) DESC, (word = lower(word)) DESC, id LIMIT 1`, strings.ToLower(w), w).
		Scan(&x.word, &x.phonetic, &x.translation, &x.exchange, &x.tag)
	if errors.Is(err, pgx.ErrNoRows) {
		err = s.db.QueryRow(ctx, `SELECT word, phonetic, translation, exchange, tag FROM dict_entries WHERE sw = $1 AND sw <> '' ORDER BY id LIMIT 1`, strip(w)).
			Scan(&x.word, &x.phonetic, &x.translation, &x.exchange, &x.tag)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return x, false, nil
	}
	return x, err == nil, err
}

// Look looks a word or phrase up; false when the dictionary has no entry.
// A word that is a form of another ("gave") is shown by its lemma's
// entry; one with an entry of its own ("reasoning") by its own, its
// lemma named.
func (s *Store) Look(ctx context.Context, selection string) (Entry, bool, error) {
	kind := Classify(selection)
	w := Normal(selection)
	if kind == Sentence || w == "" {
		return Entry{}, false, nil
	}
	x, ok, err := s.find(ctx, w)
	if err != nil {
		return Entry{}, false, err
	}
	lemma := ""
	if kind == Word {
		lemma = lemmaOf(x.exchange)
		if lemma == "" {
			if err := s.db.QueryRow(ctx, "SELECT lemma FROM dict_lemmas WHERE form = $1", w).Scan(&lemma); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return Entry{}, false, err
			}
		}
		if lemma != "" && (!ok || formOnly.MatchString(x.translation)) {
			if y, found, err := s.find(ctx, lemma); err != nil {
				return Entry{}, false, err
			} else if found {
				x, ok = y, true
			}
		}
	}
	if !ok {
		return Entry{}, false, nil
	}
	shown := strings.Trim(strings.Join(strings.Fields(selection), " "), " ,.;:!?\"'“”‘’()[]")
	e := Entry{Kind: kind, Headword: shown, Phonetic: x.phonetic, Senses: ReadSenses(x.translation), Forms: ReadForms(x.exchange), Tags: x.tag}
	if e.Forms == nil {
		e.Forms = []Form{}
	}
	if kind == Phrase {
		e.Headword = x.word
	}
	if lemma != "" && lemma != w {
		e.Lemma = lemma
	}
	return e, true, nil
}

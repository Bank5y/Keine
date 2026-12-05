package dict

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrBusy: the dictionary is being downloaded already.
var ErrBusy = errors.New("the dictionary is being downloaded")

// ErrNotECDICT: what was given as the dictionary is not ECDICT's CSV.
var ErrNotECDICT = errors.New("not ECDICT's CSV")

// Store keeps the dictionaries (ECDICT and Wiktionary).
type Store struct {
	db   *pgxpool.Pool
	box  progressBox
	wikt progressBox
}

func NewStore(db *pgxpool.Pool) *Store { return &Store{db: db} }

// State is where a dictionary source stands, for the admin page.
type State struct {
	State    string    `json:"state"`
	Error    string    `json:"error,omitempty"`
	Entries  int       `json:"entries"`
	Progress *Progress `json:"progress,omitempty"`
}

// Progress is how far a download or import under way has come: Done of
// Total bytes of File (Total 0: not known), downloaded (phase "download")
// or read into the database (phase "import").
type Progress struct {
	Phase string `json:"phase"`
	File  string `json:"file"`
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
}

type progressBox struct {
	// mu guards prog, how far the download or import under way has come;
	// kept in memory, as a restart ends it anyway
	mu   sync.Mutex
	prog *Progress
}

func (b *progressBox) get() *Progress {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.prog == nil {
		return nil
	}
	p := *b.prog
	return &p
}

func (b *progressBox) track(phase, file string, total int64, r io.Reader) io.Reader {
	b.mu.Lock()
	b.prog = &Progress{Phase: phase, File: file, Total: max(total, 0)}
	b.mu.Unlock()
	return &tracked{b: b, r: r}
}

func (b *progressBox) set(phase, file string, done, total int64) {
	b.mu.Lock()
	b.prog = &Progress{Phase: phase, File: file, Done: done, Total: max(total, 0)}
	b.mu.Unlock()
}

func (b *progressBox) add(delta int64) {
	b.mu.Lock()
	if b.prog != nil {
		b.prog.Done += delta
	}
	b.mu.Unlock()
}

func (b *progressBox) clear() {
	b.mu.Lock()
	b.prog = nil
	b.mu.Unlock()
}

func (s *Store) State(ctx context.Context) (State, error) {
	return s.stateOf(ctx, "dict_state", &s.box)
}

func (s *Store) stateOf(ctx context.Context, table string, box *progressBox) (State, error) {
	var st State
	err := s.db.QueryRow(ctx, "SELECT state, error, entries FROM "+table+" WHERE id = 1").Scan(&st.State, &st.Error, &st.Entries)
	if err == nil && st.State == "downloading" {
		st.Progress = box.get()
	}
	return st, err
}

// Track reads r, counting what is read as the progress of phase on file
// (total bytes, 0 when not known).
func (s *Store) Track(phase, file string, total int64, r io.Reader) io.Reader {
	return s.box.track(phase, file, total, r)
}

type tracked struct {
	b *progressBox
	r io.Reader
}

func (t *tracked) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	t.b.add(int64(n))
	return n, err
}

// Ready tells whether the dictionary can be looked up.
func (s *Store) Ready(ctx context.Context) bool {
	st, err := s.State(ctx)
	return err == nil && st.State == "ready"
}

// Begin marks a download under way; ErrBusy when one is.
func (s *Store) Begin(ctx context.Context) error {
	return s.begin(ctx, "dict_state", &s.box)
}

func (s *Store) begin(ctx context.Context, table string, box *progressBox) error {
	tag, err := s.db.Exec(ctx, "UPDATE "+table+" SET state = 'downloading', error = '', updated_at = now() WHERE id = 1 AND state <> 'downloading'")
	if err == nil && tag.RowsAffected() == 0 {
		return ErrBusy
	}
	if err == nil {
		box.clear()
	}
	return err
}

// Fail marks the download failed, and why.
func (s *Store) Fail(ctx context.Context, why string) error {
	return s.fail(ctx, "dict_state", &s.box, why)
}

func (s *Store) fail(ctx context.Context, table string, box *progressBox, why string) error {
	box.clear()
	_, err := s.db.Exec(ctx, "UPDATE "+table+" SET state = 'failed', error = $1, updated_at = now() WHERE id = 1", why)
	return err
}

// ResumeDownloads marks failed the downloads a stopped server left behind.
func (s *Store) ResumeDownloads(ctx context.Context) error {
	for _, table := range []string{"dict_state", "wiktionary_state"} {
		if _, err := s.db.Exec(ctx, "UPDATE "+table+" SET state = 'failed', error = '下载或导入被服务重启打断了' WHERE id = 1 AND state = 'downloading'"); err != nil {
			return err
		}
	}
	return nil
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
	r, col, err := readHeader(entries)
	if err != nil {
		return err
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
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	s.box.clear()
	return nil
}

// readHeader reads ECDICT's CSV header: each column the dictionary
// keeps, to its index; ErrNotECDICT when it lacks one.
func readHeader(entries io.Reader) (*csv.Reader, map[string]int, error) {
	r := csv.NewReader(entries)
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	head, err := r.Read()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: header: %v", ErrNotECDICT, err)
	}
	col := map[string]int{}
	for i, h := range head {
		col[strings.TrimPrefix(strings.TrimSpace(h), "\uFEFF")] = i
	}
	for _, need := range []string{"word", "phonetic", "translation", "exchange", "tag"} {
		if _, ok := col[need]; !ok {
			return nil, nil, fmt.Errorf("%w: no %s column", ErrNotECDICT, need)
		}
	}
	return r, col, nil
}

// CheckEntries tells whether entries reads as ECDICT's CSV, by its
// header: ErrNotECDICT when not.
func CheckEntries(entries io.Reader) error {
	_, _, err := readHeader(entries)
	return err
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
	e := Entry{Kind: kind, Headword: Shown(selection), Phonetic: x.phonetic, Senses: ReadSenses(x.translation), Forms: ReadForms(x.exchange), Tags: x.tag}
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

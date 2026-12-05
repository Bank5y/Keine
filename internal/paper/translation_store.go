package paper

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/notify"
)

var (
	// ErrTranslationExists: the reader's translation of the paper was
	// started already.
	ErrTranslationExists = errors.New("the translation was started already")
	// ErrNoTranslation: the reader has no translation of the paper (or not
	// one in the state the action needs).
	ErrNoTranslation = errors.New("no translation")
	// ErrNotRequester: only who started a translation may continue it.
	ErrNotRequester = errors.New("only the requester may continue the translation")
	// ErrNothingToTranslate: the text has no unit to translate.
	ErrNothingToTranslate = errors.New("nothing to translate")
)

// TranslationState is where a reader's translation of a paper stands.
type TranslationState string

const (
	// TranslationNone: not started (for this reader).
	TranslationNone    TranslationState = "none"
	TranslationQueued  TranslationState = "queued"
	TranslationRunning TranslationState = "running"
	// TranslationPaused: the requester's credits ran out, or there was no
	// model to translate with; the requester continues it.
	TranslationPaused TranslationState = "paused"
	// TranslationDone: every unit translated or failed.
	TranslationDone TranslationState = "done"
)

// TranslationStatus is a reader's translation of a paper as the card
// shows it: everyone reading a shared translation sees the same.
type TranslationStatus struct {
	State TranslationState `json:"state"`
	// Paused is why it is paused: credits, or model.
	Paused string `json:"paused,omitempty"`
	// Personal: the translation is (would be) the reader's own; a shared
	// one serves every reader (ADR 0017).
	Personal bool `json:"personal"`
	// Requester: the reader started it. RequestedBy names who did, which
	// a shared translation is signed with.
	Requester   bool   `json:"requester"`
	RequestedBy string `json:"requestedBy,omitempty"`
	Total       int    `json:"total"`
	Done        int    `json:"done"`
	Failed      int    `json:"failed"`
	Whole       int    `json:"whole"`
	// Outdated are the units done with an older version of the
	// translation prompt, which the reader may have translated again.
	Outdated int               `json:"outdated"`
	Sections []SectionProgress `json:"sections"`
	// FailedUnits are the units that could not be translated, which can
	// be retried one by one.
	FailedUnits []FailedUnit `json:"failedUnits"`
}

// SectionProgress is how far the translation of a top-level section is.
type SectionProgress struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Total  int    `json:"total"`
	Done   int    `json:"done"`
	Failed int    `json:"failed"`
}

// FailedUnit is a unit that could not be translated, and why (a run's
// error code, misaligned or credits_insufficient).
type FailedUnit struct {
	ID      string `json:"id"`
	Section string `json:"section"`
	Error   string `json:"error"`
}

// translationOwner is whose translation of the paper a reader reads: nil
// for the shared one, which only a licence that allows adaptations lets
// be (ADR 0017).
func translationOwner(sh Sharing, userID int64) *int64 {
	if sh == SharedAll {
		return nil
	}
	return &userID
}

// readerTranslation finds the reader's text and translation of the paper:
// the translation's id, 0 when there is none.
func (s *Service) readerTranslation(ctx context.Context, userID, paperID int64) (Text, Sharing, int64, error) {
	sh, err := s.sharing(ctx, paperID)
	if err != nil {
		return Text{}, sh, 0, err
	}
	t, err := s.ReadText(ctx, userID, paperID)
	if err != nil {
		return t, sh, 0, err
	}
	var id int64
	err = s.db.QueryRow(ctx, `SELECT id FROM paper_translations WHERE text_id = $1 AND owner_id IS NOT DISTINCT FROM $2`,
		t.ID, translationOwner(sh, userID)).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, sh, 0, nil
	}
	return t, sh, id, err
}

// TranslationUnitsOf are the units the reader's translation of the paper
// would translate, for its estimate.
func (s *Service) TranslationUnitsOf(ctx context.Context, userID, paperID int64) ([]TranslationUnit, error) {
	t, err := s.ReadText(ctx, userID, paperID)
	if err != nil {
		return nil, err
	}
	return TranslationUnits(t.HTML, t.Outline), nil
}

// TranslationStatus tells where the reader's translation of the paper
// stands, section by section; prompt is the translation prompt's version
// now, which a unit done with another is outdated by.
func (s *Service) TranslationStatus(ctx context.Context, userID, paperID int64, prompt string) (TranslationStatus, error) {
	t, sh, id, err := s.readerTranslation(ctx, userID, paperID)
	if err != nil {
		return TranslationStatus{}, err
	}
	st := TranslationStatus{State: TranslationNone, Personal: sh != SharedAll, Sections: []SectionProgress{}, FailedUnits: []FailedUnit{}}
	if id == 0 {
		return st, nil
	}
	var by *int64
	var name *string
	if err := s.db.QueryRow(ctx, `SELECT t.state, t.paused, t.requested_by, u.username
		FROM paper_translations t LEFT JOIN users u ON u.id = t.requested_by WHERE t.id = $1`, id).
		Scan(&st.State, &st.Paused, &by, &name); err != nil {
		return st, err
	}
	if name != nil {
		st.RequestedBy = *name
	}
	st.Requester = by != nil && *by == userID
	at := map[string]int{}
	for _, sec := range t.Outline {
		at[sec.ID] = len(st.Sections)
		st.Sections = append(st.Sections, SectionProgress{ID: sec.ID, Title: sec.Title})
	}
	rows, err := s.db.Query(ctx, `SELECT unit_id, section, state, error, coalesce((result->>'whole')::boolean, false), prompt
		FROM paper_translation_units WHERE translation_id = $1 ORDER BY position`, id)
	if err != nil {
		return st, err
	}
	defer rows.Close()
	for rows.Next() {
		var unit, section, state, why, by string
		var whole bool
		if err := rows.Scan(&unit, &section, &state, &why, &whole, &by); err != nil {
			return st, err
		}
		st.Total++
		i, ok := at[section]
		if !ok { // the title: front matter, counted with the first section
			i = 0
		}
		if len(st.Sections) > 0 {
			st.Sections[i].Total++
		}
		switch state {
		case "done":
			st.Done++
			if by != prompt {
				st.Outdated++
			}
			if whole {
				st.Whole++
			}
			if len(st.Sections) > 0 {
				st.Sections[i].Done++
			}
		case "failed":
			st.Failed++
			st.FailedUnits = append(st.FailedUnits, FailedUnit{ID: unit, Section: section, Error: why})
			if len(st.Sections) > 0 {
				st.Sections[i].Failed++
			}
		}
	}
	return st, rows.Err()
}

// StartTranslation starts the reader's translation of the paper, at their
// cost; it tells the units it is to translate.
func (s *Service) StartTranslation(ctx context.Context, userID, paperID int64) error {
	t, sh, id, err := s.readerTranslation(ctx, userID, paperID)
	if err != nil {
		return err
	}
	if id != 0 {
		return ErrTranslationExists
	}
	units := TranslationUnits(t.HTML, t.Outline)
	if len(units) == 0 {
		return ErrNothingToTranslate
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `INSERT INTO paper_translations (text_id, owner_id, requested_by, units) VALUES ($1, $2, $3, $4)
		ON CONFLICT DO NOTHING RETURNING id`, t.ID, translationOwner(sh, userID), userID, UnitRules).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) { // another reader started it meanwhile
		return ErrTranslationExists
	}
	if err != nil {
		return err
	}
	if err := insertUnits(ctx, tx, id, units, &userID, 0); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func insertUnits(ctx context.Context, tx pgx.Tx, id int64, units []TranslationUnit, payer *int64, round int) error {
	rows := make([][]any, len(units))
	for i, u := range units {
		src, err := json.Marshal(u)
		if err != nil {
			return err
		}
		rows[i] = []any{id, i, u.ID, u.Section, src, payer, round}
	}
	_, err := tx.CopyFrom(ctx, pgx.Identifier{"paper_translation_units"},
		[]string{"translation_id", "position", "unit_id", "section", "source", "payer_id", "round"}, pgx.CopyFromRows(rows))
	return err
}

// ContinueTranslation puts a paused translation back in the queue; only
// its requester may.
func (s *Service) ContinueTranslation(ctx context.Context, userID, paperID int64) error {
	_, _, id, err := s.readerTranslation(ctx, userID, paperID)
	if err != nil {
		return err
	}
	var by *int64
	var state TranslationState
	err = s.db.QueryRow(ctx, "SELECT requested_by, state FROM paper_translations WHERE id = $1", id).Scan(&by, &state)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && state != TranslationPaused {
		return ErrNoTranslation
	}
	if err != nil {
		return err
	}
	if by == nil || *by != userID {
		return ErrNotRequester
	}
	_, err = s.db.Exec(ctx, "UPDATE paper_translations SET state = 'queued', paused = '', updated_at = now() WHERE id = $1 AND state = 'paused'", id)
	return err
}

// RetryUnit translates a failed unit again, at the cost of the reader who
// asks; the translation goes back in the queue if it was done. It returns
// the unit, for the estimate.
func (s *Service) RetryUnit(ctx context.Context, userID, paperID int64, unitID string) (TranslationUnit, error) {
	_, _, id, err := s.readerTranslation(ctx, userID, paperID)
	if err != nil {
		return TranslationUnit{}, err
	}
	var u TranslationUnit
	var src []byte
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return u, err
	}
	defer tx.Rollback(ctx)
	err = tx.QueryRow(ctx, `UPDATE paper_translation_units SET state = 'pending', error = '', payer_id = $3
		WHERE translation_id = $1 AND unit_id = $2 AND state = 'failed' RETURNING source`, id, unitID, userID).Scan(&src)
	if errors.Is(err, pgx.ErrNoRows) {
		return u, ErrNoTranslation
	}
	if err != nil {
		return u, err
	}
	// a paused translation stays paused: its requester continues it, and
	// the retried unit with it
	if _, err := tx.Exec(ctx, "UPDATE paper_translations SET state = 'queued', updated_at = now() WHERE id = $1 AND state = 'done'", id); err != nil {
		return u, err
	}
	if err := json.Unmarshal(src, &u); err != nil {
		return u, err
	}
	return u, tx.Commit(ctx)
}

// RedoTranslation translates the reader's translation of the paper again
// from the start, at the site's cost (an admin's redo); the requester is
// not told again.
func (s *Service) RedoTranslation(ctx context.Context, userID, paperID int64) error {
	t, _, id, err := s.readerTranslation(ctx, userID, paperID)
	if err != nil {
		return err
	}
	if id == 0 {
		return ErrNoTranslation
	}
	units := TranslationUnits(t.HTML, t.Outline)
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT 1 FROM paper_translations WHERE id = $1 FOR UPDATE", id); err != nil {
		return err
	}
	var round int
	if err := tx.QueryRow(ctx, "SELECT coalesce(max(round), 0) + 1 FROM paper_translation_units WHERE translation_id = $1", id).Scan(&round); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "DELETE FROM paper_translation_units WHERE translation_id = $1", id); err != nil {
		return err
	}
	if err := insertUnits(ctx, tx, id, units, nil, round); err != nil {
		return err
	}
	// a running translation's worker finds its units gone and starts over
	if _, err := tx.Exec(ctx, `UPDATE paper_translations SET state = CASE WHEN state = 'running' THEN 'running' ELSE 'queued' END,
		paused = '', units = $2, updated_at = now() WHERE id = $1`, id, UnitRules); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ResumeTranslations puts back in the queue the translations a stopped
// server was running.
func (s *Service) ResumeTranslations(ctx context.Context) error {
	_, err := s.db.Exec(ctx, "UPDATE paper_translations SET state = 'queued' WHERE state = 'running'")
	return err
}

// TranslationJob is a translation a worker runs.
type TranslationJob struct {
	ID          int64
	PaperID     int64
	PaperTitle  string
	RequestedBy *int64
	// Titles are the top-level sections' titles, by id.
	Titles map[string]string
}

// ClaimTranslation takes the next translation in the queue to run.
func (s *Service) ClaimTranslation(ctx context.Context) (TranslationJob, bool, error) {
	var j TranslationJob
	var outline []byte
	err := s.db.QueryRow(ctx, `
		UPDATE paper_translations t SET state = 'running', updated_at = now()
		FROM paper_texts x JOIN papers p ON p.id = x.paper_id
		WHERE t.id = (SELECT id FROM paper_translations WHERE state = 'queued' ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED)
		  AND x.id = t.text_id
		RETURNING t.id, p.id, p.title, t.requested_by, x.outline`).Scan(&j.ID, &j.PaperID, &j.PaperTitle, &j.RequestedBy, &outline)
	if errors.Is(err, pgx.ErrNoRows) {
		return j, false, nil
	}
	if err != nil {
		return j, false, err
	}
	var sections []Section
	if err := json.Unmarshal(outline, &sections); err != nil {
		return j, false, err
	}
	j.Titles = map[string]string{}
	for _, sec := range sections {
		j.Titles[sec.ID] = sec.Title
	}
	return j, true, nil
}

// PendingUnit is a unit still to translate, with who pays for it (nil:
// the site).
type PendingUnit struct {
	TranslationUnit
	Position int
	Round    int
	Payer    *int64
}

// PendingUnits are the translation's units still to translate, in order.
func (s *Service) PendingUnits(ctx context.Context, translationID int64) ([]PendingUnit, error) {
	rows, err := s.db.Query(ctx, `SELECT position, round, source, payer_id FROM paper_translation_units
		WHERE translation_id = $1 AND state = 'pending' ORDER BY position`, translationID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (PendingUnit, error) {
		var u PendingUnit
		var src []byte
		if err := r.Scan(&u.Position, &u.Round, &src, &u.Payer); err != nil {
			return u, err
		}
		return u, json.Unmarshal(src, &u.TranslationUnit)
	})
}

// KeepUnit keeps a unit's translation, made with the prompt's version; a
// unit no longer pending (an admin's redo replaced it) is left alone.
func (s *Service) KeepUnit(ctx context.Context, translationID int64, u PendingUnit, t TranslatedUnit, prompt string) error {
	defer s.sent.through(translationID, u)
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(ctx, `UPDATE paper_translation_units SET state = 'done', result = $4, error = '', prompt = $5
		WHERE translation_id = $1 AND position = $2 AND round = $3 AND state = 'pending'`, translationID, u.Position, u.Round, b, prompt)
	return err
}

// OutdatedUnits are the units of the reader's translation of the paper
// done with a prompt other than prompt's version, for the estimate of
// updating them.
func (s *Service) OutdatedUnits(ctx context.Context, userID, paperID int64, prompt string) ([]TranslationUnit, error) {
	_, _, id, err := s.readerTranslation(ctx, userID, paperID)
	if err != nil {
		return nil, err
	}
	if id == 0 {
		return nil, ErrNoTranslation
	}
	rows, err := s.db.Query(ctx, `SELECT source FROM paper_translation_units WHERE translation_id = $1 AND state = 'done' AND prompt <> $2
		ORDER BY position`, id, prompt)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (TranslationUnit, error) {
		var u TranslationUnit
		var src []byte
		if err := r.Scan(&src); err != nil {
			return u, err
		}
		return u, json.Unmarshal(src, &u)
	})
}

// UpdateTranslation translates again, at the cost of the reader who asks,
// the units of their translation of the paper done with a prompt other
// than prompt's version; the translation goes back in the queue, its
// requester not told again. ErrNoTranslation when there are none.
func (s *Service) UpdateTranslation(ctx context.Context, userID, paperID int64, prompt string) error {
	_, _, id, err := s.readerTranslation(ctx, userID, paperID)
	if err != nil {
		return err
	}
	if id == 0 {
		return ErrNoTranslation
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE paper_translation_units SET state = 'pending', payer_id = $3
		WHERE translation_id = $1 AND state = 'done' AND prompt <> $2`, id, prompt, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNoTranslation
	}
	// the translation shows the old words until the new ones come
	if _, err := tx.Exec(ctx, "UPDATE paper_translations SET state = 'queued', updated_at = now() WHERE id = $1 AND state = 'done'", id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// FailUnit marks a unit failed, and why.
func (s *Service) FailUnit(ctx context.Context, translationID int64, u PendingUnit, why string) error {
	defer s.sent.through(translationID, u)
	_, err := s.db.Exec(ctx, `UPDATE paper_translation_units SET state = 'failed', error = $4
		WHERE translation_id = $1 AND position = $2 AND round = $3 AND state = 'pending'`, translationID, u.Position, u.Round, why)
	return err
}

// PauseTranslation pauses a running translation, for why (credits, model).
func (s *Service) PauseTranslation(ctx context.Context, translationID int64, why string) error {
	_, err := s.db.Exec(ctx, "UPDATE paper_translations SET state = 'paused', paused = $2, updated_at = now() WHERE id = $1", translationID, why)
	return err
}

// FinishTranslation marks a translation done, unless more units came in
// (a retry, a redo) while it ran; then it goes back in the queue. The
// requester is told it is done, the first time only.
func (s *Service) FinishTranslation(ctx context.Context, j TranslationJob) error {
	tx, err := s.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var pending, notified bool
	var failed int
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM paper_translation_units WHERE translation_id = $1 AND state = 'pending'), notified,
		(SELECT count(*) FROM paper_translation_units WHERE translation_id = $1 AND state = 'failed')
		FROM paper_translations WHERE id = $1 FOR UPDATE`, j.ID).Scan(&pending, &notified, &failed); err != nil {
		return err
	}
	if pending {
		if _, err := tx.Exec(ctx, "UPDATE paper_translations SET state = 'queued', updated_at = now() WHERE id = $1", j.ID); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, "UPDATE paper_translations SET state = 'done', notified = true, updated_at = now() WHERE id = $1", j.ID); err != nil {
		return err
	}
	if !notified && j.RequestedBy != nil {
		if err := notify.Send(ctx, tx, *j.RequestedBy, notify.TranslationDone,
			notify.TranslationPayload{PaperID: j.PaperID, PaperTitle: j.PaperTitle, Failed: failed}); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// UnitView is a unit of a translation as the reader reads it: the ids of
// the sentences it translates, where it stands, and once done its
// translation.
type UnitView struct {
	ID     string   `json:"id"`
	Kind   UnitKind `json:"kind"`
	State  string   `json:"state"`
	Error  string   `json:"error,omitempty"`
	Source []string `json:"source"`
	// Translating: it is with the model now, in the batch on its way (a
	// unit being updated is done and translating)
	Translating bool `json:"translating,omitempty"`
	TranslatedUnit
}

// TranslationText is the reader's translation of the paper, unit by unit
// in reading order.
func (s *Service) TranslationText(ctx context.Context, userID, paperID int64) ([]UnitView, error) {
	_, _, id, err := s.readerTranslation(ctx, userID, paperID)
	if err != nil {
		return nil, err
	}
	if id == 0 {
		return nil, ErrNoTranslation
	}
	rows, err := s.db.Query(ctx, `SELECT unit_id, source->>'kind', state, error, jsonb_path_query_array(source, '$.sentences[*].id'), result, round
		FROM paper_translation_units WHERE translation_id = $1 ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (UnitView, error) {
		var u UnitView
		var src, result []byte
		var round int
		if err := r.Scan(&u.ID, &u.Kind, &u.State, &u.Error, &src, &result, &round); err != nil {
			return u, err
		}
		if u.State != "failed" {
			u.Error = ""
		}
		u.Translating = u.State == "pending" && s.sent.has(id, u.ID, round)
		if err := json.Unmarshal(src, &u.Source); err != nil {
			return u, err
		}
		u.Sentences = []TranslatedSentence{}
		if result == nil {
			return u, nil
		}
		// a unit being updated reads as it was until it is done again
		if u.State == "pending" {
			u.State = "done"
		}
		return u, json.Unmarshal(result, &u.TranslatedUnit)
	})
}

// Sending tells that the units are with the model now, for the
// translation's readers to see, until each is kept or failed (KeepUnit,
// FailUnit) or done is called, once the batch is through. It is kept in
// memory: a batch the server stopped while it was on its way is not on
// its way, its units are pending again.
func (s *Service) Sending(translationID int64, units []PendingUnit) (done func()) {
	return s.sent.put(translationID, units)
}

// sentUnit is a unit of a round: a redo's units have the same ids as the
// round before, whose batch may still be on its way.
type sentUnit struct {
	id    string
	round int
}

// inFlight are the units of each translation with the model now: its
// batch on its way, one at a time (a translation runs on one worker).
type inFlight struct {
	mu      sync.Mutex
	batches map[int64]*sentBatch
}

// sentBatch is one batch's units still with the model; done ends that
// batch alone, not one sent after it.
type sentBatch struct{ units map[sentUnit]bool }

func (f *inFlight) put(translationID int64, units []PendingUnit) func() {
	b := &sentBatch{units: make(map[sentUnit]bool, len(units))}
	for _, u := range units {
		b.units[sentUnit{u.ID, u.Round}] = true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.batches == nil {
		f.batches = map[int64]*sentBatch{}
	}
	f.batches[translationID] = b
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.batches[translationID] == b {
			delete(f.batches, translationID)
		}
	}
}

// through takes a unit kept or failed out of its batch: retried, it waits
// for a batch of its own.
func (f *inFlight) through(translationID int64, u PendingUnit) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if b := f.batches[translationID]; b != nil {
		delete(b.units, sentUnit{u.ID, u.Round})
	}
}

// has tells whether the unit of the round is with the model now.
func (f *inFlight) has(translationID int64, id string, round int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	b := f.batches[translationID]
	return b != nil && b.units[sentUnit{id, round}]
}

package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/credits"
	"github.com/Bank5y/keine/internal/lookup"
	"github.com/Bank5y/keine/internal/paper"
)

// A paper's full translation (#255) runs in the background, batch by
// batch, on the translation model: the reader's own model when they set
// one up (free), else the site's, each batch charged to whoever pays for
// its units by what it used.

// translatingAtOnce is how many translations run side by side.
const translatingAtOnce = 2

// batchAttempts is how often a batch is sent before its units fail: once,
// and twice more, backing off.
const batchAttempts = 3

// translationTurn is the model a unit paid for by payer is translated on:
// the payer's own model, or the site's translation model (payer nil: the
// site pays, on its own model).
func (s *Server) translationTurn(ctx context.Context, payer *int64) (assistant.Turn, error) {
	if payer == nil {
		return s.models.ForTurn(ctx, assistant.TurnTranslation)
	}
	return s.readerTurn(ctx, *payer, assistant.TurnTranslation)
}

// writeTranslationModelError is writeOwnModelError, with a site that has
// no translation model told as such.
func writeTranslationModelError(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, assistant.ErrAssistantUnavailable) {
		slog.Warn("translation unavailable", "err", err)
		writeError(w, http.StatusConflict, "translation_unavailable", "站点还没有配置翻译模型，暂时不能翻译全文")
		return false
	}
	return writeOwnModelError(w, r, err)
}

func writeTranslationError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case errors.Is(err, paper.ErrTranslationExists):
		writeError(w, http.StatusConflict, "translation_exists", "这篇论文已经开始翻译了")
	case errors.Is(err, paper.ErrNoTranslation):
		writeError(w, http.StatusNotFound, "no_translation", "没有可以继续或重试的翻译")
	case errors.Is(err, paper.ErrNotRequester):
		writeError(w, http.StatusForbidden, "not_requester", "只有发起翻译的人可以继续翻译")
	case errors.Is(err, paper.ErrNothingToTranslate):
		writeError(w, http.StatusUnprocessableEntity, "nothing_to_translate", "正文里没有可以翻译的文字")
	default:
		return writePaperError(w, r, err)
	}
	return false
}

// translationEstimate is what translating some units is expected to cost,
// by their source tokens: each batch's request (the prompt and its
// sentences) at the input rate, and a translation half again as long as
// its source at the output rate. Nothing on the reader's own model.
func translationEstimate(units []paper.TranslationUnit, turn assistant.Turn) float64 {
	if turn.Own {
		return 0
	}
	prompt := assistant.EstimateTokens(assistant.TranslationPrompt.System) + 50
	var in, out int64
	for rest := units; len(rest) > 0; {
		n := paper.NextBatch(rest, paper.BatchTokens)
		in += int64(prompt)
		for _, u := range rest[:n] {
			in += int64(u.Tokens())
			out += int64(u.Tokens()) * 3 / 2
		}
		rest = rest[n:]
	}
	return credits.Cost(assistant.Usage{Input: &in, Output: &out}, 0, turn.Rates)
}

// estimateView is the estimate the card shows before a translation starts.
type estimateView struct {
	Credits float64 `json:"credits"`
	// Own: the reader's own model translates it, at no credits.
	Own bool `json:"own"`
	// API: the reader's external translation API translates it, at no credits.
	API      bool   `json:"api,omitempty"`
	Provider string `json:"provider,omitempty"`
}

// translationEstimateView computes what starting or updating a translation is
// expected to cost (nil when no model or API key is configured).
func (s *Server) translationEstimateView(ctx context.Context, userID, paperID int64, st paper.TranslationStatus) (*estimateView, error) {
	if st.State != paper.TranslationNone && (st.State != paper.TranslationDone || st.Outdated == 0) {
		return nil, nil
	}
	mode, err := s.lookupModes.Of(ctx, userID)
	if err != nil {
		return nil, err
	}
	if mode == lookup.ModeAPI {
		if tr, err := s.translationAPIs.TranslatorFor(ctx, userID); err == nil {
			return &estimateView{Credits: 0, API: true, Provider: tr.Provider().DisplayName()}, nil
		}
		return nil, nil
	}
	turn, err := s.translationTurn(ctx, &userID)
	if err != nil {
		return nil, nil
	}
	var units []paper.TranslationUnit
	if st.State == paper.TranslationNone {
		units, err = s.papers.TranslationUnitsOf(ctx, userID, paperID)
	} else {
		units, err = s.papers.OutdatedUnits(ctx, userID, paperID, assistant.TranslationPrompt.Version)
	}
	if err != nil {
		return nil, err
	}
	return &estimateView{Credits: translationEstimate(units, turn), Own: turn.Own}, nil
}

// ensureTranslationReady checks that the reader can translate on their current
// path (ModeAPI credentials, or an AI translation model and sufficient credits).
// When unitsFn is nil, it checks that positive credits remain.
func (s *Server) ensureTranslationReady(
	w http.ResponseWriter,
	r *http.Request,
	allowDict bool,
	creditAction string,
	unitsFn func(context.Context) ([]paper.TranslationUnit, error),
) bool {
	ctx, viewer := r.Context(), currentUser(r)
	var mode lookup.Mode
	var err error
	if allowDict {
		mode, err = s.lookupModes.Of(ctx, viewer.ID)
		if err != nil {
			writeInternal(w, r, err)
			return false
		}
	} else {
		mode, err = s.canTranslatePath(ctx, viewer.ID)
		if !writeLookupError(w, r, err) {
			return false
		}
	}
	if mode == lookup.ModeAPI {
		_, err := s.translationAPIs.TranslatorFor(ctx, viewer.ID)
		return writeTranslationAPIError(w, r, err)
	}
	turn, err := s.translationTurn(ctx, &viewer.ID)
	if !writeTranslationModelError(w, r, err) {
		return false
	}
	if turn.Own {
		return true
	}
	if unitsFn == nil {
		return writeRunCreditsError(w, r, s.creditsLeft(ctx, viewer.ID), creditAction)
	}
	units, err := unitsFn(ctx)
	if !writeTranslationError(w, r, err) {
		return false
	}
	return writeRunCreditsError(w, r, s.credits.Afford(ctx, viewer.ID, translationEstimate(units, turn)), creditAction)
}

// showPaperTranslation is the reader's translation of a paper: its status
// and progress, and what it is expected to cost before it starts, or to
// update its outdated units once done (estimate null when no model or API
// can translate it).
func (s *Server) showPaperTranslation(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	st, err := s.papers.TranslationStatus(ctx, viewer.ID, id, assistant.TranslationPrompt.Version)
	if !writeTranslationError(w, r, err) {
		return
	}
	est, err := s.translationEstimateView(ctx, viewer.ID, id, st)
	if !writeTranslationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"translation": st, "estimate": est})
}

// readPaperTranslation is the reader's translation of a paper as the
// translated and side-by-side views read it: its status, and each unit's
// translation so far.
func (s *Server) readPaperTranslation(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	units, err := s.papers.TranslationText(ctx, viewer.ID, id)
	if !writeTranslationError(w, r, err) {
		return
	}
	st, err := s.papers.TranslationStatus(ctx, viewer.ID, id, assistant.TranslationPrompt.Version)
	if !writeTranslationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"translation": st, "units": units})
}

// startPaperTranslation starts the reader's translation of a paper, when
// they can afford what it is expected to cost (or have a translation API key).
func (s *Server) startPaperTranslation(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	// starting one is disallowed on the dict path (#276, #278); one under way may be finished
	if !s.ensureTranslationReady(w, r, false, "全文翻译", func(ctx context.Context) ([]paper.TranslationUnit, error) {
		return s.papers.TranslationUnitsOf(ctx, viewer.ID, id)
	}) {
		return
	}
	if !writeTranslationError(w, r, s.papers.StartTranslation(ctx, viewer.ID, id)) {
		return
	}
	s.translateSoon()
	s.writeTranslationStatus(w, r, id, http.StatusAccepted)
}

func (s *Server) writeTranslationStatus(w http.ResponseWriter, r *http.Request, id int64, status int) {
	st, err := s.papers.TranslationStatus(r.Context(), currentUser(r).ID, id, assistant.TranslationPrompt.Version)
	if !writeTranslationError(w, r, err) {
		return
	}
	writeJSON(w, status, map[string]any{"translation": st, "estimate": nil})
}

// continuePaperTranslation puts the requester's paused translation back
// in the queue, once they have credits left (or a configured translation API).
func (s *Server) continuePaperTranslation(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	if !s.ensureTranslationReady(w, r, true, "全文翻译", nil) {
		return
	}
	if !writeTranslationError(w, r, s.papers.ContinueTranslation(ctx, viewer.ID, id)) {
		return
	}
	s.translateSoon()
	s.writeTranslationStatus(w, r, id, http.StatusOK)
}

// retryPaperTranslationUnit translates a failed unit again, at the cost
// of the reader who asks (or on their external translation API).
func (s *Server) retryPaperTranslationUnit(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	unitID := r.PathValue("unit")
	if !s.ensureTranslationReady(w, r, true, "翻译", func(ctx context.Context) ([]paper.TranslationUnit, error) {
		units, err := s.papers.TranslationUnitsOf(ctx, viewer.ID, id)
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(units, func(u paper.TranslationUnit) bool { return u.ID == unitID })
		if i < 0 {
			return nil, paper.ErrNoTranslation
		}
		return units[i : i+1], nil
	}) {
		return
	}
	if _, err := s.papers.RetryUnit(ctx, viewer.ID, id, unitID); !writeTranslationError(w, r, err) {
		return
	}
	s.translateSoon()
	s.writeTranslationStatus(w, r, id, http.StatusOK)
}

// updatePaperTranslation translates again, at the cost of the reader who
// asks (or on their external translation API), the units of their
// translation done with an older version of the translation prompt.
func (s *Server) updatePaperTranslation(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	if !s.ensureTranslationReady(w, r, false, "更新译文", func(ctx context.Context) ([]paper.TranslationUnit, error) {
		return s.papers.OutdatedUnits(ctx, viewer.ID, id, assistant.TranslationPrompt.Version)
	}) {
		return
	}
	if !writeTranslationError(w, r, s.papers.UpdateTranslation(ctx, viewer.ID, id, assistant.TranslationPrompt.Version)) {
		return
	}
	s.translateSoon()
	s.writeTranslationStatus(w, r, id, http.StatusAccepted)
}

// redoPaperTranslation translates the admin's translation of a paper (the
// shared one, when the licence lets it be shared) again from the start,
// on the site's model and at the site's cost.
func (s *Server) redoPaperTranslation(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	if _, err := s.translationTurn(ctx, nil); !writeTranslationModelError(w, r, err) {
		return
	}
	if !writeTranslationError(w, r, s.papers.RedoTranslation(ctx, viewer.ID, id)) {
		return
	}
	s.translateSoon()
	s.writeTranslationStatus(w, r, id, http.StatusAccepted)
}

// translatePapersInBackground starts the translators: each takes the next
// translation in the queue and runs it through, once now and again each
// time translateSoon asks.
func (s *Server) translatePapersInBackground() {
	for range translatingAtOnce {
		select { // once now, unless asked already
		case s.translating <- struct{}{}:
		default:
		}
		s.building.Add(1)
		go func() {
			defer s.building.Done()
			for {
				select {
				case <-s.buildCtx.Done():
					return
				case <-s.translating:
					for s.buildCtx.Err() == nil {
						j, ok, err := s.papers.ClaimTranslation(s.buildCtx)
						if err != nil && s.buildCtx.Err() == nil {
							slog.Warn("translation not claimed", "err", err)
						}
						if !ok {
							break
						}
						s.runTranslation(s.buildCtx, j)
					}
				}
			}
		}()
	}
}

// translateSoon tells the translators there may be translations to run.
func (s *Server) translateSoon() {
	select {
	case s.translating <- struct{}{}:
	default:
	}
}

// runTranslation translates a translation's pending units batch by batch
// until none is left, it is paused, or the server stops (it is left
// running then, and the next start puts it back in the queue).
func (s *Server) runTranslation(ctx context.Context, j paper.TranslationJob) {
	keep := context.WithoutCancel(ctx)
	apiHalted := map[int64]string{}
	for ctx.Err() == nil {
		pending, err := s.papers.PendingUnits(ctx, j.ID)
		if err != nil {
			if ctx.Err() == nil {
				slog.Error("translation units not read", "translation", j.ID, "err", err)
				_ = s.papers.PauseTranslation(keep, j.ID, "model")
			}
			return
		}
		if len(pending) == 0 {
			if err := s.papers.FinishTranslation(keep, j); err != nil {
				slog.Error("translation not finished", "translation", j.ID, "err", err)
			}
			return
		}
		batch := samePayer(pending)
		batch = batch[:paper.NextBatch(sources(batch), paper.BatchTokens)]
		payer := batch[0].Payer
		if payer != nil {
			mode, err := s.lookupModes.Of(ctx, *payer)
			if err != nil {
				if ctx.Err() == nil {
					slog.Error("lookup mode not read", "translation", j.ID, "err", err)
					s.pauseBroken(keep, j)
				}
				return
			}
			if mode == lookup.ModeAPI {
				if code, halted := apiHalted[*payer]; halted {
					if !s.failUnits(keep, j, batch, code) {
						return
					}
					continue
				}
				done := s.papers.Sending(j.ID, batch)
				ok := s.translateBatchAPI(ctx, j, *payer, batch, apiHalted)
				done()
				if !ok {
					return
				}
				continue
			}
		}
		requester := payer != nil && j.RequestedBy != nil && *payer == *j.RequestedBy
		turn, err := s.translationTurn(ctx, payer)
		if err == nil && payer != nil && !turn.Own {
			err = s.creditsLeft(ctx, *payer)
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			why := "model"
			var short *credits.InsufficientError
			if errors.As(err, &short) {
				why = "credits"
			}
			if requester {
				// its requester continues it once they can
				if err := s.papers.PauseTranslation(keep, j.ID, why); err != nil {
					slog.Error("translation not paused", "translation", j.ID, "err", err)
				}
				return
			}
			code := "credits_insufficient"
			if why == "model" {
				code = "translation_unavailable"
			}
			if !s.failUnits(keep, j, batch, code) {
				return
			}
			continue
		}
		done := s.papers.Sending(j.ID, batch)
		ok := s.translateBatch(ctx, j, turn, batch)
		done()
		if !ok {
			return
		}
	}
}

// creditsLeft is an InsufficientError once the reader has used up today's
// credits (ADR 0010: a translation under way may overdraw, as a run may;
// it pauses once nothing is left, and 继续 asks the same).
func (s *Server) creditsLeft(ctx context.Context, userID int64) error {
	a, err := s.credits.Account(ctx, userID)
	if err != nil {
		return err
	}
	if a.Remaining != nil && *a.Remaining <= 0 {
		return &credits.InsufficientError{Remaining: *a.Remaining}
	}
	return nil
}

// samePayer is the pending units from the first that the same reader (or
// the site) pays for.
func samePayer(units []paper.PendingUnit) []paper.PendingUnit {
	same := func(a, b *int64) bool { return a == nil && b == nil || a != nil && b != nil && *a == *b }
	n := 1
	for n < len(units) && same(units[n].Payer, units[0].Payer) {
		n++
	}
	return units[:n]
}

func sources(units []paper.PendingUnit) []paper.TranslationUnit {
	out := make([]paper.TranslationUnit, len(units))
	for i, u := range units {
		out[i] = u.TranslationUnit
	}
	return out
}

// translateBatch sends a batch and keeps the units whose translation
// checks out; each other unit is sent again alone, and when its sentences
// still do not align, kept whole if its placeholders all came back (#244).
// It tells whether the translation goes on: not once what it found could
// not be kept (the translation is paused then, so it does not spin).
func (s *Server) translateBatch(ctx context.Context, j paper.TranslationJob, turn assistant.Turn, batch []paper.PendingUnit) bool {
	return s.translateBatchWith(ctx, j, batch, func(units []paper.PendingUnit) ([]paper.SourceSentence, string, bool, bool) {
		reply, err := s.askTranslation(ctx, j, turn, units)
		if err != nil {
			if ctx.Err() != nil {
				return nil, "", false, false
			}
			code, _ := runFailure(ctx, "paper translation", err)
			return nil, code, false, false
		}
		items, _ := paper.ReadReply(reply)
		return items, "", false, true
	})
}

func isHaltingAPIReason(r lookup.Reason) bool {
	return r == lookup.ReasonNoKey || r == lookup.ReasonInvalidKey || r == lookup.ReasonQuota
}

func (s *Server) translateBatchAPI(ctx context.Context, j paper.TranslationJob, userID int64, batch []paper.PendingUnit, apiHalted map[int64]string) bool {
	keep := context.WithoutCancel(ctx)
	tr, err := s.translationAPIs.TranslatorFor(ctx, userID)
	if err != nil {
		if ctx.Err() != nil {
			return false
		}
		var te *lookup.TranslateError
		if errors.As(err, &te) {
			code := apiFailureCode(te.Reason)
			if isHaltingAPIReason(te.Reason) && apiHalted != nil {
				apiHalted[userID] = code
			}
			return s.failUnits(keep, j, batch, code)
		}
		slog.Error("translation api not read", "translation", j.ID, "err", err)
		s.pauseBroken(keep, j)
		return false
	}
	return s.translateBatchWith(ctx, j, batch, func(units []paper.PendingUnit) ([]paper.SourceSentence, string, bool, bool) {
		items, err := s.askAPITranslation(ctx, tr, units)
		if err != nil {
			if ctx.Err() != nil {
				return nil, "", false, false
			}
			slog.Warn("api paper translation failed", "provider", tr.Provider(), "err", err)
			reason := lookup.ErrorReason(err)
			code := apiFailureCode(reason)
			halted := isHaltingAPIReason(reason)
			if halted && apiHalted != nil {
				apiHalted[userID] = code
			}
			return nil, code, halted, false
		}
		return items, "", false, true
	})
}

type batchSender func(units []paper.PendingUnit) (items []paper.SourceSentence, failCode string, halt bool, ok bool)

func (s *Server) translateBatchWith(ctx context.Context, j paper.TranslationJob, batch []paper.PendingUnit, ask batchSender) bool {
	keep := context.WithoutCancel(ctx)
	items, failCode, _, ok := ask(batch)
	if !ok {
		if ctx.Err() == nil {
			return s.failUnits(keep, j, batch, failCode)
		}
		return false
	}
	good, bad := paper.CheckReply(sources(batch), items)
	byID := map[string]paper.PendingUnit{}
	for _, u := range batch {
		byID[u.ID] = u
	}
	for _, u := range batch {
		if t, ok := good[u.ID]; ok && !s.keepUnit(keep, j, u, t) {
			return false
		}
	}
	for idx, b := range bad {
		if ctx.Err() != nil {
			return false
		}
		u := byID[b.ID]
		items, failCode, halt, ok := ask([]paper.PendingUnit{u})
		if !ok {
			if ctx.Err() != nil {
				return false
			}
			if halt {
				rem := make([]paper.PendingUnit, 0, len(bad)-idx)
				for _, rb := range bad[idx:] {
					rem = append(rem, byID[rb.ID])
				}
				return s.failUnits(keep, j, rem, failCode)
			}
			if !s.failUnits(keep, j, []paper.PendingUnit{u}, failCode) {
				return false
			}
			continue
		}
		kept := true
		if good, _ := paper.CheckReply([]paper.TranslationUnit{b}, items); len(good) == 1 {
			kept = s.keepUnit(keep, j, u, good[u.ID])
		} else if whole, ok := paper.WholeOf(b, items); ok {
			kept = s.keepUnit(keep, j, u, whole)
		} else {
			kept = s.failUnits(keep, j, []paper.PendingUnit{u}, "misaligned")
		}
		if !kept {
			return false
		}
	}
	return true
}

func apiFailureCode(reason lookup.Reason) string {
	switch reason {
	case lookup.ReasonNoKey:
		return "api_no_key"
	case lookup.ReasonInvalidKey:
		return "api_invalid_key"
	case lookup.ReasonQuota:
		return "api_quota"
	default:
		return "api_error"
	}
}

func (s *Server) translationBackoff() time.Duration {
	if s.opts.TranslationBackoff > 0 {
		return s.opts.TranslationBackoff
	}
	return 2 * time.Second
}

func (s *Server) askAPITranslation(ctx context.Context, tr lookup.Translator, units []paper.PendingUnit) ([]paper.SourceSentence, error) {
	var sent []paper.SourceSentence
	var texts []string
	for _, u := range units {
		for _, src := range u.Sentences {
			sent = append(sent, src)
			texts = append(texts, src.Text)
		}
	}
	backoff := s.translationBackoff()
	for attempt := 1; ; attempt++ {
		translated, err := tr.TranslateBatchProtected(ctx, texts)
		if err == nil {
			items := make([]paper.SourceSentence, len(sent))
			for i, src := range sent {
				items[i] = paper.SourceSentence{ID: src.ID, Text: translated[i]}
			}
			return items, nil
		}
		if attempt == batchAttempts || ctx.Err() != nil || lookup.ErrorReason(err) != lookup.ReasonError {
			return nil, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(backoff * time.Duration(attempt)):
		}
	}
}

// askTranslation sends the units as one request, up to batchAttempts times
// while it fails, backing off; each attempt is charged to the units' payer.
func (s *Server) askTranslation(ctx context.Context, j paper.TranslationJob, turn assistant.Turn, units []paper.PendingUnit) (string, error) {
	var sentences []paper.SourceSentence
	for _, u := range units {
		sentences = append(sentences, u.Sentences...)
	}
	b, err := json.Marshal(sentences)
	if err != nil {
		return "", err
	}
	in := assistant.TranslationInput{PaperTitle: j.PaperTitle, Section: j.Titles[units[0].Section], Sentences: string(b)}
	var payer int64
	if units[0].Payer != nil {
		payer = *units[0].Payer
	}
	backoff := s.translationBackoff()
	for attempt := 1; ; attempt++ {
		run := assistant.Run{Turn: turn, Now: s.opts.Now, Deadline: s.opts.RunDeadline}
		reply, meta, err := assistant.Translate(ctx, run, in)
		s.recordRun(ctx, payer, assistant.TurnTranslation, turn, meta)
		if err == nil || attempt == batchAttempts || ctx.Err() != nil {
			return reply, err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(backoff * time.Duration(attempt)):
		}
	}
}

// keepUnit and failUnits keep what came of units; when that cannot be
// kept, the translation is paused, to be continued, and they tell false.
func (s *Server) keepUnit(ctx context.Context, j paper.TranslationJob, u paper.PendingUnit, t paper.TranslatedUnit) bool {
	if err := s.papers.KeepUnit(ctx, j.ID, u, t, assistant.TranslationPrompt.Version); err != nil {
		slog.Error("translation unit not kept", "translation", j.ID, "unit", u.ID, "err", err)
		s.pauseBroken(ctx, j)
		return false
	}
	return true
}

func (s *Server) failUnits(ctx context.Context, j paper.TranslationJob, units []paper.PendingUnit, why string) bool {
	for _, u := range units {
		if err := s.papers.FailUnit(ctx, j.ID, u, why); err != nil {
			slog.Error("translation unit failure not kept", "translation", j.ID, "unit", u.ID, "err", err)
			s.pauseBroken(ctx, j)
			return false
		}
	}
	return true
}

func (s *Server) pauseBroken(ctx context.Context, j paper.TranslationJob) {
	if err := s.papers.PauseTranslation(ctx, j.ID, "model"); err != nil {
		slog.Error("translation not paused", "translation", j.ID, "err", err)
	}
}

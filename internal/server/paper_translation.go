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
}

// showPaperTranslation is the reader's translation of a paper: its status
// and progress, and what it is expected to cost before it starts, or to
// update its outdated units once done (estimate null when no model can
// translate it).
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
	var est *estimateView
	if st.State == paper.TranslationNone || st.State == paper.TranslationDone && st.Outdated > 0 {
		if turn, err := s.translationTurn(ctx, &viewer.ID); err == nil {
			var units []paper.TranslationUnit
			if st.State == paper.TranslationNone {
				units, err = s.papers.TranslationUnitsOf(ctx, viewer.ID, id)
			} else {
				units, err = s.papers.OutdatedUnits(ctx, viewer.ID, id, assistant.TranslationPrompt.Version)
			}
			if !writeTranslationError(w, r, err) {
				return
			}
			est = &estimateView{Credits: translationEstimate(units, turn), Own: turn.Own}
		}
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
// they can afford what it is expected to cost.
func (s *Server) startPaperTranslation(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	// starting one is the AI path's (#276); one under way may be finished
	if !writeLookupError(w, r, s.onAIPath(ctx, viewer.ID)) {
		return
	}
	turn, err := s.translationTurn(ctx, &viewer.ID)
	if !writeTranslationModelError(w, r, err) {
		return
	}
	units, err := s.papers.TranslationUnitsOf(ctx, viewer.ID, id)
	if !writeTranslationError(w, r, err) {
		return
	}
	if !turn.Own && !writeRunCreditsError(w, r, s.credits.Afford(ctx, viewer.ID, translationEstimate(units, turn)), "全文翻译") {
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
// in the queue, once they have credits left.
func (s *Server) continuePaperTranslation(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	turn, err := s.translationTurn(ctx, &viewer.ID)
	if !writeTranslationModelError(w, r, err) {
		return
	}
	if !turn.Own && !writeRunCreditsError(w, r, s.creditsLeft(ctx, viewer.ID), "全文翻译") {
		return
	}
	if !writeTranslationError(w, r, s.papers.ContinueTranslation(ctx, viewer.ID, id)) {
		return
	}
	s.translateSoon()
	s.writeTranslationStatus(w, r, id, http.StatusOK)
}

// retryPaperTranslationUnit translates a failed unit again, at the cost
// of the reader who asks.
func (s *Server) retryPaperTranslationUnit(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	turn, err := s.translationTurn(ctx, &viewer.ID)
	if !writeTranslationModelError(w, r, err) {
		return
	}
	units, err := s.papers.TranslationUnitsOf(ctx, viewer.ID, id)
	if !writeTranslationError(w, r, err) {
		return
	}
	i := slices.IndexFunc(units, func(u paper.TranslationUnit) bool { return u.ID == r.PathValue("unit") })
	if i < 0 {
		writeTranslationError(w, r, paper.ErrNoTranslation)
		return
	}
	estimate := translationEstimate(units[i:i+1], turn)
	if !turn.Own && !writeRunCreditsError(w, r, s.credits.Afford(ctx, viewer.ID, estimate), "翻译") {
		return
	}
	if _, err := s.papers.RetryUnit(ctx, viewer.ID, id, r.PathValue("unit")); !writeTranslationError(w, r, err) {
		return
	}
	s.translateSoon()
	s.writeTranslationStatus(w, r, id, http.StatusOK)
}

// updatePaperTranslation translates again, at the cost of the reader who
// asks, the units of their translation done with an older version of the
// translation prompt.
func (s *Server) updatePaperTranslation(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	if !writeLookupError(w, r, s.onAIPath(ctx, viewer.ID)) {
		return
	}
	turn, err := s.translationTurn(ctx, &viewer.ID)
	if !writeTranslationModelError(w, r, err) {
		return
	}
	units, err := s.papers.OutdatedUnits(ctx, viewer.ID, id, assistant.TranslationPrompt.Version)
	if !writeTranslationError(w, r, err) {
		return
	}
	if !turn.Own && !writeRunCreditsError(w, r, s.credits.Afford(ctx, viewer.ID, translationEstimate(units, turn)), "更新译文") {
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
	keep := context.WithoutCancel(ctx)
	reply, err := s.askTranslation(ctx, j, turn, batch)
	if err != nil {
		if ctx.Err() == nil {
			code, _ := runFailure(ctx, "paper translation", err)
			return s.failUnits(keep, j, batch, code)
		}
		return false
	}
	items, _ := paper.ReadReply(reply)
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
	for _, b := range bad {
		if ctx.Err() != nil {
			return false
		}
		u := byID[b.ID]
		reply, err := s.askTranslation(ctx, j, turn, []paper.PendingUnit{u})
		if err != nil {
			if ctx.Err() != nil {
				return false
			}
			code, _ := runFailure(ctx, "paper translation", err)
			if !s.failUnits(keep, j, []paper.PendingUnit{u}, code) {
				return false
			}
			continue
		}
		items, _ := paper.ReadReply(reply)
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
	backoff := s.opts.TranslationBackoff
	if backoff <= 0 {
		backoff = 2 * time.Second
	}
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

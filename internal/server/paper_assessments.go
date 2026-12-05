package server

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/auth"
	"github.com/Bank5y/keine/internal/credits"
	"github.com/Bank5y/keine/internal/paper"
)

// A paper's difficulty assessment (#289) on the analysis model: the site's
// in the background at its cost, a reader's of their personal copy at
// theirs, on their own model when they set one up.

// assessmentBudget is the most tokens of a text an assessment reads.
const assessmentBudget = 30000

// assessmentInput is what the job's assessment reads on turn, its text cut
// to fit the model.
func assessmentInput(j paper.AssessmentJob, turn assistant.Turn) assistant.AssessmentInput {
	room := assistant.LimitsOf(turn).Hard - assistant.EstimateTokens(assistant.AssessmentPrompt.System) - 4000
	return j.AssessmentInput(max(min(assessmentBudget, room), 1000))
}

// assessmentEstimate is what assessing the reader's copy is expected to
// cost on turn; 0 on their own model.
func assessmentEstimate(j paper.AssessmentJob, turn assistant.Turn) float64 {
	if turn.Own {
		return 0
	}
	return credits.Estimate(assistant.EstimateMessages(assessmentInput(j, turn).Messages()), turn)
}

// assessPapersInBackground starts the assessor: it assesses every paper
// that has no assessment, or whose shared text is newer than the one its
// assessment read, once now, each time assessSoon asks, and every
// paper.AssessmentRetry for those that failed or found no model.
func (s *Server) assessPapersInBackground() {
	s.assessing = make(chan struct{}, 1)
	s.assessing <- struct{}{}
	s.building.Add(1)
	go func() {
		defer s.building.Done()
		t := time.NewTicker(paper.AssessmentRetry)
		defer t.Stop()
		for {
			select {
			case <-s.buildCtx.Done():
				return
			case <-t.C:
			case <-s.assessing:
			}
			s.assessPapers(s.buildCtx)
		}
	}()
}

// assessSoon tells the assessor there may be papers to assess.
func (s *Server) assessSoon() {
	select {
	case s.assessing <- struct{}{}:
	default:
	}
}

func (s *Server) assessPapers(ctx context.Context) {
	keep := context.WithoutCancel(ctx)
	for ctx.Err() == nil {
		j, ok, err := s.papers.NextAssessment(ctx, s.now())
		if err != nil || !ok {
			if err != nil && ctx.Err() == nil {
				slog.Warn("assessment not claimed", "err", err)
			}
			return
		}
		turn, err := s.models.ForTurn(ctx, assistant.TurnAnalysis)
		if err != nil {
			if !errors.Is(err, assistant.ErrAssistantUnavailable) && ctx.Err() == nil {
				slog.Warn("no model for assessments", "err", err)
			}
			return // tried again once one may be set up
		}
		// Site background paper difficulty assessment always runs with thinking off (#306).
		turn = assistant.ApplyRunToggles(turn, assistant.AnalysisSettings{})
		run := assistant.Run{Turn: turn, Now: s.opts.Now, Deadline: s.opts.RunDeadline}
		scores, meta, err := assistant.Assess(ctx, run, assessmentInput(j, turn))
		s.recordRun(ctx, 0, assistant.TurnAnalysis, turn, meta)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			runFailure(ctx, "paper assessment", err)
			err = s.papers.FailAssessment(keep, j.Paper.ID, s.now())
		} else {
			err = s.papers.KeepAssessment(keep, j, scores, assistant.AssessmentPrompt.Version)
		}
		if err != nil {
			slog.Error("assessment not kept", "paper", j.Paper.ID, "err", err)
			return
		}
	}
}

// assessmentView is a paper's assessment on its card, and for a paper the
// reader may assess from their personal copy, what that is expected to
// cost (nil until their copy is ready, or when the text is shared).
type assessmentView struct {
	Current  *paper.Assessment `json:"current"`
	Estimate *estimateView     `json:"estimate"`
}

func (s *Server) assessmentOf(ctx context.Context, viewer auth.User, id int64) (assessmentView, error) {
	var v assessmentView
	var err error
	if v.Current, err = s.papers.AssessmentFor(ctx, viewer.ID, id); err != nil {
		return v, err
	}
	j, err := s.papers.ReaderAssessment(ctx, viewer.ID, id)
	if errors.Is(err, paper.ErrAssessmentShared) || errors.Is(err, paper.ErrNoText) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	turn, err := s.readerTurn(ctx, viewer.ID, assistant.TurnAnalysis)
	if err != nil {
		return v, nil // asking tells why
	}
	v.Estimate = &estimateView{Credits: assessmentEstimate(j, turn), Own: turn.Own}
	return v, nil
}

func writeAssessmentError(w http.ResponseWriter, r *http.Request, err error) bool {
	if errors.Is(err, paper.ErrAssessmentShared) {
		writeError(w, http.StatusConflict, "assessment_shared", "这篇论文的正文全站共享，难度评估由站点依据正文给出")
		return false
	}
	return writePaperError(w, r, err)
}

// assessPaper assesses the paper from the reader's personal copy, for
// their eyes alone, and answers the card's assessment.
func (s *Server) assessPaper(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	viewer := currentUser(r)
	j, err := s.papers.ReaderAssessment(ctx, viewer.ID, id)
	if !writeAssessmentError(w, r, err) {
		return
	}
	turn, err := s.readerTurn(ctx, viewer.ID, assistant.TurnAnalysis)
	if !writeOwnModelError(w, r, err) {
		return
	}
	if !turn.Own && !writeRunCreditsError(w, r, s.credits.Afford(ctx, viewer.ID, assessmentEstimate(j, turn)), "难度评估") {
		return
	}
	run := assistant.Run{Turn: turn, Now: s.opts.Now, Deadline: s.opts.RunDeadline}
	scores, meta, err := assistant.Assess(ctx, run, assessmentInput(j, turn))
	s.recordRun(ctx, viewer.ID, assistant.TurnAnalysis, turn, meta)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"error": failedRunEvent(ctx, turn, "paper assessment", err)})
		return
	}
	if !writePaperError(w, r, s.papers.KeepAssessment(context.WithoutCancel(ctx), j, scores, assistant.AssessmentPrompt.Version)) {
		return
	}
	v, err := s.assessmentOf(ctx, viewer, id)
	if !writePaperError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"assessment": v})
}

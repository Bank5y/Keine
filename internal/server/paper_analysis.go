package server

import (
	"context"
	"log/slog"
	"net/http"
	"strings"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/auth"
	"github.com/Bank5y/keine/internal/course"
	"github.com/Bank5y/keine/internal/credits"
	"github.com/Bank5y/keine/internal/paper"
)

// A paper is analysed and explored as a lesson is (#253): the analysis
// reads the section of the selection and the references it cites, the
// paper tools read the rest.

// paperReading is the paper's text the reader reads, as the assistant
// reads it, with the paper.
func (s *Server) paperReading(ctx context.Context, viewer auth.User, paperID int64) (paper.Detail, paper.Text, paper.TextReading, error) {
	d, err := s.papers.Get(ctx, viewer.ID, paperID)
	if err != nil {
		return d, paper.Text{}, paper.TextReading{}, err
	}
	t, err := s.papers.ReadText(ctx, viewer.ID, paperID)
	if err != nil {
		return d, t, paper.TextReading{}, err
	}
	return d, t, paper.NewReading(t.HTML, t.Outline), nil
}

// citedAbstract is the abstract of a cited arXiv paper: from the library,
// or else from arXiv; "" when it cannot be had.
func (s *Server) citedAbstract(ctx context.Context, arxivID string) string {
	if a, ok := s.papers.Abstract(ctx, arxivID); ok {
		return a
	}
	m, err := s.opts.Arxiv.Meta(ctx, arxivID)
	if err != nil {
		return ""
	}
	return m.Abstract
}

// analyzePaper runs an analysis of a selection of a paper, as analyze
// does of a lesson's.
func (s *Server) analyzePaper(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	var in analysisRequest
	if !readJSON(w, r, &in) {
		return
	}
	question, ok := s.parseInquiryQuestion(w, r, in.Question)
	if !ok {
		return
	}
	ctx := r.Context()
	viewer := currentUser(r)
	turn, err := s.readerTurn(ctx, viewer.ID, assistant.TurnAnalysis)
	if !writeOwnModelError(w, r, err) {
		return
	}
	wantWeb, wantThinking, err := s.analysisRunToggles(ctx, viewer.ID, question, in)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	turn = assistant.ApplyRunToggles(turn, wantWeb, wantThinking)
	d, t, reading, err := s.paperReading(ctx, viewer, id)
	if !writePaperError(w, r, err) {
		return
	}
	q := anchor.Quote{Exact: in.Quote, Prefix: in.Prefix, Suffix: in.Suffix}
	translated := strings.TrimSpace(in.Translated)
	if !course.ValidTranslated(translated) {
		writeExplorationError(w, r, course.ErrBadInput)
		return
	}
	if !writeExplorationError(w, r, s.courses.CheckPaperOverlap(ctx, viewer, id, anchor.NewText(paper.TextOf(t.HTML)), q, translated)) {
		return
	}
	passage, marked := reading.Passage(d, q)
	passage.Translated = translated
	passage.Question = question
	if !marked {
		slog.Info("selection not marked in a section of the paper", "paper", id, "section", passage.SectionID)
	}
	var prompt assistant.Prompt
	if question != "" {
		prompt = assistant.PaperInquiryPromptOf(turn)
	} else {
		prompt = assistant.PaperAnalysisPromptOf(turn)
	}
	msgs := prompt.PaperMessages(passage)
	if assistant.EstimateMessages(msgs) > assistant.LimitsOf(turn).Input {
		writeRunError(w, r, assistant.ErrContextTooLong)
		return
	}
	if !turn.Own && !writeCreditsError(w, r, s.credits.Afford(ctx, viewer.ID, credits.Estimate(assistant.EstimateMessages(msgs), turn))) {
		return
	}
	sse, leave, ok := s.streamRun(w, r, viewer.ID)
	if !ok {
		return
	}
	defer leave()
	s.staged.drop(viewer.ID)

	run := assistant.Run{
		Turn:     turn,
		Tools:    append(assistant.PaperTools(reading.Shelf(s.citedAbstract)), s.opts.ExtraTools...),
		Web:      turn.Web,
		Now:      s.opts.Now,
		Deadline: s.opts.RunDeadline,
	}
	a, reply, meta, ok := s.runSelection(ctx, sse, viewer.ID, turn, run, msgs, question)
	if !ok {
		return
	}
	analysisID := s.staged.keep(viewer.ID, stagedAnalysis{
		paperID: id, quote: q, translated: translated, question: question, reply: reply,
		analysis: a, snapshot: buildSnapshot(prompt, "section", msgs),
		until: s.opts.Now().Add(analysisTTL), meta: newTurnMeta(turn, prompt, meta),
	})
	_ = sse.send("done", analysisDone{AnalysisID: analysisID, Analysis: analysisDoneOf(a, question, reply), Degraded: meta.Degraded, Sources: meta.Sources})
}

func (s *Server) listPaperExplorations(w http.ResponseWriter, r *http.Request) {
	id, text, ok := s.paperText(w, r)
	if !ok {
		return
	}
	list, err := s.courses.PaperExplorations(r.Context(), currentUser(r), id, text)
	if !writeExplorationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"explorations": list})
}

// pinPaperExploration keeps the reader's analysis of a paper as an
// exploration, as pinExploration does on a lesson.
func (s *Server) pinPaperExploration(w http.ResponseWriter, r *http.Request) {
	id, text, ok := s.paperText(w, r)
	if !ok {
		return
	}
	var in struct {
		AnalysisID string `json:"analysisId"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	user := currentUser(r)
	a, ok := s.staged.findAt(user.ID, in.AnalysisID, stagedAnalysis{paperID: id}, s.opts.Now())
	if !ok {
		writeExplorationError(w, r, assistant.ErrAnalysisExpired)
		return
	}
	e, err := s.courses.PinPaper(r.Context(), user, id, text, course.Pin{
		Quote: a.quote, Translated: a.translated, Question: a.question, Title: a.analysis.Title, Concept: a.analysis.Concept, Explanation: a.analysis.Explanation,
		Snapshot: a.snapshot, Reply: a.turnReply(), Meta: a.meta,
	})
	if !writeExplorationError(w, r, err) {
		return
	}
	s.staged.forget(user.ID, in.AnalysisID)
	writeJSON(w, http.StatusCreated, e)
}

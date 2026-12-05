package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/course"
	"github.com/Bank5y/keine/internal/credits"
	"github.com/Bank5y/keine/internal/lessonctx"
)

// analysisRequest is a selection to analyze or inquire about.
type analysisRequest struct {
	Quote  string `json:"quote"`
	Prefix string `json:"prefix"`
	Suffix string `json:"suffix"`
	// Length is the reader's choice of how much of a long lesson to send.
	Length assistant.Length `json:"length"`
	// Translated is what the reader selected in a paper's translation
	// (#257), when the quote is the original it was mapped to.
	Translated string `json:"translated"`
	// Question turns the request into a free-form inquiry when non-empty.
	Question string `json:"question"`
	// WebSearch and Thinking allow per-inquiry overrides (#308); ignored for
	// plain selection analysis, which reads personal analysis settings.
	WebSearch *bool `json:"webSearch,omitempty"`
	Thinking  *bool `json:"thinking,omitempty"`
}

func (s *Server) analysisRunToggles(ctx context.Context, userID int64, question string, in analysisRequest) (wantWeb, wantThinking bool, err error) {
	prefs, err := s.models.AnalysisSettings(ctx, userID)
	if err != nil {
		return false, false, err
	}
	wantWeb, wantThinking = prefs.WebSearch, prefs.Thinking
	if question != "" {
		if in.WebSearch != nil {
			wantWeb = *in.WebSearch
		}
		if in.Thinking != nil {
			wantThinking = *in.Thinking
		}
	}
	return wantWeb, wantThinking, nil
}

// writeRunError answers a run turned away before it started (#131); it
// returns true for none.
func writeRunError(w http.ResponseWriter, r *http.Request, err error) bool {
	var length *assistant.LengthChoiceError
	switch {
	case err == nil:
		return true
	case errors.As(err, &length):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": apiError{
			Code: "length_choice_required", Message: "这一讲比较长，请选择要放入多少正文。", Length: length,
		}})
	case errors.Is(err, assistant.ErrContextTooLong):
		writeError(w, http.StatusUnprocessableEntity, "context_too_long", "这次要发送的内容超过了模型能读的长度，可以改选「只看相关小节」或缩短选区。")
	case errors.Is(err, assistant.ErrReportTooLong):
		writeError(w, http.StatusUnprocessableEntity, "report_too_long", "对话过长，暂时无法生成探索报告。")
	case errors.Is(err, assistant.ErrBusy):
		writeError(w, http.StatusServiceUnavailable, "busy", "现在使用的人比较多，请稍后再试。")
	case errors.Is(err, assistant.ErrRunInProgress):
		writeError(w, http.StatusConflict, "run_in_progress", "你有一个分析还在进行，结束后再试。")
	case errors.Is(err, assistant.ErrNodeBusy):
		writeError(w, http.StatusConflict, "node_run_in_progress", "这个节点正在生成回答，请等待完成或先停止后再试。")
	case errors.Is(err, assistant.ErrTooManyRuns):
		writeError(w, http.StatusTooManyRequests, "too_many_runs", "同时进行的后台探索任务已达上限（最多 3 个），请等待其中一个完成或停止后再试。")
	default:
		writeInternal(w, r, err)
	}
	return false
}

// analyze runs an analysis of a selection (ADR 0008). Whatever stops it
// from starting is a JSON error; once it starts, the answer streams as
// Server-Sent Events: delta, then done or error. A reader who goes away
// cancels the run.
func (s *Server) analyze(w http.ResponseWriter, r *http.Request) {
	id, lessonID, ok := lessonParams(w, r)
	if !ok {
		return
	}
	var in analysisRequest
	if !readJSON(w, r, &in) {
		return
	}
	if !assistant.ValidLength(in.Length) {
		writeError(w, http.StatusBadRequest, "bad_request", "请求格式不正确")
		return
	}
	question, ok := s.parseInquiryQuestion(w, r, in.Question)
	if !ok {
		return
	}
	ctx := r.Context()
	user := currentUser(r).ID
	turn, err := s.readerTurn(ctx, user, assistant.TurnAnalysis)
	if !writeOwnModelError(w, r, err) {
		return
	}
	wantWeb, wantThinking, err := s.analysisRunToggles(ctx, user, question, in)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	turn = assistant.ApplyRunToggles(turn, wantWeb, wantThinking)
	p, err := s.courses.Passage(ctx, currentUser(r), id, lessonID, anchor.Quote{Exact: in.Quote, Prefix: in.Prefix, Suffix: in.Suffix})
	if !writeAnnotationError(w, r, err) {
		return
	}
	if !writeExplorationError(w, r, s.courses.CheckOverlap(ctx, currentUser(r), p)) {
		return
	}
	if !p.Marked {
		// the model still gets the quote, but not which of its places
		slog.Warn("selection not marked in the lesson source", "course", id, "lesson", lessonID)
	}

	var (
		msgs   []assistant.Message
		narrow bool
		prompt assistant.Prompt
	)
	if question != "" {
		msgs, narrow, err = lessonctx.InquiryMessages(p, in.Quote, question, in.Length, turn)
		prompt = assistant.InquiryPromptOf(turn)
	} else {
		msgs, narrow, err = lessonctx.AnalysisMessages(p, in.Quote, in.Length, turn)
		prompt = assistant.AnalysisPromptOf(turn)
	}
	if !writeRunError(w, r, err) {
		return
	}
	if !turn.Own && !writeCreditsError(w, r, s.credits.Afford(ctx, user, credits.Estimate(assistant.EstimateMessages(msgs), turn))) {
		return
	}
	sse, leave, ok := s.streamRun(w, r, user)
	if !ok {
		return
	}
	defer leave()
	// the reader's analysis not pinned is gone once a new one starts
	s.staged.drop(user)

	run := assistant.Run{
		Turn:        turn,
		Tools:       append(assistant.CourseTools(lessonctx.NewLibrary(s.courses, currentUser(r), p.Course)), s.opts.ExtraTools...),
		Web:         turn.Web,
		Now:         s.opts.Now,
		Deadline:    s.opts.RunDeadline,
		IdleTimeout: s.opts.IdleTimeout,
	}
	a, reply, meta, ok := s.runSelection(ctx, sse, user, turn, run, msgs, question)
	if !ok {
		return
	}
	lessonText := "full"
	if narrow {
		lessonText = "related"
	}
	analysisID := s.staged.keep(user, stagedAnalysis{
		courseID: id, lessonID: lessonID, quote: anchor.Quote{Exact: in.Quote, Prefix: in.Prefix, Suffix: in.Suffix},
		question: question, reply: reply, analysis: a, snapshot: buildSnapshot(prompt, lessonText, msgs),
		until: s.opts.Now().Add(analysisTTL), meta: newTurnMeta(turn, prompt, meta),
	})
	_ = sse.send("done", analysisDone{AnalysisID: analysisID, Analysis: analysisDoneOf(a, question, reply), Degraded: meta.Degraded, Sources: meta.Sources})
}

func (s *Server) parseInquiryQuestion(w http.ResponseWriter, r *http.Request, raw string) (string, bool) {
	q := strings.TrimSpace(raw)
	if utf8.RuneCountInString(q) > course.MaxQuestion {
		writeExplorationError(w, r, course.ErrQuestionTooLong)
		return "", false
	}
	return q, true
}

func analysisDoneOf(a assistant.Analysis, question, reply string) assistant.Analysis {
	if question != "" {
		return assistant.Analysis{Explanation: reply}
	}
	return a
}

func questionTitle(q string) string {
	s := strings.Join(strings.Fields(q), " ")
	r := []rune(s)
	if len(r) <= 40 {
		return s
	}
	return string(r[:40]) + "…"
}

func buildSnapshot(prompt assistant.Prompt, lessonText string, msgs []assistant.Message) analysisSnapshot {
	snapshot := analysisSnapshot{Version: 1, Prompt: prompt.Version, LessonText: lessonText}
	for _, m := range msgs {
		snapshot.Messages = append(snapshot.Messages, snapshotMessage{Role: m.Role, Content: m.Content})
	}
	return snapshot
}

func (s *Server) runSelection(ctx context.Context, sse *eventStream, user int64, turn assistant.Turn, run assistant.Run, msgs []assistant.Message, question string) (assistant.Analysis, string, assistant.Meta, bool) {
	sink := assistant.Sink{
		Delta: func(d assistant.Delta) error {
			if question != "" && !d.Reset && d.Part == "" {
				d.Part = assistant.PartExplanation
			}
			return sse.send("delta", d)
		},
		Activity: func(a assistant.Activity) error { return sse.send("activity", a) },
	}
	var (
		a     assistant.Analysis
		reply string
		meta  assistant.Meta
		err   error
	)
	if question != "" {
		reply, meta, err = assistant.Inquire(ctx, run, msgs, sink)
		if err == nil {
			a = assistant.Analysis{Title: questionTitle(question), Explanation: reply}
		}
	} else {
		a, meta, err = assistant.Analyze(ctx, run, msgs, sink)
	}
	s.recordRun(ctx, user, assistant.TurnAnalysis, turn, meta)
	if err != nil {
		_ = sse.send("error", failedRunEvent(ctx, turn, "analysis", err))
		return assistant.Analysis{}, "", meta, false
	}
	return a, reply, meta, true
}

// analysisDone is the done event of an analysis: the ID to pin it by
// (#133), the three parts, the capabilities that went off (the reader is
// told the run got no web results, which never goes into the document),
// and the turn's source list (ADR 0008), of which the page shows only
// whether there is any.
type analysisDone struct {
	AnalysisID string `json:"analysisId"`
	assistant.Analysis
	Degraded []string              `json:"degraded,omitempty"`
	Sources  []assistant.WebSource `json:"sources"`
}

// runMessages say what ended a run, in the reader's words.
var runMessages = map[string]string{
	assistant.CodeProviderError:     "模型服务暂时无法连接，请稍后再试。",
	assistant.CodeRateLimited:       "模型服务正繁忙，请稍后再试。",
	assistant.CodeTimeout:           "模型太久没有回应，请稍后再试。",
	assistant.CodeMalformedOutput:   "助手的回答格式不对，请重试。",
	assistant.CodeOutputTruncated:   "回答太长被截断了，请重试。",
	assistant.CodeThinkingExhausted: "模型在思考阶段耗尽了输出额度，未能生成正文。请重试或简化问题。",
	assistant.CodeOwnModelError:     "你的自带模型出错了，没有改用站点的模型。请检查自带模型的设置，或稍后再试。",
	"stopped":                       "已停止生成，已经生成的部分保留在这里。",
}

// runError is the error event of a run: its code, what it means, and
// whether what streamed before it stays.
func runError(code string, kept bool) map[string]any {
	return map[string]any{"code": code, "message": runMessages[code], "kept": kept}
}

// failedRunEvent is the error event of a run on turn that failed with
// err: runError, with the kind of failure when it was the reader's own
// model's.
func failedRunEvent(ctx context.Context, turn assistant.Turn, what string, err error) map[string]any {
	code, kept := runFailure(ctx, what, err)
	ev := runError(ownFailure(turn, code), kept)
	ownDetail(ev, turn, err)
	return ev
}

const defaultSSEHeartbeat = 15 * time.Second

// eventStream writes Server-Sent Events, each flushed as it is sent, and
// emits periodic keep-alive comments during silence (#294).
type eventStream struct {
	mu   sync.Mutex
	w    http.ResponseWriter
	f    http.Flusher
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

func startEvents(w http.ResponseWriter, heartbeat time.Duration) (*eventStream, bool) {
	f, ok := w.(http.Flusher)
	if !ok {
		return nil, false
	}
	if heartbeat <= 0 {
		heartbeat = defaultSSEHeartbeat
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	f.Flush()
	e := &eventStream{w: w, f: f, stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(e.done)
		t := time.NewTicker(heartbeat)
		defer t.Stop()
		for {
			select {
			case <-e.stop:
				return
			case <-t.C:
				e.mu.Lock()
				_, err := e.w.Write([]byte(": keep-alive\n\n"))
				if err == nil {
					e.f.Flush()
				}
				e.mu.Unlock()
				if err != nil {
					return
				}
			}
		}
	}()
	return e, true
}

func (e *eventStream) close() {
	e.once.Do(func() {
		close(e.stop)
		<-e.done
	})
}

func (e *eventStream) send(name string, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return e.sendRaw(name, b)
}

func (e *eventStream) sendRaw(name string, b []byte) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, err := e.w.Write([]byte("event: " + name + "\ndata: " + string(b) + "\n\n")); err != nil {
		return err
	}
	e.f.Flush()
	return nil
}

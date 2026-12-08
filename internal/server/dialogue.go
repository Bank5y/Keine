package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/auth"
	"github.com/Bank5y/keine/internal/course"
	"github.com/Bank5y/keine/internal/credits"
	"github.com/Bank5y/keine/internal/lessonctx"
	"github.com/Bank5y/keine/internal/paper"
)

// errCreditsOut cancels a run that spent what its reader had left today.
var errCreditsOut = errors.New("credits exhausted")

// turnRequest is a question of the dialogue: its text, attachments, and
// per-turn web search / thinking toggles (#308).
type turnRequest struct {
	Question  course.Question `json:"question"`
	WebSearch *bool           `json:"webSearch,omitempty"`
	Thinking  *bool           `json:"thinking,omitempty"`
}

func runTogglesFrom(web, thinking *bool) assistant.AnalysisSettings {
	out := assistant.DefaultAnalysisSettings()
	if web != nil {
		out.WebSearch = *web
	}
	if thinking != nil {
		out.Thinking = *thinking
	}
	return out
}

func writeDialogueError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case errors.Is(err, course.ErrNodeNotFound):
		writeError(w, http.StatusNotFound, "node_not_found", "节点不存在。")
	case errors.Is(err, course.ErrTurnNotFound):
		writeError(w, http.StatusNotFound, "turn_not_found", "这一轮不存在。")
	case errors.Is(err, course.ErrNotLastTurn):
		writeError(w, http.StatusConflict, "not_last_turn", "节点里只能接着最后一轮往下问；要从这一轮问别的，请开一个节点。")
	case errors.Is(err, course.ErrMainNode):
		writeError(w, http.StatusConflict, "main_node", "主节点不能删除。")
	case errors.Is(err, course.ErrNodeLimit):
		writeError(w, http.StatusConflict, "node_limit", "这份探索已有 50 个节点，删除一些后才能再开。")
	case errors.Is(err, course.ErrNotRetriable):
		writeError(w, http.StatusConflict, "not_retriable", "只有最后一轮没有完成时才能重试。")
	case errors.Is(err, course.ErrFileNotFound):
		writeError(w, http.StatusNotFound, "file_not_found", "文件不存在。")
	default:
		return writeExplorationError(w, r, err)
	}
	return false
}

// askTurn asks a question after the last turn of a node (#136): the reply
// streams and is kept, whole or as far as it got.
func (s *Server) askTurn(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	var in struct {
		turnRequest
		After int64 `json:"after"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !course.ValidQuestion(in.Question) {
		writeError(w, http.StatusBadRequest, "bad_request", "请写下要问的问题。")
		return
	}
	user := currentUser(r)
	d, err := s.courses.ExplorationDetail(r.Context(), user, id)
	if !writeDialogueError(w, r, err) {
		return
	}
	toggles := runTogglesFrom(in.WebSearch, in.Thinking)
	if !s.converse(w, r, d, in.After, asked(in.Question), nil, toggles, runDescriptor{
		Kind:     runKindTurn,
		NodeID:   nodeIDOfTurn(d, in.After),
		Question: in.Question,
	}, func(ctx context.Context, reply string, meta turnMeta, files []course.NewTurnFile) (any, error) {
		return s.courses.AddTurn(ctx, user, id, in.After, course.NewTurn{Question: in.Question, Reply: reply, Meta: meta, Files: files})
	}, func() error {
		// checked before the run too, so a question after a turn that is not
		// the last is turned away rather than answered and dropped
		return d.AfterLast(in.After)
	}) {
		return
	}
}

// openNode opens a node on a turn and asks its first question (#137).
func (s *Server) openNode(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	var in struct {
		turnRequest
		Kind course.NodeKind `json:"kind"`
		Fork int64           `json:"fork"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !course.ValidQuestion(in.Question) || !in.Kind.Openable() {
		writeError(w, http.StatusBadRequest, "bad_request", "请选择节点类型并写下第一个问题。")
		return
	}
	user := currentUser(r)
	d, err := s.courses.ExplorationDetail(r.Context(), user, id)
	if !writeDialogueError(w, r, err) {
		return
	}
	toggles := runTogglesFrom(in.WebSearch, in.Thinking)
	s.converse(w, r, d, in.Fork, forked(in.Kind, in.Question), s.linksFor(user, d), toggles, runDescriptor{
		Kind:       runKindNode,
		ForkTurnID: in.Fork,
		NodeKind:   in.Kind,
		Question:   in.Question,
	}, func(ctx context.Context, reply string, meta turnMeta, files []course.NewTurnFile) (any, error) {
		return s.courses.OpenNode(ctx, user, id, in.Fork, in.Kind, course.NewTurn{Question: in.Question, Reply: reply, Meta: meta, Files: files})
	}, func() error {
		if _, ok := d.Chain(in.Fork); !ok {
			return course.ErrTurnNotFound
		}
		if len(d.Nodes) >= course.MaxNodes {
			return course.ErrNodeLimit
		}
		return nil
	})
}

// retryTurn asks a turn that failed or stopped short again and writes the
// new reply over it, in place (#136).
func (s *Server) retryTurn(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	turnID, err := strconv.ParseInt(r.PathValue("turn"), 10, 64)
	if err != nil {
		writeDialogueError(w, r, course.ErrTurnNotFound)
		return
	}
	var in struct {
		WebSearch *bool `json:"webSearch,omitempty"`
		Thinking  *bool `json:"thinking,omitempty"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	user := currentUser(r)
	d, err := s.courses.ExplorationDetail(r.Context(), user, id)
	if !writeDialogueError(w, r, err) {
		return
	}
	target, err := d.Retriable(turnID)
	if !writeDialogueError(w, r, err) {
		return
	}
	// it reads what it read the first time: up to the turn before it, or
	// to the turn its node forked from
	var before int64
	switch {
	case target.Turn.ParentID != nil:
		before = *target.Turn.ParentID
	case target.Node.ForkTurnID != nil:
		before = *target.Node.ForkTurnID
	case d.IsFree():
		before = 0
	default:
		writeDialogueError(w, r, course.ErrNotRetriable) // the analysis is never asked again
		return
	}
	// a node's first turn tried again is the turn it forks with still
	var links *answerLinks
	if target.Turn.ParentID == nil && !d.IsFree() {
		links = s.linksFor(user, d)
	}
	toggles := runTogglesFrom(in.WebSearch, in.Thinking)
	s.converse(w, r, d, before, askedIn(target.Turn), links, toggles, runDescriptor{
		Kind:        runKindRetry,
		NodeID:      target.Node.ID,
		RetryTurnID: turnID,
		Question:    target.Turn.Question,
	}, func(ctx context.Context, reply string, meta turnMeta, files []course.NewTurnFile) (any, error) {
		return s.courses.ReplaceTurn(ctx, user, id, turnID, reply, meta, files)
	}, nil)
}

func (s *Server) deleteNode(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	node, err := strconv.ParseInt(r.PathValue("node"), 10, 64)
	if err != nil {
		writeDialogueError(w, r, course.ErrNodeNotFound)
		return
	}
	if !writeDialogueError(w, r, s.courses.DeleteNode(r.Context(), currentUser(r), id, node)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// getExplorationFile returns one persisted workspace file snapshot (#295).
func (s *Server) getExplorationFile(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	fileID, err := strconv.ParseInt(r.PathValue("file"), 10, 64)
	if err != nil {
		writeDialogueError(w, r, course.ErrFileNotFound)
		return
	}
	f, err := s.courses.ExplorationFile(r.Context(), currentUser(r), id, fileID)
	if !writeDialogueError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, f)
}

// keep saves a turn's reply as far as it got with its metadata and workspace
// file snapshots, and returns what the done or error event carries (the turn,
// or the new node).
type keep func(ctx context.Context, reply string, meta turnMeta, files []course.NewTurnFile) (any, error)

func nodeIDOfTurn(d course.ExplorationDetail, turnID int64) int64 {
	for _, n := range d.Nodes {
		for _, t := range n.Turns {
			if t.ID == turnID {
				return n.ID
			}
		}
	}
	return 0
}

func lessonIDOfKey(c course.Detail, key string) int64 {
	if key == "" {
		return 0
	}
	for _, ch := range c.Chapters {
		for _, l := range ch.Lessons {
			if l.Key == key {
				return l.ID
			}
		}
	}
	return 0
}

// preparedDialogue holds the validated model turn, credits account, workspace,
// and assembled prompt messages shared by createFreeExploration and converse.
type preparedDialogue struct {
	turn    assistant.Turn
	account credits.Account
	ws      *assistant.Workspace
	msgs    []assistant.Message
}

func (s *Server) prepareDialogueRun(
	w http.ResponseWriter, r *http.Request, user auth.User,
	toggles assistant.AnalysisSettings, tooLongMsg string,
	build func(turn assistant.Turn) (*assistant.Workspace, []assistant.Message, error),
) (preparedDialogue, bool) {
	ctx := r.Context()
	turn, err := s.readerTurn(ctx, user.ID, assistant.TurnFollowup)
	if !writeOwnModelError(w, r, err) {
		return preparedDialogue{}, false
	}
	turn = assistant.ApplyRunToggles(turn, toggles)
	ws, msgs, err := build(turn)
	if !writeDialogueError(w, r, err) {
		return preparedDialogue{}, false
	}
	if assistant.EstimateMessages(msgs) > assistant.LimitsOf(turn).Input {
		writeError(w, http.StatusUnprocessableEntity, "context_too_long", tooLongMsg)
		return preparedDialogue{}, false
	}
	// a turn of the dialogue is not estimated: some credits left is enough (#123)
	account, err := s.credits.Account(ctx, user.ID)
	if err != nil {
		writeInternal(w, r, err)
		return preparedDialogue{}, false
	}
	if turn.Own {
		// the reader's own model is not charged (ADR 0010)
		account.Remaining = nil
	}
	if account.Remaining != nil && *account.Remaining <= 0 {
		writeCreditsError(w, r, &credits.InsufficientError{Remaining: *account.Remaining})
		return preparedDialogue{}, false
	}
	return preparedDialogue{turn: turn, account: account, ws: ws, msgs: msgs}, true
}

// dialogueLaunch bundles everything launchDialogueRun needs to start and stream
// a background exploration dialogue execution.
type dialogueLaunch struct {
	user        auth.User
	detail      course.ExplorationDetail
	lessonID    int64
	prep        preparedDialogue
	tools       []assistant.Tool
	linker      assistant.Linker
	asked       assistant.Asked
	links       *answerLinks
	desc        runDescriptor
	gateLeave   func()
	beforeStart func(*dialogueRun)
	save        keep
}

// createFreeExploration creates a new free exploration immediately upon the
// reader's first question (in the specified project or the user's built-in
// 「默认」 project) and streams its first answer as a background dialogue run
// (#309, ADR 0019).
func (s *Server) createFreeExploration(w http.ResponseWriter, r *http.Request) {
	var in struct {
		turnRequest
		ProjectID int64 `json:"projectId,omitempty"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if utf8.RuneCountInString(in.Question.Text) > course.MaxQuestion {
		writeDialogueError(w, r, course.ErrQuestionTooLong)
		return
	}
	if !course.ValidQuestion(in.Question) {
		writeDialogueError(w, r, course.ErrBadInput)
		return
	}
	ctx := r.Context()
	user := currentUser(r)
	if err := s.courses.CheckExplorationProject(ctx, user, in.ProjectID); !writeExplorationError(w, r, err) {
		return
	}
	q := asked(in.Question)
	prep, ok := s.prepareDialogueRun(w, r, user, runTogglesFrom(in.WebSearch, in.Thinking),
		"这个问题太长，模型容纳不下，请精简后再试。",
		func(_ assistant.Turn) (*assistant.Workspace, []assistant.Message, error) {
			ws, err := s.workspaceAt(ctx, user, 0, nil)
			if err != nil {
				return nil, nil, err
			}
			return ws, assistant.FollowupContext{Free: true, Files: ws.Manifest()}.Messages(q), nil
		},
	)
	if !ok {
		return
	}
	gateLeave, err := s.runs.EnterDialogue(user.ID, 0)
	if !writeRunError(w, r, err) {
		return
	}
	d, mainNodeID, err := s.courses.CreateFreeExploration(ctx, user, in.ProjectID, in.Question)
	if err != nil {
		gateLeave()
		writeExplorationError(w, r, err)
		return
	}
	w.Header().Set("X-Exploration-Id", strconv.FormatInt(d.ID, 10))
	s.launchDialogueRun(w, r, dialogueLaunch{
		user:      user,
		detail:    d,
		prep:      prep,
		asked:     q,
		desc:      runDescriptor{Kind: runKindTurn, NodeID: mainNodeID, Question: in.Question},
		gateLeave: gateLeave,
		beforeStart: func(bgRun *dialogueRun) {
			_ = bgRun.publish("exploration", map[string]any{
				"exploration": explorationView{d, in.Question.Text},
				"run":         bgRun.summary(),
			})
		},
		save: func(ctx context.Context, reply string, meta turnMeta, files []course.NewTurnFile) (any, error) {
			return s.courses.AddFirstTurn(ctx, user, d.ID, mainNodeID, course.NewTurn{Question: in.Question, Reply: reply, Meta: meta, Files: files})
		},
	})
}

// converse runs a turn of the dialogue after turn `after` (ADR 0008,
// #136, #297): the follow-up skill on the follow-up turn's model, with the
// analysis's tools and limits, its context assembled from the
// exploration (FollowupContext). It is checked before it starts (check,
// then the context's size and the reader's credits); once it starts, it
// executes in a background goroutine decoupled from the HTTP connection,
// buffering SSE events for replay/reconnect, and streams to w until done
// or the client disconnects.
func (s *Server) converse(w http.ResponseWriter, r *http.Request, d course.ExplorationDetail, after int64, q assistant.Asked, links *answerLinks, toggles assistant.AnalysisSettings, desc runDescriptor, save keep, check func() error) bool {
	ctx := r.Context()
	user := currentUser(r)
	if check != nil && !writeDialogueError(w, r, check()) {
		return false
	}
	var chain []course.Turn
	if after == 0 && d.IsFree() {
		chain = nil
	} else {
		var ok bool
		chain, ok = d.Chain(after)
		if !ok || len(chain) == 0 {
			writeDialogueError(w, r, course.ErrTurnNotFound)
			return false
		}
	}
	prep, ok := s.prepareDialogueRun(w, r, user, toggles,
		"这个节点的对话太长，模型容纳不下。可以在更早的一轮上开一个节点，从那里接着问。",
		func(_ assistant.Turn) (*assistant.Workspace, []assistant.Message, error) {
			ws, err := s.workspaceAt(ctx, user, d.ID, chain)
			if err != nil {
				return nil, nil, err
			}
			msgs, err := s.followupMessages(ctx, user, d, chain, q, ws.Manifest())
			return ws, msgs, err
		},
	)
	if !ok {
		return false
	}
	// the run reads the course, or the paper, it is on, and links its
	// answer there; a free exploration mounts neither course nor paper tools.
	var tools []assistant.Tool
	var linker assistant.Linker
	var lessonID int64
	switch {
	case d.IsFree():
		links = nil
	case d.PaperID != 0:
		_, _, reading, err := s.paperReading(ctx, user, d.PaperID)
		if !writePaperError(w, r, err) {
			return false
		}
		tools = assistant.PaperTools(reading.Shelf(s.citedAbstract))
		if links != nil {
			linker = links.onPaper(reading)
		}
	default:
		c, err := s.courses.Get(ctx, user, d.CourseID)
		if !writeAnnotationError(w, r, err) {
			return false
		}
		lessonID = lessonIDOfKey(c, d.LessonKey)
		tools = assistant.CourseTools(lessonctx.NewLibrary(s.courses, user, c))
		if links != nil {
			linker = links.onCourse(ctx, c)
		}
	}
	gateLeave, err := s.runs.EnterDialogue(user.ID, desc.NodeID)
	if !writeRunError(w, r, err) {
		return false
	}
	return s.launchDialogueRun(w, r, dialogueLaunch{
		user:      user,
		detail:    d,
		lessonID:  lessonID,
		prep:      prep,
		tools:     tools,
		linker:    linker,
		asked:     q,
		links:     links,
		desc:      desc,
		gateLeave: gateLeave,
		save:      save,
	})
}

func (s *Server) launchDialogueRun(w http.ResponseWriter, r *http.Request, in dialogueLaunch) bool {
	d := in.detail
	turn := in.prep.turn
	account := in.prep.account
	ws := in.prep.ws

	runCtx, cancel := context.WithCancelCause(s.runCtx)
	bgRun := &dialogueRun{
		id:               newRunID(),
		userID:           in.user.ID,
		explorationID:    d.ID,
		explorationTitle: d.Title,
		source:           d.Source,
		courseID:         d.CourseID,
		lessonID:         in.lessonID,
		paperID:          d.PaperID,
		desc:             in.desc,
		startedAt:        s.opts.Now(),
		cancel:           cancel,
		status:           runStatusRunning,
		subs:             map[chan struct{}]struct{}{},
	}
	if in.beforeStart != nil {
		in.beforeStart(bgRun)
	}
	s.dialogueRuns.start(bgRun)

	deadline := assistant.FollowupDeadline
	if s.opts.RunDeadline > 0 && s.opts.RunDeadline != assistant.DefaultDeadline {
		deadline = s.opts.RunDeadline
	}
	run := assistant.Run{
		Turn:        turn,
		Tools:       append(append(in.tools, ws.Tools()...), s.opts.ExtraTools...),
		Web:         turn.Web,
		Now:         s.opts.Now,
		Deadline:    deadline,
		IdleTimeout: s.opts.IdleTimeout,
		// the whole exploration shares its citation numbers (ADR 0013)
		Cite: assistant.NewCitations(treeSources(d)),
		Spent: func(u assistant.Usage) {
			if account.Remaining != nil && credits.Cost(u, 0, turn.Rates) >= *account.Remaining {
				cancel(errCreditsOut)
			}
		},
	}

	s.runningBG.Add(1)
	go func() {
		defer s.runningBG.Done()
		defer in.gateLeave()
		defer cancel(nil)

		out, meta, err := assistant.Followup(runCtx, run, in.prep.msgs, assistant.Sink{
			Delta:    func(d assistant.Delta) error { return bgRun.publish("delta", d) },
			Activity: func(a assistant.Activity) error { return bgRun.publish("activity", a) },
			File:     func(f assistant.FileProgress) error { return bgRun.publish("file", f) },
		}, in.linker)
		reply := out.Text
		keepCtx := context.WithoutCancel(s.runCtx)
		s.recordRun(keepCtx, in.user.ID, assistant.TurnFollowup, turn, meta)
		tm := newTurnMeta(turn, assistant.FollowupPromptFor(d.PaperID != 0, d.IsFree()), meta)
		tm.NodeNote = in.asked.Note
		if in.links != nil {
			tm.CourseLinks, tm.PaperLinks = in.links.chosen(out.Links)
		}
		code := ""
		status := runStatusDone
		switch {
		case err == nil:
			// a reply that finished as the credits ran out is whole
		case errors.Is(context.Cause(runCtx), errCreditsOut):
			tm.Interrupted, code, status = course.InterruptedCredits, string(course.InterruptedCredits), runStatusError
		case errors.Is(context.Cause(runCtx), errStoppedByUser):
			tm.Interrupted, code, status = course.InterruptedStopped, string(course.InterruptedStopped), runStatusStopped
		default:
			code, _ = runFailure(runCtx, "follow-up turn", err)
			code = ownFailure(turn, code)
			status = runStatusError
			switch code {
			case assistant.CodeTimeout:
				tm.Interrupted = course.InterruptedTimeout
			case assistant.CodeOutputTruncated:
				tm.Interrupted = course.InterruptedTruncated
			default:
				tm.Interrupted = course.InterruptedFailed
			}
		}
		kept, kerr := in.save(keepCtx, reply, tm, toNewTurnFiles(ws.Changes()))
		if kerr != nil {
			slog.Error("turn not kept", "user", in.user.ID, "err", kerr)
			ev := runError(assistant.CodeProviderError, false)
			_ = bgRun.publish("error", ev)
			msg, _ := ev["message"].(string)
			bgRun.finish(runStatusError, assistant.CodeProviderError, msg, 0, s.opts.Now())
			s.dialogueRuns.complete(bgRun)
			return
		}
		var savedNodeID int64
		if n, ok := kept.(course.Node); ok {
			savedNodeID = n.ID
		}
		if code == "" {
			_ = bgRun.publish("done", map[string]any{"result": kept})
			bgRun.finish(runStatusDone, "", "", savedNodeID, s.opts.Now())
			s.dialogueRuns.complete(bgRun)
			return
		}
		ev := runError(code, reply != "")
		ownDetail(ev, turn, err)
		if code == string(course.InterruptedCredits) {
			ev["message"] = "今天的积分已经用完，回复在这里中断了。积分在每天 0 点重置。"
		}
		ev["result"] = kept
		_ = bgRun.publish("error", ev)
		msg, _ := ev["message"].(string)
		bgRun.finish(status, code, msg, savedNodeID, s.opts.Now())
		s.dialogueRuns.complete(bgRun)
	}()

	return bgRun.streamTo(w, r, s.opts.SSEHeartbeat)
}

// answerLinks links the answer of the turn a node forks with (ADR 0011):
// on a lesson to the course's other lessons, by the index of the version
// the reader reads; on a paper to its other sections (#253).
type answerLinks struct {
	s      *Server
	viewer auth.User
	d      course.ExplorationDetail
	found  *lessonctx.Links
	paper  *paper.SectionLinks
}

func (s *Server) linksFor(viewer auth.User, d course.ExplorationDetail) *answerLinks {
	if d.IsFree() {
		return nil
	}
	return &answerLinks{s: s, viewer: viewer, d: d}
}

// onCourse recalls, for an answer, sections of the course's other lessons,
// by the concept index of the version the reader reads and its passages
// (ADR 0015).
func (l *answerLinks) onCourse(ctx context.Context, c course.Detail) assistant.Linker {
	rc, err := l.s.recallOf(ctx, l.d.CourseID, c.FilesDir)
	if err != nil {
		slog.Error("course recall not read", "course", l.d.CourseID, "err", err)
		return nil
	}
	l.found = lessonctx.NewLinks(lessonctx.NewLibrary(l.s.courses, l.viewer, c), rc, l.d.LessonKey)
	return l.found.Find
}

// onPaper recalls, for an answer, the paper's sections outside the
// selection's, by their passages.
func (l *answerLinks) onPaper(reading paper.TextReading) assistant.Linker {
	l.paper = reading.Links(reading.SectionOf(anchor.Quote{Exact: l.d.Quote, Prefix: l.d.Prefix, Suffix: l.d.Suffix}))
	return l.paper.Find
}

// chosen is the links the model picked of the sections offered: of the
// course, or of the paper.
func (l *answerLinks) chosen(picked []assistant.CourseLink) ([]course.CourseLink, []course.PaperLink) {
	switch {
	case l.found != nil:
		return l.found.Chosen(picked), nil
	case l.paper != nil:
		var out []course.PaperLink
		for _, p := range picked {
			s := l.paper.Offered[p.Candidate]
			out = append(out, course.PaperLink{Label: s.Title, Note: p.Note, Section: course.EntrySection{ID: s.ID, Title: s.Title}})
		}
		return nil, out
	}
	return nil, nil
}

// workspaceAt loads the virtual workspace files visible along chain (#295)
// and binds the user's exploration file storage quota (#299).
func (s *Server) workspaceAt(ctx context.Context, viewer auth.User, explorationID int64, chain []course.Turn) (*assistant.Workspace, error) {
	ids := make([]int64, len(chain))
	for i, t := range chain {
		ids[i] = t.ID
	}
	snaps, allPaths, err := s.courses.WorkspaceAt(ctx, viewer, explorationID, ids)
	if err != nil {
		return nil, err
	}
	initial := make([]assistant.WorkspaceFile, len(snaps))
	for i, sn := range snaps {
		initial[i] = assistant.WorkspaceFile{Path: sn.Path, Content: sn.Content}
	}
	return assistant.NewWorkspace(initial, allPaths...).WithQuotaProvider(func(qctx context.Context) (int64, int64, error) {
		st, err := s.courses.UserExplorationStorage(qctx, viewer.ID)
		if err != nil {
			return 0, 0, err
		}
		return st.UsedBytes, st.QuotaBytes, nil
	}), nil
}

func toNewTurnFiles(changes []assistant.WorkspaceChange) []course.NewTurnFile {
	if len(changes) == 0 {
		return nil
	}
	out := make([]course.NewTurnFile, len(changes))
	for i, c := range changes {
		out[i] = course.NewTurnFile{Path: c.Path, Content: c.Content, ByteSize: c.ByteSize, Op: c.Op}
	}
	return out
}

// followupMessages assembles a question's context (ADR 0011): the
// background from the analysis's snapshot, the first exchange, and the
// dialogue along the question's chain after the analysis. Free explorations
// have no analysis snapshot and include every turn in chain as history (#309).
func (s *Server) followupMessages(ctx context.Context, viewer auth.User, d course.ExplorationDetail, chain []course.Turn, q assistant.Asked, files []assistant.WorkspaceFileSummary) ([]assistant.Message, error) {
	if d.IsFree() {
		fc := assistant.FollowupContext{Free: true, Files: files}
		for _, t := range chain {
			fc.History = append(fc.History, assistant.Exchange{Asked: askedIn(t), Reply: t.Reply})
			fc.Citable = append(fc.Citable, turnSources(t)...)
		}
		return fc.Messages(q), nil
	}
	raw, err := s.courses.Snapshot(ctx, viewer, d.ID)
	if err != nil {
		return nil, err
	}
	var snap analysisSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, err
	}
	fc := assistant.FollowupContext{FirstQuestion: firstQuestion(d), FirstReply: chain[0].Reply, Files: files, Paper: d.PaperID != 0}
	for _, m := range snap.Messages {
		fc.Snapshot = append(fc.Snapshot, assistant.Message{Role: m.Role, Content: m.Content})
	}
	for _, t := range chain[1:] {
		fc.History = append(fc.History, assistant.Exchange{Asked: askedIn(t), Reply: withLinks(t)})
	}
	// what the chain found may be cited; a sibling's sources may not (ADR 0013)
	for _, t := range chain {
		fc.Citable = append(fc.Citable, turnSources(t)...)
	}
	return fc.Messages(q), nil
}

// turnSources are the web sources a kept turn recorded; one that cannot
// be read is left out.
func turnSources(t course.Turn) []assistant.WebSource {
	var out []assistant.WebSource
	for _, raw := range t.Meta.Sources {
		var src assistant.WebSource
		if json.Unmarshal(raw, &src) == nil && src.URL != "" {
			out = append(out, src)
		}
	}
	return out
}

// treeSources are the web sources of every turn of the exploration.
func treeSources(d course.ExplorationDetail) []assistant.WebSource {
	var out []assistant.WebSource
	for _, n := range d.Nodes {
		for _, t := range n.Turns {
			out = append(out, turnSources(t)...)
		}
	}
	return out
}

// withLinks is a kept turn's reply as the reader saw it (ADR 0011): the
// answer, then the sections of the course, or of the paper, it linked.
func withLinks(t course.Turn) string {
	if len(t.PaperLinks) == 0 {
		return lessonctx.WithLinks(t.Reply, t.CourseLinks)
	}
	var b strings.Builder
	b.WriteString(t.Reply + "\n\n本文里的相关内容：")
	for _, l := range t.PaperLinks {
		b.WriteString("\n- 节「" + l.Section.Title + "」：" + l.Note)
	}
	return b.String()
}

// firstQuestion is the question an exploration's analysis or inquiry stands for.
func firstQuestion(d course.ExplorationDetail) string {
	if len(d.Nodes) > 0 && len(d.Nodes[0].Turns) > 0 {
		if q := strings.TrimSpace(d.Nodes[0].Turns[0].Question.Text); q != "" {
			return q
		}
	}
	if d.IsFree() {
		return ""
	}
	return assistant.FirstQuestion(d.Quote, d.Title)
}

func asked(q course.Question) assistant.Asked {
	return assistant.Asked{Text: q.Text, Fragments: q.Selections()}
}

// forked is the question a node of kind forks with: headed by the kind's
// note (ADR 0011).
func forked(kind course.NodeKind, q course.Question) assistant.Asked {
	a := asked(q)
	a.Note = assistant.NodeNote(string(kind))
	return a
}

// askedIn is what a kept turn asked, as it was asked: the turn a node
// forked with (its node's first) headed by the note kept with it, or its
// kind's note when it was kept before notes were.
func askedIn(t course.Turn) assistant.Asked {
	if t.ParentID == nil {
		a := forked(t.NodeKind, t.Question)
		if t.NodeNote != "" {
			a.Note = t.NodeNote
		}
		return a
	}
	return asked(t.Question)
}

package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/course"
)

// analysisTTL is how long an analysis can be pinned after it is done (#118).
const analysisTTL = 30 * time.Minute

// stagedAnalysis is a finished analysis not yet pinned: what pinning
// keeps, and where and until when it can be pinned. It lives in memory
// only; an analysis not pinned leaves no record (#123).
type stagedAnalysis struct {
	id                 string
	courseID, lessonID int64
	// paperID is the paper it was made on, when it was (courseID and
	// lessonID are then 0)
	paperID int64
	quote   anchor.Quote
	// translated: the paper's translated words it was asked on
	translated string
	// question and reply are set when the staged run was a free-form inquiry.
	question string
	reply    string
	analysis assistant.Analysis
	snapshot analysisSnapshot
	meta     turnMeta
	until    time.Time
}

func (a stagedAnalysis) turnReply() string {
	if a.question != "" {
		return a.reply
	}
	return a.analysis.Reply()
}

// analysisSnapshot is the request an analysis ran on, as an exploration
// keeps it for the turns after it (versioned JSON).
type analysisSnapshot struct {
	Version int    `json:"version"`
	Prompt  string `json:"prompt"`
	// LessonText is how much of the lesson went in: "full" or "related".
	LessonText string            `json:"lessonText"`
	Messages   []snapshotMessage `json:"messages"`
}

type snapshotMessage struct {
	Role    assistant.Role `json:"role"`
	Content string         `json:"content"`
}

// turnMeta is what a turn records besides its reply (ADR 0008).
type turnMeta struct {
	Source string `json:"source"`
	Model  string `json:"model"`
	Prompt string `json:"prompt"`
	// Style and StyleVersion are the answer style the turn ran with (ADR 0011)
	Style        string                `json:"style"`
	StyleVersion int                   `json:"styleVersion"`
	Usage        assistant.Usage       `json:"usage"`
	Estimated    bool                  `json:"estimated,omitempty"`
	Searches     int                   `json:"searches"`
	Sources      []assistant.WebSource `json:"sources"`
	Degraded     []string              `json:"degraded,omitempty"`
	// Interrupted is why the reply stops short, "" when it is whole (#136)
	Interrupted course.Interruption `json:"interrupted,omitempty"`
	// CourseLinks are what the turn a node forks with linked of the course
	// (ADR 0011)
	CourseLinks []course.CourseLink `json:"courseLinks,omitempty"`
	// PaperLinks are what it linked of the paper's other sections, on a
	// paper (#253)
	PaperLinks []course.PaperLink `json:"paperLinks,omitempty"`
	// NodeNote is the note the turn a node forks with was asked with, kept
	// as it was so its history does not change with the wording (#164)
	NodeNote string `json:"nodeNote,omitempty"`
	// Kind is the selection kind the analysis named (#233); none on the
	// turns after it
	Kind assistant.SelectionKind `json:"kind,omitempty"`
}

// newTurnMeta is the metadata of a turn run with p on t, the site's model
// or the reader's own.
func newTurnMeta(t assistant.Turn, p assistant.Prompt, m assistant.Meta) turnMeta {
	source := "site"
	if t.Own {
		source = "own"
	}
	return turnMeta{Source: source, Model: t.Model, Prompt: p.Version, Style: p.Style.ID, StyleVersion: p.Style.Version,
		Usage: m.Usage, Estimated: m.Estimated, Searches: m.Searches, Sources: m.Sources, Degraded: m.Degraded, Kind: m.Kind}
}

// stagedAnalyses keeps each reader's latest finished analysis, one each: a
// new analysis replaces the one before as soon as it starts.
type stagedAnalyses struct {
	mu     sync.Mutex
	byUser map[int64]stagedAnalysis
}

func newStagedAnalyses() *stagedAnalyses {
	return &stagedAnalyses{byUser: map[int64]stagedAnalysis{}}
}

// drop throws away a reader's analysis, as a new one starts.
func (s *stagedAnalyses) drop(user int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.byUser, user)
}

// keep stages a finished analysis under a new ID, which it returns.
func (s *stagedAnalyses) keep(user int64, a stagedAnalysis) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	a.id = hex.EncodeToString(b)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.byUser[user] = a
	return a.id
}

// find is the reader's analysis by its ID, on the given lesson, while it
// can still be pinned.
func (s *stagedAnalyses) find(user int64, id string, courseID, lessonID int64, now time.Time) (stagedAnalysis, bool) {
	return s.findAt(user, id, stagedAnalysis{courseID: courseID, lessonID: lessonID}, now)
}

// findAt is find on where at was made: a lesson or a paper.
func (s *stagedAnalyses) findAt(user int64, id string, at stagedAnalysis, now time.Time) (stagedAnalysis, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.byUser[user]
	if !ok || id == "" || a.id != id || a.courseID != at.courseID || a.lessonID != at.lessonID || a.paperID != at.paperID {
		return stagedAnalysis{}, false
	}
	if !now.Before(a.until) {
		delete(s.byUser, user)
		return stagedAnalysis{}, false
	}
	return a, true
}

// forget forgets an analysis once it is an exploration.
func (s *stagedAnalyses) forget(user int64, id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byUser[user].id == id {
		delete(s.byUser, user)
	}
}

// writeExplorationError answers the exploration errors and reports whether
// err was nil.
func writeExplorationError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case errors.Is(err, course.ErrOverlap):
		writeError(w, http.StatusConflict, "overlap", "这段文字已有探索。")
	case errors.Is(err, course.ErrExplorationNotFound):
		writeError(w, http.StatusNotFound, "exploration_not_found", "探索不存在。")
	case errors.Is(err, assistant.ErrAnalysisExpired):
		writeError(w, http.StatusGone, "analysis_expired", "分析结束已超过 30 分钟，或者你又开始了新的分析。重新分析后再固定。")
	case errors.Is(err, course.ErrQuestionTooLong):
		writeError(w, http.StatusBadRequest, "question_too_long", "问题太长，请精简后再试。")
	case errors.Is(err, course.ErrProjectNotFound):
		writeError(w, http.StatusNotFound, "project_not_found", "探索项目不存在。")
	case errors.Is(err, course.ErrInvalidProjectName):
		writeError(w, http.StatusBadRequest, "invalid_project_name", "项目名称不能为空，且不超过 40 个字符。")
	case errors.Is(err, course.ErrProjectNameTaken):
		writeError(w, http.StatusConflict, "project_name_taken", "已存在同名探索项目。")
	case errors.Is(err, course.ErrDefaultProjectProtected):
		writeError(w, http.StatusBadRequest, "default_project_protected", "默认项目不可重命名或删除。")
	case errors.Is(err, course.ErrInvalidTitle):
		writeError(w, http.StatusBadRequest, "invalid_title", "标题不能为空，且不超过 80 个字符。")
	case errors.Is(err, course.ErrCannotRenameExploration):
		writeError(w, http.StatusBadRequest, "cannot_rename_exploration", "只有自由探索支持手动重命名。")
	case errors.Is(err, course.ErrCannotMoveExploration):
		writeError(w, http.StatusBadRequest, "cannot_move_exploration", "课程与论文探索不可移入自由项目。")
	case errors.Is(err, course.ErrEmptyExploration):
		writeError(w, http.StatusBadRequest, "exploration_empty", "探索还没有已完成的对话轮次，暂时无法生成报告。")
	default:
		return writeAnnotationError(w, r, err)
	}
	return false
}

func (s *Server) listExplorations(w http.ResponseWriter, r *http.Request) {
	id, lessonID, ok := lessonParams(w, r)
	if !ok {
		return
	}
	list, err := s.courses.Explorations(r.Context(), currentUser(r), id, lessonID)
	if !writeExplorationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"explorations": list})
}

// pinExploration keeps the reader's finished analysis as an exploration
// (#123): the request names the analysis by its ID and nothing else.
func (s *Server) pinExploration(w http.ResponseWriter, r *http.Request) {
	id, lessonID, ok := lessonParams(w, r)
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
	a, ok := s.staged.find(user.ID, in.AnalysisID, id, lessonID, s.opts.Now())
	if !ok {
		writeExplorationError(w, r, assistant.ErrAnalysisExpired)
		return
	}
	e, err := s.courses.Pin(r.Context(), user, id, lessonID, course.Pin{
		Quote: a.quote, Question: a.question, Title: a.analysis.Title, Concept: a.analysis.Concept, Explanation: a.analysis.Explanation,
		Snapshot: a.snapshot, Reply: a.turnReply(), Meta: a.meta,
	})
	if !writeExplorationError(w, r, err) {
		return
	}
	s.staged.forget(user.ID, in.AnalysisID)
	writeJSON(w, http.StatusCreated, e)
}

func explorationIDParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return idParam(w, r, "exploration_not_found", "探索不存在。")
}

// showExploration is one of the reader's explorations whole: its document
// and its dialogue (#134).
func (s *Server) showExploration(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	d, err := s.courses.ExplorationDetail(r.Context(), currentUser(r), id)
	if !writeExplorationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, explorationView{d, firstQuestion(d)})
}

// explorationView is an exploration as the page shows it: with the
// question its analysis stands for, which opens the dialogue (ADR 0011).
type explorationView struct {
	course.ExplorationDetail
	FirstQuestion string `json:"firstQuestion"`
}

func (s *Server) deleteExploration(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	if !writeExplorationError(w, r, s.courses.DeleteExploration(r.Context(), currentUser(r), id)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// updateExploration manually renames and/or moves one of the reader's free
// explorations (#309, #310).
func (s *Server) updateExploration(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	var in struct {
		Title     *string `json:"title,omitempty"`
		ProjectID *int64  `json:"projectId,omitempty"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Title == nil && in.ProjectID == nil {
		writeExplorationError(w, r, course.ErrBadInput)
		return
	}
	user := currentUser(r)
	var d course.ExplorationDetail
	var err error
	if in.Title != nil {
		d, err = s.courses.RenameExploration(r.Context(), user, id, *in.Title)
		if !writeExplorationError(w, r, err) {
			return
		}
		s.dialogueRuns.updateTitle(user.ID, d.ID, d.Title)
	}
	if in.ProjectID != nil {
		d, err = s.courses.MoveExploration(r.Context(), user, id, *in.ProjectID)
		if !writeExplorationError(w, r, err) {
			return
		}
	}
	writeJSON(w, http.StatusOK, explorationView{d, firstQuestion(d)})
}

// recentExplorations lists the reader's fixed top-5 most recently active
// explorations across free, course, and paper sources (#309).
func (s *Server) recentExplorations(w http.ResponseWriter, r *http.Request) {
	list, err := s.courses.RecentExplorations(r.Context(), currentUser(r))
	if !writeExplorationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"explorations": list})
}

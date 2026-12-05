package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"sync"
	"time"

	"github.com/Bank5y/keine/internal/course"
)

// errStoppedByUser cancels a background exploration dialogue run when the
// reader explicitly clicks Stop (#297).
var errStoppedByUser = errors.New("stopped by user")

const (
	runStatusRunning = "running"
	runStatusDone    = "done"
	runStatusStopped = "stopped"
	runStatusError   = "error"

	runKindTurn  = "turn"
	runKindNode  = "node"
	runKindRetry = "retry"

	finishedRunTTL = 5 * time.Minute
)

// runDescriptor describes the dialogue turn being executed in a background run (#297).
type runDescriptor struct {
	Kind        string          `json:"kind"`
	NodeID      int64           `json:"nodeId,omitempty"`
	ForkTurnID  int64           `json:"forkTurnId,omitempty"`
	NodeKind    course.NodeKind `json:"nodeKind,omitempty"`
	RetryTurnID int64           `json:"retryTurnId,omitempty"`
	Question    course.Question `json:"question"`
}

// dialogueRunSummary is the public JSON view of an active or recently finished
// background exploration dialogue run (#297, #298).
type dialogueRunSummary struct {
	ID               string                   `json:"id"`
	ExplorationID    int64                    `json:"explorationId"`
	ExplorationTitle string                   `json:"explorationTitle"`
	Source           course.ExplorationSource `json:"source,omitempty"`
	CourseID         int64                    `json:"courseId,omitempty"`
	LessonID         int64                    `json:"lessonId,omitempty"`
	PaperID          int64                    `json:"paperId,omitempty"`
	runDescriptor
	Status       string     `json:"status"`
	ErrorCode    string     `json:"errorCode,omitempty"`
	ErrorMessage string     `json:"errorMessage,omitempty"`
	StartedAt    time.Time  `json:"startedAt"`
	FinishedAt   *time.Time `json:"finishedAt,omitempty"`
}

type bufferedEvent struct {
	name string
	data json.RawMessage
}

// dialogueRun is a single background exploration dialogue execution, decoupled
// from any HTTP request lifecycle (#297). It buffers SSE events so reconnecting
// clients can replay from the start and seamlessly tail live events.
type dialogueRun struct {
	id               string
	userID           int64
	explorationID    int64
	explorationTitle string
	source           course.ExplorationSource
	courseID         int64
	lessonID         int64
	paperID          int64
	startedAt        time.Time
	cancel           context.CancelCauseFunc

	mu           sync.Mutex
	desc         runDescriptor
	status       string
	errorCode    string
	errorMessage string
	finishedAt   *time.Time
	finished     bool
	events       []bufferedEvent
	subs         map[chan struct{}]struct{}
}

func newRunID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func (r *dialogueRun) summary() dialogueRunSummary {
	r.mu.Lock()
	defer r.mu.Unlock()
	var fin *time.Time
	if r.finishedAt != nil {
		t := *r.finishedAt
		fin = &t
	}
	return dialogueRunSummary{
		ID:               r.id,
		ExplorationID:    r.explorationID,
		ExplorationTitle: r.explorationTitle,
		Source:           r.source,
		CourseID:         r.courseID,
		LessonID:         r.lessonID,
		PaperID:          r.paperID,
		runDescriptor:    r.desc,
		Status:           r.status,
		ErrorCode:        r.errorCode,
		ErrorMessage:     r.errorMessage,
		StartedAt:        r.startedAt,
		FinishedAt:       fin,
	}
}

func (r *dialogueRun) publish(name string, data any) error {
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.events = append(r.events, bufferedEvent{name: name, data: b})
	for ch := range r.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	r.mu.Unlock()
	return nil
}

func (r *dialogueRun) finish(status, errCode, errMsg string, nodeID int64, now time.Time) {
	r.mu.Lock()
	r.status = status
	r.errorCode = errCode
	r.errorMessage = errMsg
	if nodeID != 0 {
		r.desc.NodeID = nodeID
	}
	t := now
	r.finishedAt = &t
	r.finished = true
	for ch := range r.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
	r.mu.Unlock()
}

func (r *dialogueRun) subscribe() chan struct{} {
	ch := make(chan struct{}, 1)
	r.mu.Lock()
	r.subs[ch] = struct{}{}
	r.mu.Unlock()
	return ch
}

func (r *dialogueRun) unsubscribe(ch chan struct{}) {
	r.mu.Lock()
	delete(r.subs, ch)
	r.mu.Unlock()
}

func (r *dialogueRun) sliceFrom(idx int) ([]bufferedEvent, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if idx >= len(r.events) {
		return nil, r.finished
	}
	batch := make([]bufferedEvent, len(r.events)-idx)
	copy(batch, r.events[idx:])
	return batch, r.finished
}

// streamTo replays buffered events and tails live events to w until the run
// completes or req.Context() is cancelled. Disconnecting the client never
// cancels the underlying background run.
func (r *dialogueRun) streamTo(w http.ResponseWriter, req *http.Request, heartbeat time.Duration) bool {
	w.Header().Set("X-Run-Id", r.id)
	sse, ok := startEvents(w, heartbeat)
	if !ok {
		writeInternal(w, req, errors.New("response cannot stream"))
		return false
	}
	defer sse.close()

	sub := r.subscribe()
	defer r.unsubscribe(sub)

	idx := 0
	for {
		batch, done := r.sliceFrom(idx)
		for _, ev := range batch {
			if err := sse.sendRaw(ev.name, ev.data); err != nil {
				return true
			}
			idx++
		}
		if done {
			return true
		}
		select {
		case <-req.Context().Done():
			return true
		case <-sub:
		}
	}
}

// dialogueRuns tracks in-process active and recently finished background
// exploration dialogue runs (#297). Multiple runs may be active concurrently
// within the same exploration on different nodes.
type dialogueRuns struct {
	mu     sync.Mutex
	now    func() time.Time
	active map[string]*dialogueRun  // runID -> active run
	recent map[int64][]*dialogueRun // userID -> recently finished runs
}

func newDialogueRuns(now func() time.Time) *dialogueRuns {
	if now == nil {
		now = time.Now
	}
	return &dialogueRuns{
		now:    now,
		active: map[string]*dialogueRun{},
		recent: map[int64][]*dialogueRun{},
	}
}

func (m *dialogueRuns) pruneLocked(now time.Time) {
	cutoff := now.Add(-finishedRunTTL)
	for uid, list := range m.recent {
		kept := list[:0]
		for _, r := range list {
			r.mu.Lock()
			fin := r.finishedAt
			r.mu.Unlock()
			if fin != nil && fin.After(cutoff) {
				kept = append(kept, r)
			}
		}
		if len(kept) == 0 {
			delete(m.recent, uid)
		} else {
			m.recent[uid] = kept
		}
	}
}

func (m *dialogueRuns) start(r *dialogueRun) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(m.now())
	m.active[r.id] = r
}

func (m *dialogueRuns) complete(r *dialogueRun) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.active[r.id]; ok && cur == r {
		delete(m.active, r.id)
	}
	m.pruneLocked(m.now())
	// Replace an older finished run only for the same run ID or the same
	// non-zero node, so finished sibling nodes in the same exploration remain visible.
	list := m.recent[r.userID]
	kept := list[:0]
	for _, old := range list {
		sameRun := old.id == r.id
		sameNode := old.explorationID == r.explorationID && r.desc.NodeID != 0 && old.desc.NodeID == r.desc.NodeID
		if !sameRun && !sameNode {
			kept = append(kept, old)
		}
	}
	m.recent[r.userID] = append(kept, r)
}

func (m *dialogueRuns) activeForExploration(userID, explorationID int64) []*dialogueRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeForExplorationLocked(userID, explorationID)
}

func (m *dialogueRuns) activeForExplorationLocked(userID, explorationID int64) []*dialogueRun {
	var out []*dialogueRun
	for _, r := range m.active {
		if r.userID == userID && r.explorationID == explorationID {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].startedAt.Equal(out[j].startedAt) {
			return out[i].startedAt.Before(out[j].startedAt)
		}
		return out[i].id < out[j].id
	})
	return out
}

func (m *dialogueRuns) activeByID(userID, explorationID int64, runID string) *dialogueRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.active[runID]; ok && r.userID == userID && r.explorationID == explorationID {
		return r
	}
	return nil
}

func (m *dialogueRuns) streamableByID(userID, explorationID int64, runID string) *dialogueRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(m.now())
	if r, ok := m.active[runID]; ok && r.userID == userID && r.explorationID == explorationID {
		return r
	}
	for _, r := range m.recent[userID] {
		if r.id == runID && r.explorationID == explorationID {
			return r
		}
	}
	return nil
}

func (m *dialogueRuns) activeFor(userID, explorationID int64) *dialogueRun {
	active := m.activeForExploration(userID, explorationID)
	if len(active) == 0 {
		return nil
	}
	return active[0]
}

func (m *dialogueRuns) streamableFor(userID, explorationID int64) *dialogueRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(m.now())
	if active := m.activeForExplorationLocked(userID, explorationID); len(active) > 0 {
		return active[0]
	}
	list := m.recent[userID]
	for i := len(list) - 1; i >= 0; i-- {
		if list[i].explorationID == explorationID {
			return list[i]
		}
	}
	return nil
}

func (m *dialogueRuns) listFor(userID int64) []dialogueRunSummary {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(m.now())
	out := []dialogueRunSummary{}
	for _, r := range m.active {
		if r.userID == userID {
			out = append(out, r.summary())
		}
	}
	for _, r := range m.recent[userID] {
		out = append(out, r.summary())
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].StartedAt.After(out[j].StartedAt)
	})
	return out
}

func (m *dialogueRuns) updateTitle(userID, explorationID int64, title string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.active {
		if r.userID == userID && r.explorationID == explorationID {
			r.mu.Lock()
			r.explorationTitle = title
			r.mu.Unlock()
		}
	}
	for _, r := range m.recent[userID] {
		if r.explorationID == explorationID {
			r.mu.Lock()
			r.explorationTitle = title
			r.mu.Unlock()
		}
	}
}

// listDialogueRuns returns the signed-in reader's active and recently finished
// background exploration dialogue runs (#297, #298).
func (s *Server) listDialogueRuns(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	writeJSON(w, http.StatusOK, map[string]any{"runs": s.dialogueRuns.listFor(user.ID)})
}

func (s *Server) explorationRunLookup(w http.ResponseWriter, r *http.Request) (userID, explorationID int64, ok bool) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return 0, 0, false
	}
	user := currentUser(r)
	if _, err := s.courses.ExplorationDetail(r.Context(), user, id); !writeDialogueError(w, r, err) {
		return 0, 0, false
	}
	return user.ID, id, true
}

// getExplorationRun returns all active background runs for one exploration
// ("runs"), plus "run" (the earliest active run or null) for compatibility (#297).
func (s *Server) getExplorationRun(w http.ResponseWriter, r *http.Request) {
	userID, id, ok := s.explorationRunLookup(w, r)
	if !ok {
		return
	}
	active := s.dialogueRuns.activeForExploration(userID, id)
	summaries := make([]dialogueRunSummary, 0, len(active))
	for _, run := range active {
		summaries = append(summaries, run.summary())
	}
	var first *dialogueRunSummary
	if len(summaries) > 0 {
		first = &summaries[0]
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": first, "runs": summaries})
}

// streamExplorationRun replays buffered events and tails live events for an
// exploration's active (or recently finished) background run (#297).
func (s *Server) streamExplorationRun(w http.ResponseWriter, r *http.Request) {
	userID, id, ok := s.explorationRunLookup(w, r)
	if !ok {
		return
	}
	var run *dialogueRun
	if runID := r.URL.Query().Get("runId"); runID != "" {
		run = s.dialogueRuns.streamableByID(userID, id, runID)
	} else {
		run = s.dialogueRuns.streamableFor(userID, id)
	}
	if run == nil {
		writeError(w, http.StatusNotFound, "run_not_found", "当前没有进行中的生成任务。")
		return
	}
	run.streamTo(w, r, s.opts.SSEHeartbeat)
}

// streamExplorationRunByID replays buffered events and tails live events for a
// specific background run of an exploration.
func (s *Server) streamExplorationRunByID(w http.ResponseWriter, r *http.Request) {
	userID, id, ok := s.explorationRunLookup(w, r)
	if !ok {
		return
	}
	runID := r.PathValue("run")
	run := s.dialogueRuns.streamableByID(userID, id, runID)
	if run == nil {
		writeError(w, http.StatusNotFound, "run_not_found", "当前没有进行中的生成任务。")
		return
	}
	run.streamTo(w, r, s.opts.SSEHeartbeat)
}

// stopExplorationRun explicitly cancels an exploration's active background run
// so the backend model stops and partial output is persisted (#297).
func (s *Server) stopExplorationRun(w http.ResponseWriter, r *http.Request) {
	userID, id, ok := s.explorationRunLookup(w, r)
	if !ok {
		return
	}
	var run *dialogueRun
	if runID := r.URL.Query().Get("runId"); runID != "" {
		run = s.dialogueRuns.activeByID(userID, id, runID)
	} else {
		run = s.dialogueRuns.activeFor(userID, id)
	}
	if run == nil {
		writeError(w, http.StatusNotFound, "run_not_found", "当前没有进行中的生成任务。")
		return
	}
	run.cancel(errStoppedByUser)
	writeJSON(w, http.StatusOK, map[string]any{"stopped": true, "run": run.summary()})
}

// stopExplorationRunByID explicitly cancels one specific active background run
// of an exploration without affecting other running nodes.
func (s *Server) stopExplorationRunByID(w http.ResponseWriter, r *http.Request) {
	userID, id, ok := s.explorationRunLookup(w, r)
	if !ok {
		return
	}
	runID := r.PathValue("run")
	run := s.dialogueRuns.activeByID(userID, id, runID)
	if run == nil {
		writeError(w, http.StatusNotFound, "run_not_found", "当前没有进行中的生成任务。")
		return
	}
	run.cancel(errStoppedByUser)
	writeJSON(w, http.StatusOK, map[string]any{"stopped": true, "run": run.summary()})
}

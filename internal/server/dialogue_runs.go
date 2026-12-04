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

// dialogueRunSummary is the public JSON view of an active or recently finished
// background exploration dialogue run (#297, #298).
type dialogueRunSummary struct {
	ID               string          `json:"id"`
	ExplorationID    int64           `json:"explorationId"`
	ExplorationTitle string          `json:"explorationTitle"`
	CourseID         int64           `json:"courseId,omitempty"`
	LessonID         int64           `json:"lessonId,omitempty"`
	PaperID          int64           `json:"paperId,omitempty"`
	Kind             string          `json:"kind"`
	NodeID           int64           `json:"nodeId,omitempty"`
	ForkTurnID       int64           `json:"forkTurnId,omitempty"`
	NodeKind         course.NodeKind `json:"nodeKind,omitempty"`
	RetryTurnID      int64           `json:"retryTurnId,omitempty"`
	Question         course.Question `json:"question"`
	Status           string          `json:"status"`
	ErrorCode        string          `json:"errorCode,omitempty"`
	ErrorMessage     string          `json:"errorMessage,omitempty"`
	StartedAt        time.Time       `json:"startedAt"`
	FinishedAt       *time.Time      `json:"finishedAt,omitempty"`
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
	courseID         int64
	lessonID         int64
	paperID          int64
	kind             string
	forkTurnID       int64
	nodeKind         course.NodeKind
	retryTurnID      int64
	question         course.Question
	startedAt        time.Time
	cancel           context.CancelCauseFunc

	mu           sync.Mutex
	nodeID       int64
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
		CourseID:         r.courseID,
		LessonID:         r.lessonID,
		PaperID:          r.paperID,
		Kind:             r.kind,
		NodeID:           r.nodeID,
		ForkTurnID:       r.forkTurnID,
		NodeKind:         r.nodeKind,
		RetryTurnID:      r.retryTurnID,
		Question:         r.question,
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
		r.nodeID = nodeID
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
// exploration dialogue runs (#297).
type dialogueRuns struct {
	mu     sync.Mutex
	now    func() time.Time
	active map[int64]*dialogueRun   // explorationID -> active run
	recent map[int64][]*dialogueRun // userID -> recently finished runs
}

func newDialogueRuns(now func() time.Time) *dialogueRuns {
	if now == nil {
		now = time.Now
	}
	return &dialogueRuns{
		now:    now,
		active: map[int64]*dialogueRun{},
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
	m.active[r.explorationID] = r
}

func (m *dialogueRuns) complete(r *dialogueRun) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.active[r.explorationID]; ok && cur == r {
		delete(m.active, r.explorationID)
	}
	m.pruneLocked(m.now())
	// Replace any older finished run for the same exploration so recent stays tidy.
	list := m.recent[r.userID]
	kept := list[:0]
	for _, old := range list {
		if old.explorationID != r.explorationID {
			kept = append(kept, old)
		}
	}
	m.recent[r.userID] = append(kept, r)
}

func (m *dialogueRuns) activeFor(userID, explorationID int64) *dialogueRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r, ok := m.active[explorationID]; ok && r.userID == userID {
		return r
	}
	return nil
}

func (m *dialogueRuns) streamableFor(userID, explorationID int64) *dialogueRun {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.pruneLocked(m.now())
	if r, ok := m.active[explorationID]; ok && r.userID == userID {
		return r
	}
	for _, r := range m.recent[userID] {
		if r.explorationID == explorationID {
			return r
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

// listDialogueRuns returns the signed-in reader's active and recently finished
// background exploration dialogue runs (#297, #298).
func (s *Server) listDialogueRuns(w http.ResponseWriter, r *http.Request) {
	user := currentUser(r)
	writeJSON(w, http.StatusOK, map[string]any{"runs": s.dialogueRuns.listFor(user.ID)})
}

// getExplorationRun returns the active background run for one exploration,
// or null when none is currently running (#297).
func (s *Server) getExplorationRun(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	user := currentUser(r)
	if _, err := s.courses.ExplorationDetail(r.Context(), user, id); !writeDialogueError(w, r, err) {
		return
	}
	run := s.dialogueRuns.activeFor(user.ID, id)
	if run == nil {
		writeJSON(w, http.StatusOK, map[string]any{"run": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run.summary()})
}

// streamExplorationRun replays buffered events and tails live events for an
// exploration's active (or recently finished) background run (#297).
func (s *Server) streamExplorationRun(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	user := currentUser(r)
	if _, err := s.courses.ExplorationDetail(r.Context(), user, id); !writeDialogueError(w, r, err) {
		return
	}
	run := s.dialogueRuns.streamableFor(user.ID, id)
	if run == nil {
		writeError(w, http.StatusNotFound, "run_not_found", "当前没有进行中的生成任务。")
		return
	}
	run.streamTo(w, r, s.opts.SSEHeartbeat)
}

// stopExplorationRun explicitly cancels an exploration's active background run
// so the backend model stops and partial output is persisted (#297).
func (s *Server) stopExplorationRun(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	user := currentUser(r)
	if _, err := s.courses.ExplorationDetail(r.Context(), user, id); !writeDialogueError(w, r, err) {
		return
	}
	run := s.dialogueRuns.activeFor(user.ID, id)
	if run == nil {
		writeError(w, http.StatusNotFound, "run_not_found", "当前没有进行中的生成任务。")
		return
	}
	run.cancel(errStoppedByUser)
	writeJSON(w, http.StatusOK, map[string]any{"stopped": true, "run": run.summary()})
}

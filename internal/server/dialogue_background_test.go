package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Bank5y/keine/internal/assistant"
)

// waitUntil polls cond until it returns true or timeout elapses.
func waitUntil(t *testing.T, timeout time.Duration, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", desc)
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func TestDialogueContinuesAndPersistsAfterClientDisconnect(t *testing.T) {
	t.Parallel()
	firstSent := make(chan struct{})
	release, closeRelease := gate(t)

	m := newScriptedModel(
		texts(goodAnswer),
		step{
			stream: func(ctx context.Context, _ assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
				if err := emit(assistant.Event{Kind: assistant.EventText, Text: "前半段。"}); err != nil {
					return assistant.Result{}, err
				}
				close(firstSent)
				select {
				case <-release:
				case <-ctx.Done():
					return assistant.Result{}, ctx.Err()
				}
				if err := emit(assistant.Event{Kind: assistant.EventText, Text: "后半段。"}); err != nil {
					return assistant.Result{}, err
				}
				return assistant.Result{Finish: assistant.FinishStop}, nil
			},
		},
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)
	after := firstTurn(t, bob, exp)

	// Start askTurn with a cancellable client context and disconnect right after first delta.
	reqCtx, cancelReq := context.WithCancel(context.Background())
	defer cancelReq()
	body, _ := json.Marshal(map[string]any{"after": after, "question": question("后台继续写完")})
	req, _ := http.NewRequestWithContext(reqCtx, "POST", bob.a.srv.URL+fmt.Sprintf("/api/explorations/%d/turns", exp), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	res, err := bob.http.Do(req)
	if err != nil {
		t.Fatalf("start askTurn: %v", err)
	}
	sc := bufio.NewScanner(res.Body)
	gotFirst := false
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "data: ") && strings.Contains(line, "前半段。") {
			gotFirst = true
			break
		}
	}
	if !gotFirst {
		res.Body.Close()
		t.Fatal("never received first delta before disconnecting")
	}
	// Simulate browser tab close / page switch.
	cancelReq()
	res.Body.Close()

	// Give the server a moment to observe client disconnect, then let the model finish.
	time.Sleep(50 * time.Millisecond)
	closeRelease()

	// Wait for the turn to be persisted in PostgreSQL.
	var turns []map[string]any
	waitUntil(t, 5*time.Second, "turn persisted after disconnect", func() bool {
		d := detail(t, bob, exp)
		turns = turnsOf(nodeOf(t, d, 0))
		return len(turns) == 2
	})
	kept := turns[1]
	if kept["reply"] != "前半段。后半段。" {
		t.Fatalf("persisted reply = %q, want %q", kept["reply"], "前半段。后半段。")
	}
	if meta := kept["meta"].(map[string]any); meta["interrupted"] != nil {
		t.Fatalf("expected non-interrupted turn, got interrupted=%v", meta["interrupted"])
	}
}

func TestActiveRunListingAndReconnectReplayTail(t *testing.T) {
	t.Parallel()
	firstSent := make(chan struct{})
	release, closeRelease := gate(t)

	m := newScriptedModel(
		texts(goodAnswer),
		step{
			stream: func(ctx context.Context, _ assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
				if err := emit(assistant.Event{Kind: assistant.EventText, Text: "已生成片段。"}); err != nil {
					return assistant.Result{}, err
				}
				close(firstSent)
				select {
				case <-release:
				case <-ctx.Done():
					return assistant.Result{}, ctx.Err()
				}
				if err := emit(assistant.Event{Kind: assistant.EventText, Text: "续接片段。"}); err != nil {
					return assistant.Result{}, err
				}
				return assistant.Result{Finish: assistant.FinishStop}, nil
			},
		},
	)
	a := aiApp(t, m)
	bob, alice := a.user("bob"), a.user("alice")
	courseID, lessonID, exp := pinnedExploration(t, bob)
	after := firstTurn(t, bob, exp)

	// Start run and disconnect after receiving the first chunk.
	reqCtx, cancelReq := context.WithCancel(context.Background())
	defer cancelReq()
	body, _ := json.Marshal(map[string]any{"after": after, "question": question("断线后重连我")})
	req, _ := http.NewRequestWithContext(reqCtx, "POST", bob.a.srv.URL+fmt.Sprintf("/api/explorations/%d/turns", exp), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := bob.http.Do(req)
	if err != nil {
		t.Fatalf("start askTurn: %v", err)
	}
	<-firstSent
	cancelReq()
	res.Body.Close()

	// Active run query for this exploration returns running metadata.
	gotOne := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/explorations/%d/run", exp), nil)).json()
	runMap, ok := gotOne["run"].(map[string]any)
	if !ok || runMap == nil {
		t.Fatalf("expected active run, got %v", gotOne)
	}
	if runMap["status"] != "running" || int(runMap["explorationId"].(float64)) != exp {
		t.Fatalf("unexpected run summary: %v", runMap)
	}
	if int(runMap["courseId"].(float64)) != courseID || int(runMap["lessonId"].(float64)) != lessonID {
		t.Fatalf("expected courseId=%d lessonId=%d, got %v", courseID, lessonID, runMap)
	}
	if runMap["kind"] != "turn" || runMap["explorationTitle"] == "" {
		t.Fatalf("unexpected run metadata: %v", runMap)
	}

	// Global active run listing shows bob's run, and not to alice.
	bobRuns := bob.mustOK(bob.do("GET", "/api/explorations/runs", nil)).json()["runs"].([]any)
	if len(bobRuns) != 1 {
		t.Fatalf("expected 1 run for bob, got %d", len(bobRuns))
	}
	aliceRuns := alice.mustOK(alice.do("GET", "/api/explorations/runs", nil)).json()["runs"].([]any)
	if len(aliceRuns) != 0 {
		t.Fatalf("expected 0 runs for alice, got %d", len(aliceRuns))
	}

	// Reconnect via SSE stream: must replay "已生成片段。", then live-tail "续接片段。" and "done".
	streamReq, _ := http.NewRequest("GET", bob.a.srv.URL+fmt.Sprintf("/api/explorations/%d/run/stream", exp), nil)
	streamRes, err := bob.http.Do(streamReq)
	if err != nil {
		t.Fatalf("stream reconnect: %v", err)
	}
	defer streamRes.Body.Close()
	if streamRes.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d, want 200", streamRes.StatusCode)
	}

	// Release model after reconnect has subscribed (small delay to let replay flush first).
	go func() {
		time.Sleep(30 * time.Millisecond)
		closeRelease()
	}()

	events := readEvents(t, bufio.NewScanner(streamRes.Body))
	var combined strings.Builder
	for _, ev := range events {
		if ev.name == "delta" {
			if txt, ok := ev.data["text"].(string); ok {
				combined.WriteString(txt)
			}
		}
	}
	if combined.String() != "已生成片段。续接片段。" {
		t.Fatalf("replayed + tailed text = %q, want %q", combined.String(), "已生成片段。续接片段。")
	}
	last := lastEvent(t, events)
	if last.name != "done" {
		t.Fatalf("expected done event, got %+v", last)
	}

	// After completion, GET /run returns null, while GET /runs retains the finished summary.
	waitUntil(t, 2*time.Second, "run marked finished", func() bool {
		afterRun := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/explorations/%d/run", exp), nil)).json()
		return afterRun["run"] == nil
	})
	finishedList := bob.mustOK(bob.do("GET", "/api/explorations/runs", nil)).json()["runs"].([]any)
	if len(finishedList) != 1 || finishedList[0].(map[string]any)["status"] != "done" {
		t.Fatalf("expected finished run in list, got %v", finishedList)
	}
}

func TestExplicitStopCancelsModelAndKeepsPartialOutput(t *testing.T) {
	t.Parallel()
	partialSent := make(chan struct{})
	modelCancelled := make(chan struct{})

	m := newScriptedModel(
		texts(goodAnswer),
		step{
			stream: func(ctx context.Context, _ assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
				if err := emit(assistant.Event{Kind: assistant.EventText, Text: "写到一半的内容。"}); err != nil {
					return assistant.Result{}, err
				}
				close(partialSent)
				<-ctx.Done()
				close(modelCancelled)
				return assistant.Result{}, ctx.Err()
			},
		},
		texts("重试后的完整回答。"),
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)
	after := firstTurn(t, bob, exp)

	// Start the run in a goroutine and collect SSE events.
	var (
		events []sseEvent
		doneCh = make(chan struct{})
	)
	go func() {
		defer close(doneCh)
		events, _ = postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns", exp), map[string]any{
			"after": after, "question": question("写很长的内容"),
		})
	}()

	<-partialSent
	// Explicitly stop the background run.
	stopResp := bob.mustOK(bob.do("POST", fmt.Sprintf("/api/explorations/%d/run/stop", exp), nil)).json()
	if stopResp["stopped"] != true {
		t.Fatalf("expected stopped=true, got %v", stopResp)
	}

	// Verify backend model context was genuinely cancelled.
	select {
	case <-modelCancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("backend model context was not cancelled by explicit stop")
	}

	<-doneCh
	last := lastEvent(t, events)
	if last.name != "error" || last.data["code"] != "stopped" || last.data["kept"] != true {
		t.Fatalf("expected stopped error event with kept=true, got %+v", last)
	}
	keptTurn, _ := last.data["result"].(map[string]any)
	if keptTurn == nil || keptTurn["reply"] != "写到一半的内容。" {
		t.Fatalf("expected partial reply kept, got %v", keptTurn)
	}
	if keptTurn["meta"].(map[string]any)["interrupted"] != "stopped" {
		t.Fatalf("expected interrupted=stopped, got %v", keptTurn["meta"])
	}

	// Stopping again when no run is active returns 404 run_not_found.
	expectError(t, bob.do("POST", fmt.Sprintf("/api/explorations/%d/run/stop", exp), nil), http.StatusNotFound, "run_not_found")

	// Stopped turn can be retried in place.
	retryEvents, r := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns/%d/retry", exp, idOf(keptTurn)), map[string]any{})
	expectStatus(t, r, http.StatusOK)
	retryLast := lastEvent(t, retryEvents)
	if retryLast.name != "done" || retryLast.data["result"].(map[string]any)["reply"] != "重试后的完整回答。" {
		t.Fatalf("retry of stopped turn failed: %+v", retryLast)
	}
}

func TestBackgroundDialogueConcurrencyThreePerUserAndSerialPerExploration(t *testing.T) {
	t.Parallel()
	open1, release1 := gate(t)
	open2, release2 := gate(t)
	open3, release3 := gate(t)
	started := make(chan struct{}, 4)

	blockedStep := func(open chan struct{}, reply string) step {
		return step{
			stream: func(ctx context.Context, _ assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
				started <- struct{}{}
				select {
				case <-open:
				case <-ctx.Done():
					return assistant.Result{}, ctx.Err()
				}
				_ = emit(assistant.Event{Kind: assistant.EventText, Text: reply})
				return assistant.Result{Finish: assistant.FinishStop}, nil
			},
		}
	}

	m := newScriptedModel(
		// 4 analyses to pin 4 separate explorations
		texts(goodAnswer), texts(goodAnswer), texts(goodAnswer), texts(goodAnswer),
		// 3 concurrent blocked followups + 1 followup after a slot frees up
		blockedStep(open1, "探索1完成。"),
		blockedStep(open2, "探索2完成。"),
		blockedStep(open3, "探索3完成。"),
		texts("探索4完成。"),
	)
	a := aiApp(t, m)
	bob := a.user("bob")

	var exps [4]int
	var firstTurns [4]int
	for i := range 4 {
		_, _, exp := pinnedExploration(t, bob)
		exps[i] = exp
		firstTurns[i] = firstTurn(t, bob, exp)
	}

	// Start 3 concurrent background runs on 3 different explorations, waiting
	// for each to enter its scripted step so open1/open2/open3 bind deterministically.
	var done [3]chan struct{}
	for i := range 3 {
		done[i] = make(chan struct{})
		go func(idx int) {
			defer close(done[idx])
			postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns", exps[idx]), map[string]any{
				"after": firstTurns[idx], "question": question(fmt.Sprintf("并发任务 %d", idx+1)),
			})
		}(i)
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatalf("expected concurrent dialogue run %d to reach the model", i+1)
		}
	}

	// Same exploration serial limit: 2nd question on exps[0] is rejected with 409 exploration_run_in_progress.
	_, sameExpResp := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns", exps[0]), map[string]any{
		"after": firstTurns[0], "question": question("同探索再问一次"),
	})
	expectError(t, sameExpResp, http.StatusConflict, "exploration_run_in_progress")

	// Per-user 3-concurrency limit: 4th exploration is rejected with 429 too_many_runs.
	_, fourthResp := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns", exps[3]), map[string]any{
		"after": firstTurns[3], "question": question("第4个并发任务"),
	})
	expectError(t, fourthResp, http.StatusTooManyRequests, "too_many_runs")

	// Release run 1: once it finishes, exploration 4 can start and succeed.
	release1()
	<-done[0]
	waitUntil(t, 2*time.Second, "slot 1 released", func() bool {
		r := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/explorations/%d/run", exps[0]), nil)).json()
		return r["run"] == nil
	})
	kept4, last4 := ask(t, bob, exps[3], firstTurns[3], "现在可以跑第4个了")
	if last4.name != "done" || kept4["reply"] != "探索4完成。" {
		t.Fatalf("4th exploration after slot freed: %+v (%v)", last4, kept4)
	}

	release2()
	release3()
	<-done[1]
	<-done[2]
}

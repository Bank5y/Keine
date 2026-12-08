package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/server"
)

func TestFollowupUsesHighOutputCapBoundedByModelMaxOutput(t *testing.T) {
	t.Parallel()
	// Default (no max_output configured on site model): 32,768 tokens.
	m := newScriptedModel(texts(goodAnswer), texts("默认上限回复。"))
	a := aiApp(t, m)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)

	ask(t, bob, exp, firstTurn(t, bob, exp), "详细展开讲讲")
	calls := m.calls()
	if got := calls[1].MaxTokens; got != 32768 {
		t.Fatalf("default followup MaxTokens = %d, want 32768", got)
	}

	// Lower max_output on site model (e.g. 16384): capped at 16384.
	m2 := newScriptedModel(texts(goodAnswer), texts("较低上限回复。"))
	a2 := newApp(t, withModel(m2), withMasterKey(masterKey))
	mapModel(t, a2, map[string]any{"searchRoute": "off", "maxOutput": 16384}, false)
	bob2 := a2.user("bob")
	_, _, exp2 := pinnedExploration(t, bob2)

	ask(t, bob2, exp2, firstTurn(t, bob2, exp2), "详细展开讲讲")
	if got := m2.calls()[1].MaxTokens; got != 16384 {
		t.Fatalf("bounded followup MaxTokens = %d, want 16384", got)
	}

	// Higher max_output on site model (e.g. 65536): still defaults to 32,768.
	m3 := newScriptedModel(texts(goodAnswer), texts("较高配置回复。"))
	a3 := newApp(t, withModel(m3), withMasterKey(masterKey))
	mapModel(t, a3, map[string]any{"searchRoute": "off", "maxOutput": 65536}, false)
	bob3 := a3.user("bob")
	_, _, exp3 := pinnedExploration(t, bob3)

	ask(t, bob3, exp3, firstTurn(t, bob3, exp3), "详细展开讲讲")
	if got := m3.calls()[1].MaxTokens; got != 32768 {
		t.Fatalf("high model maxOutput followup MaxTokens = %d, want 32768", got)
	}
}

func TestFollowupAllowsThirtyToolStepsAndWrapsUpAtSixtySecondsLeft(t *testing.T) {
	t.Parallel()
	// FollowupMaxSteps (30) tool calls followed by the forced final answer (31st call with tool_choice=none).
	steps := []step{texts(goodAnswer)}
	for i := range assistant.FollowupMaxSteps {
		steps = append(steps, step{
			events: []assistant.Event{{
				Kind:     assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{ID: fmt.Sprintf("c%d", i+1), Name: "list_sections", Arguments: `{"lesson":"l01"}`},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		})
	}
	steps = append(steps, texts("30 步之后收尾作答。"))
	m := newScriptedModel(steps...)
	a := aiApp(t, m)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)

	turn, last := ask(t, bob, exp, firstTurn(t, bob, exp), "多查几次")
	if last.name != "done" || turn["reply"] != "30 步之后收尾作答。" {
		t.Fatalf("got %+v (%v)", last, turn)
	}
	calls := m.calls()[1:] // exclude analysis
	wantCalls := assistant.FollowupMaxSteps + 1
	if len(calls) != wantCalls {
		t.Fatalf("expected %d followup calls (%d tool steps + 1 answer), got %d", wantCalls, assistant.FollowupMaxSteps, len(calls))
	}
	if calls[assistant.FollowupMaxSteps-1].ToolChoice != "auto" {
		t.Fatalf("last tool call ToolChoice = %q, want auto", calls[assistant.FollowupMaxSteps-1].ToolChoice)
	}
	if calls[assistant.FollowupMaxSteps].ToolChoice != "none" {
		t.Fatalf("wrap-up call ToolChoice = %q, want none", calls[assistant.FollowupMaxSteps].ToolChoice)
	}

	// Soft deadline on default 600s deadline: at +530s still allowed to use tools;
	// at +541s (<60s remaining) switches to tool_choice=none with wrap-up note.
	now := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	mClock := newScriptedModel(
		texts(goodAnswer),
		step{
			before: func() { now = now.Add(530 * time.Second) },
			events: []assistant.Event{{
				Kind:     assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{ID: "t1", Name: "list_sections", Arguments: `{"lesson":"l01"}`},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		step{
			before: func() { now = now.Add(15 * time.Second) }, // total 545s elapsed -> 55s left (< 60s)
			events: []assistant.Event{{
				Kind:     assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{ID: "t2", Name: "list_sections", Arguments: `{"lesson":"l01"}`},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		texts("时间快到了，直接收尾。"),
	)
	aClock := aiAppWith(t, mClock, false, func(o *server.Options) {
		o.Now = func() time.Time { return now }
		// Production sets RunDeadline = 120s (DefaultDeadline); Followup must still use 600s.
		o.RunDeadline = assistant.DefaultDeadline
	})
	bobClock := aClock.user("bob")
	_, _, expClock := pinnedExploration(t, bobClock)

	turnClock, lastClock := ask(t, bobClock, expClock, firstTurn(t, bobClock, expClock), "慢慢查")
	if lastClock.name != "done" || turnClock["reply"] != "时间快到了，直接收尾。" {
		t.Fatalf("clock run got %+v (%v)", lastClock, turnClock)
	}
	clockCalls := mClock.calls()[1:]
	if len(clockCalls) != 3 {
		t.Fatalf("expected 3 followup calls, got %d", len(clockCalls))
	}
	if clockCalls[1].ToolChoice != "auto" {
		t.Fatalf("at 530s elapsed (70s left), ToolChoice = %q, want auto", clockCalls[1].ToolChoice)
	}
	if clockCalls[2].ToolChoice != "none" {
		t.Fatalf("at 545s elapsed (55s left), ToolChoice = %q, want none", clockCalls[2].ToolChoice)
	}
	lastMsg := clockCalls[2].Messages[len(clockCalls[2].Messages)-1].Content
	if !strings.Contains(lastMsg, "时间快到了") {
		t.Fatalf("expected wrap-up reminder in last message, got %q", lastMsg)
	}
	_ = http.StatusOK
}

func TestFollowupIdleTimerResetsOnAnyEventAndSSESendsHeartbeat(t *testing.T) {
	t.Parallel()
	// Idle timeout is 90ms; the model sends keepalive/empty-thinking/ping events
	// every 25ms for 160ms (> 90ms total) before emitting the answer. It must succeed,
	// and the raw SSE response must contain ": keep-alive" heartbeat comments.
	m := newScriptedModel(
		texts(goodAnswer),
		step{
			stream: func(ctx context.Context, _ assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
				for range 6 {
					select {
					case <-ctx.Done():
						return assistant.Result{}, ctx.Err()
					case <-time.After(25 * time.Millisecond):
					}
					if err := emit(assistant.Event{Kind: assistant.EventPing}); err != nil {
						return assistant.Result{}, err
					}
				}
				if err := emit(assistant.Event{Kind: assistant.EventText, Text: "长思考后顺利完成。"}); err != nil {
					return assistant.Result{}, err
				}
				return assistant.Result{Finish: assistant.FinishStop}, nil
			},
		},
	)
	a := aiAppWith(t, m, false, func(o *server.Options) {
		o.IdleTimeout = 90 * time.Millisecond
		o.SSEHeartbeat = 30 * time.Millisecond
	})
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)

	b, _ := json.Marshal(map[string]any{"after": firstTurn(t, bob, exp), "question": question("慢慢想")})
	req, _ := http.NewRequest("POST", bob.a.srv.URL+fmt.Sprintf("/api/explorations/%d/turns", exp), bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	res, err := bob.http.Do(req)
	if err != nil {
		t.Fatalf("post turn: %v", err)
	}
	rawBody, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", res.StatusCode, rawBody)
	}
	raw := string(rawBody)
	if !strings.Contains(raw, ": keep-alive\n\n") {
		t.Fatalf("expected SSE keep-alive heartbeat comment in stream, got:\n%s", raw)
	}
	if !strings.Contains(raw, "长思考后顺利完成。") || !strings.Contains(raw, "event: done") {
		t.Fatalf("expected successful done event, got:\n%s", raw)
	}
}

func TestFollowupThinkingZeroTextRetriesWithThinkingOff(t *testing.T) {
	t.Parallel()
	// Case 1: thinking exhausts output with 0 text -> retries once with thinking=false -> succeeds.
	m := newScriptedModel(
		texts(goodAnswer),
		step{
			events: []assistant.Event{{Kind: assistant.EventReasoning, Text: "一直在思考直到耗尽额度..."}},
			result: assistant.Result{Finish: assistant.FinishLength},
		},
		texts("关闭思考后顺利回答。"),
	)
	a := aiAppThinking(t, m, true)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)

	events1, r1 := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns", exp), map[string]any{
		"after": firstTurn(t, bob, exp), "question": question("复杂问题"), "thinking": true,
	})
	expectStatus(t, r1, http.StatusOK)
	last := lastEvent(t, events1)
	turn, _ := last.data["result"].(map[string]any)
	if last.name != "done" || turn["reply"] != "关闭思考后顺利回答。" {
		t.Fatalf("expected retry success, got %+v (%v)", last, turn)
	}
	calls := m.calls()[1:]
	if len(calls) != 2 {
		t.Fatalf("expected 2 followup calls, got %d", len(calls))
	}
	if !calls[0].Thinking || calls[1].Thinking {
		t.Fatalf("expected Thinking true -> false, got %v -> %v", calls[0].Thinking, calls[1].Thinking)
	}

	// Case 2: retry with thinking=false ALSO returns FinishLength with 0 text -> truthful error (not "回答太长被截断了").
	m2 := newScriptedModel(
		texts(goodAnswer),
		step{
			events: []assistant.Event{{Kind: assistant.EventReasoning, Text: "思考耗尽..."}},
			result: assistant.Result{Finish: assistant.FinishLength},
		},
		step{
			result: assistant.Result{Finish: assistant.FinishLength},
		},
	)
	a2 := aiAppThinking(t, m2, true)
	bob2 := a2.user("bob")
	_, _, exp2 := pinnedExploration(t, bob2)

	events2, r2 := postEvents(t, bob2, fmt.Sprintf("/api/explorations/%d/turns", exp2), map[string]any{
		"after": firstTurn(t, bob2, exp2), "question": question("还是写不出来"), "thinking": true,
	})
	expectStatus(t, r2, http.StatusOK)
	last2 := lastEvent(t, events2)
	if last2.name != "error" {
		t.Fatalf("expected error event, got %+v", last2)
	}
	msg, _ := last2.data["message"].(string)
	if strings.Contains(msg, "回答太长被截断了") || msg == "" {
		t.Fatalf("expected truthful thinking-exhausted message, got %q (code=%v)", msg, last2.data["code"])
	}
	if len(m2.calls()[1:]) != 2 {
		t.Fatalf("expected exactly 2 calls (1 retry), got %d", len(m2.calls()[1:]))
	}
}

func TestFollowupAutoContinuesPlainTextWithSeamDedupUpToThreeTimes(t *testing.T) {
	t.Parallel()
	// Case 1: truncated reply continues and removes seam overlap.
	const (
		part1 = "第一段深入分析系统的状态机流转过程，核心在于消息投递的幂等性保障，"
		part2 = "消息投递的幂等性保障，这样在重试时不会产生重复副作用。"
		want  = "第一段深入分析系统的状态机流转过程，核心在于消息投递的幂等性保障，这样在重试时不会产生重复副作用。"
	)
	m := newScriptedModel(
		texts(goodAnswer),
		step{
			events: []assistant.Event{{Kind: assistant.EventText, Text: part1}},
			result: assistant.Result{Finish: assistant.FinishLength},
		},
		step{
			events: []assistant.Event{{Kind: assistant.EventText, Text: part2}},
			result: assistant.Result{Finish: assistant.FinishStop},
		},
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)

	turn, last := ask(t, bob, exp, firstTurn(t, bob, exp), "写一份详细分析")
	if last.name != "done" {
		t.Fatalf("expected done, got %+v", last)
	}
	if turn["reply"] != want {
		t.Fatalf("reply = %q, want %q", turn["reply"], want)
	}
	calls := m.calls()[1:]
	if len(calls) != 2 {
		t.Fatalf("expected 2 calls (initial + 1 continue), got %d", len(calls))
	}
	if calls[1].ToolChoice != "none" {
		t.Fatalf("continuation ToolChoice = %q, want none", calls[1].ToolChoice)
	}

	// Case 2: still truncated after 3 continuations (4 calls total) -> output_truncated with kept text.
	m2 := newScriptedModel(
		texts(goodAnswer),
		step{events: []assistant.Event{{Kind: assistant.EventText, Text: "A1."}}, result: assistant.Result{Finish: assistant.FinishLength}},
		step{events: []assistant.Event{{Kind: assistant.EventText, Text: "A2."}}, result: assistant.Result{Finish: assistant.FinishLength}},
		step{events: []assistant.Event{{Kind: assistant.EventText, Text: "A3."}}, result: assistant.Result{Finish: assistant.FinishLength}},
		step{events: []assistant.Event{{Kind: assistant.EventText, Text: "A4."}}, result: assistant.Result{Finish: assistant.FinishLength}},
	)
	a2 := aiApp(t, m2)
	bob2 := a2.user("bob")
	_, _, exp2 := pinnedExploration(t, bob2)

	turn2, last2 := ask(t, bob2, exp2, firstTurn(t, bob2, exp2), "超长回复")
	if last2.name != "error" || last2.data["code"] != assistant.CodeOutputTruncated {
		t.Fatalf("expected output_truncated error after 3 continues, got %+v", last2)
	}
	if turn2["reply"] != "A1.A2.A3.A4." {
		t.Fatalf("kept reply = %q, want %q", turn2["reply"], "A1.A2.A3.A4.")
	}
	if len(m2.calls()[1:]) != 4 {
		t.Fatalf("expected 4 calls (1 initial + 3 continues), got %d", len(m2.calls()[1:]))
	}
}

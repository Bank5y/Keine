package server_test

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/assistant"
)

func TestExplorationFileToolsWriteAppendReadEditAndPersist(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(
		texts(goodAnswer),
		// Turn 1: write_file -> write_file(append:true) -> read_file -> edit_file -> final reply
		step{
			events: []assistant.Event{{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        "w1",
					Name:      "write_file",
					Arguments: `{"path":"diagram.html","content":"<h1>Draft</h1>\n<p>Line 2</p>\n"}`,
				},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		step{
			events: []assistant.Event{{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        "w2",
					Name:      "write_file",
					Arguments: `{"path":"diagram.html","content":"<p>Line 3</p>\n","append":true}`,
				},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		step{
			events: []assistant.Event{{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        "r1",
					Name:      "read_file",
					Arguments: `{"path":"diagram.html","start_line":1,"end_line":2}`,
				},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		step{
			events: []assistant.Event{{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        "e1",
					Name:      "edit_file",
					Arguments: `{"path":"diagram.html","old_text":"<h1>Draft</h1>","new_text":"<h1>Final</h1>"}`,
				},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		texts("已生成交互图解文件。"),
		// Turn 2: verifies workspace file manifest is injected into context, and edits the file again.
		step{
			events: []assistant.Event{{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        "e2",
					Name:      "edit_file",
					Arguments: `{"path":"diagram.html","old_text":"Line 3","new_text":"Line 3 Updated"}`,
				},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		texts("已更新第三行。"),
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)

	t1, last1 := ask(t, bob, exp, firstTurn(t, bob, exp), "帮我做一个 HTML 图解")
	if last1.name != "done" || t1["reply"] != "已生成交互图解文件。" {
		t.Fatalf("turn 1 = %+v (%v)", last1, t1)
	}
	files1, _ := t1["files"].([]any)
	if len(files1) != 1 {
		t.Fatalf("turn 1 files = %v, want 1", files1)
	}
	f1 := files1[0].(map[string]any)
	if f1["path"] != "diagram.html" || f1["op"] != "create" {
		t.Fatalf("turn 1 file = %v", f1)
	}
	file1ID := idOf(f1)

	// Read turn 1 file content via API.
	got1 := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/explorations/%d/files/%d", exp, file1ID), nil)).json()
	want1 := "<h1>Final</h1>\n<p>Line 2</p>\n<p>Line 3</p>\n"
	if got1["content"] != want1 {
		t.Fatalf("turn 1 content = %q, want %q", got1["content"], want1)
	}

	// Verify read_file tool result in model messages had lines 1..2 only.
	calls := m.calls()
	readToolMsg := calls[4].Messages[len(calls[4].Messages)-1].Content
	if !strings.Contains(readToolMsg, "<h1>Draft</h1>") || !strings.Contains(readToolMsg, "Line 2") || strings.Contains(readToolMsg, "Line 3") {
		t.Fatalf("read_file(1..2) returned %q", readToolMsg)
	}

	// Turn 2: verify manifest of diagram.html is injected into context.
	t2, last2 := ask(t, bob, exp, idOf(t1), "把第三行改一下")
	if last2.name != "done" {
		t.Fatalf("turn 2 = %+v", last2)
	}
	t2UserMsg := m.calls()[6].Messages[len(m.calls()[6].Messages)-1].Content
	if !strings.Contains(t2UserMsg, "diagram.html") {
		t.Fatalf("expected diagram.html manifest in turn 2 context, got %q", t2UserMsg)
	}
	files2, _ := t2["files"].([]any)
	if len(files2) != 1 || files2[0].(map[string]any)["op"] != "update" {
		t.Fatalf("turn 2 files = %v, want 1 updated file", files2)
	}
	file2ID := idOf(files2[0].(map[string]any))

	// Turn 2 snapshot has updated content, while Turn 1 snapshot is immutable (historical replay).
	got2 := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/explorations/%d/files/%d", exp, file2ID), nil)).json()
	if got2["content"] != "<h1>Final</h1>\n<p>Line 2</p>\n<p>Line 3 Updated</p>\n" {
		t.Fatalf("turn 2 content = %q", got2["content"])
	}
	got1Again := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/explorations/%d/files/%d", exp, file1ID), nil)).json()
	if got1Again["content"] != want1 {
		t.Fatalf("turn 1 historical content mutated: %q", got1Again["content"])
	}

	// Another user cannot read bob's file.
	alice := a.user("alice")
	expectStatus(t, alice.do("GET", fmt.Sprintf("/api/explorations/%d/files/%d", exp, file1ID), nil), http.StatusNotFound)

	// Deleting exploration cascades to exploration_files.
	bob.mustOK(bob.do("DELETE", explorationPath(exp), nil))
	conn, err := pgx.Connect(context.Background(), a.dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var count int
	if err := conn.QueryRow(context.Background(), "SELECT count(*) FROM exploration_files WHERE exploration_id = $1", exp).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("expected 0 exploration_files after cascade delete, got %d", count)
	}
}

func TestExplorationFilesForkIsolationAndReportExcludesFileContent(t *testing.T) {
	t.Parallel()
	const fileSecret = "UNIQUE_WORKSPACE_HTML_PAYLOAD_12345"
	m := newScriptedModel(
		texts(goodAnswer),
		// Main turn 1: create index.html
		step{
			events: []assistant.Event{{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        "m1",
					Name:      "write_file",
					Arguments: fmt.Sprintf(`{"path":"index.html","content":"<p>main-v1 %s</p>"}`, fileSecret),
				},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		texts("主线已创建 index.html。"),
		// Fork child node from main turn 1: overwrite index.html
		step{
			events: []assistant.Event{{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        "c1",
					Name:      "write_file",
					Arguments: `{"path":"index.html","content":"<p>child-v1</p>"}`,
				},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		texts("分支已改写 index.html。"),
		// Main turn 2 (after main turn 1): read index.html -> must still see main-v1, NOT child-v1!
		step{
			events: []assistant.Event{{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        "m2",
					Name:      "read_file",
					Arguments: `{"path":"index.html"}`,
				},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		texts("主线读到的仍是原版本。"),
		// Report generation
		texts("<rep_title>探索报告</rep_title><rep_summary>摘要</rep_summary><rep_body>正文</rep_body><rep_points>- 要点</rep_points>"),
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)

	t1, _ := ask(t, bob, exp, firstTurn(t, bob, exp), "创建页面")
	// Open a child node forked from t1
	evNode, rNode := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/nodes", exp), map[string]any{
		"fork":     idOf(t1),
		"kind":     "child",
		"question": question("分支里改写 index.html"),
	})
	expectStatus(t, rNode, http.StatusOK)
	if last := lastEvent(t, evNode); last.name != "done" {
		t.Fatalf("open node = %+v", last)
	}

	// Continue on main node after t1 -> read_file must see main-v1, not child-v1
	t2, last2 := ask(t, bob, exp, idOf(t1), "主线再读一下 index.html")
	if last2.name != "done" || t2["reply"] != "主线读到的仍是原版本。" {
		t.Fatalf("main turn 2 = %+v (%v)", last2, t2)
	}
	calls := m.calls()
	// Find the read_file tool result message sent back to the model in main turn 2.
	foundMainV1 := false
	for _, msg := range calls[len(calls)-1].Messages {
		if msg.Role == assistant.RoleTool && msg.ToolCallID == "m2" {
			if strings.Contains(msg.Content, "main-v1") && !strings.Contains(msg.Content, "child-v1") {
				foundMainV1 = true
			} else {
				t.Fatalf("main node read_file saw wrong version: %q", msg.Content)
			}
		}
	}
	if !foundMainV1 {
		t.Fatalf("did not find m2 tool result in messages")
	}

	// Generate report -> must NOT inline fileSecret in the report prompt!
	evRep, rRep := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/reports", exp), nil)
	expectStatus(t, rRep, http.StatusOK)
	if last := lastEvent(t, evRep); last.name != "done" {
		t.Fatalf("report = %+v", last)
	}
	repCalls := m.calls()
	repReq := repCalls[len(repCalls)-1]
	for _, msg := range repReq.Messages {
		if strings.Contains(msg.Content, fileSecret) {
			t.Fatalf("report prompt must not inline workspace file content, found %q", fileSecret)
		}
	}
}

func TestExplorationFileLimitsAndEditErrors(t *testing.T) {
	t.Parallel()
	oversized := strings.Repeat("a", assistant.MaxWorkspaceFileBytes+1)
	// Build 21 file-creation tool calls (4 steps x 5 + 1) to test the 20-file limit,
	// plus an oversized write and two invalid edit_file calls.
	steps := []step{texts(goodAnswer)}
	// Step 1: oversized write (>200KB) -> must be rejected and not persisted.
	steps = append(steps, step{
		events: []assistant.Event{{
			Kind: assistant.EventToolCall,
			ToolCall: &assistant.ToolCall{
				ID:        "big",
				Name:      "write_file",
				Arguments: fmt.Sprintf(`{"path":"big.txt","content":%q}`, oversized),
			},
		}},
		result: assistant.Result{Finish: assistant.FinishToolCalls},
	})
	// Steps 2..5: create 20 files (5 per step, within MaxParallel=5)
	for batch := range 4 {
		var evs []assistant.Event
		for j := range 5 {
			idx := batch*5 + j + 1
			evs = append(evs, assistant.Event{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        fmt.Sprintf("f%d", idx),
					Name:      "write_file",
					Arguments: fmt.Sprintf(`{"path":"f%02d.txt","content":"dup dup\n"}`, idx),
				},
			})
		}
		steps = append(steps, step{events: evs, result: assistant.Result{Finish: assistant.FinishToolCalls}})
	}
	// Step 6: 21st file (rejected), plus non-match edit and non-unique edit on f01.txt
	steps = append(steps, step{
		events: []assistant.Event{
			{
				Kind:     assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{ID: "f21", Name: "write_file", Arguments: `{"path":"f21.txt","content":"too many"}`},
			},
			{
				Kind:     assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{ID: "enomatch", Name: "edit_file", Arguments: `{"path":"f01.txt","old_text":"missing","new_text":"x"}`},
			},
			{
				Kind:     assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{ID: "eambig", Name: "edit_file", Arguments: `{"path":"f01.txt","old_text":"dup","new_text":"x"}`},
			},
		},
		result: assistant.Result{Finish: assistant.FinishToolCalls},
	})
	steps = append(steps, texts("限制和错误检查完毕。"))

	m := newScriptedModel(steps...)
	a := aiApp(t, m)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)

	turn, last := ask(t, bob, exp, firstTurn(t, bob, exp), "测试边界")
	if last.name != "done" {
		t.Fatalf("got %+v", last)
	}
	files, _ := turn["files"].([]any)
	if len(files) != 20 {
		t.Fatalf("expected exactly 20 persisted files (no big.txt, no f21.txt), got %d", len(files))
	}
	lastCall := m.calls()[len(m.calls())-1]
	toolResults := map[string]string{}
	for _, msg := range lastCall.Messages {
		if msg.Role == assistant.RoleTool {
			toolResults[msg.ToolCallID] = msg.Content
		}
	}
	if !strings.Contains(toolResults["big"], "200KB") {
		t.Fatalf("big file error = %q", toolResults["big"])
	}
	if !strings.Contains(toolResults["f21"], "20") {
		t.Fatalf("21st file error = %q", toolResults["f21"])
	}
	if !strings.Contains(toolResults["enomatch"], "未找到") {
		t.Fatalf("non-match edit error = %q", toolResults["enomatch"])
	}
	if !strings.Contains(toolResults["eambig"], "2 次") {
		t.Fatalf("ambiguous edit error = %q", toolResults["eambig"])
	}
}

func TestTruncatedToolCallIsInterceptedAndModelRetriesInChunks(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(
		texts(goodAnswer),
		// Call 1: write_file cut off at output limit with incomplete JSON arguments!
		step{
			events: []assistant.Event{{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        "cut1",
					Name:      "write_file",
					Arguments: `{"path":"half.html","content":"<div>half written`,
				},
			}},
			result: assistant.Result{Finish: assistant.FinishLength},
		},
		// Call 2: model receives truncation feedback and writes part 1 cleanly.
		step{
			events: []assistant.Event{{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        "ok1",
					Name:      "write_file",
					Arguments: `{"path":"full.html","content":"<div>part 1"}`,
				},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		// Call 3: model appends part 2 with append:true.
		step{
			events: []assistant.Event{{
				Kind: assistant.EventToolCall,
				ToolCall: &assistant.ToolCall{
					ID:        "ok2",
					Name:      "write_file",
					Arguments: `{"path":"full.html","content":" + part 2</div>","append":true}`,
				},
			}},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		texts("已分段写完 full.html。"),
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)

	turn, last := ask(t, bob, exp, firstTurn(t, bob, exp), "写一个大页面")
	if last.name != "done" || turn["reply"] != "已分段写完 full.html。" {
		t.Fatalf("got %+v (%v)", last, turn)
	}
	files, _ := turn["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("expected only full.html (no half.html), got %v", files)
	}
	f := files[0].(map[string]any)
	if f["path"] != "full.html" {
		t.Fatalf("file path = %v, want full.html", f["path"])
	}
	got := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/explorations/%d/files/%d", exp, idOf(f)), nil)).json()
	if got["content"] != "<div>part 1 + part 2</div>" {
		t.Fatalf("content = %q", got["content"])
	}
	// Verify model received truncation feedback mentioning write_file(append) / edit_file.
	call2 := m.calls()[2]
	foundFeedback := false
	for _, msg := range call2.Messages {
		if msg.Role == assistant.RoleTool && msg.ToolCallID == "cut1" {
			if strings.Contains(msg.Content, "截断") && strings.Contains(msg.Content, "append") {
				foundFeedback = true
			} else {
				t.Fatalf("unexpected cut1 feedback: %q", msg.Content)
			}
		}
	}
	if !foundFeedback {
		t.Fatalf("expected truncation feedback for cut1 in call 2 messages")
	}
}

func TestDialogueEmitsLiveFileSSEEventsAndReplaysOnReconnect(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(
		texts(goodAnswer),
		step{
			events: []assistant.Event{
				{Kind: assistant.EventToolDelta, ToolDelta: &assistant.ToolCallDelta{Key: "call-0", ID: "w1", Name: "write_file", ArgsDelta: `{"path":"live.html","content":"<p>hello `}},
				{Kind: assistant.EventToolDelta, ToolDelta: &assistant.ToolCallDelta{Key: "call-0", ID: "w1", Name: "write_file", ArgsDelta: `world</p>"}`}},
				{Kind: assistant.EventToolCall, ToolCall: &assistant.ToolCall{ID: "w1", Name: "write_file", Arguments: `{"path":"live.html","content":"<p>hello world</p>"}`}},
			},
			result: assistant.Result{Finish: assistant.FinishToolCalls},
		},
		texts("已生成 live.html。"),
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)

	events, r := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns", exp), map[string]any{
		"after":    firstTurn(t, bob, exp),
		"question": question("写一个 live.html"),
	})
	expectStatus(t, r, http.StatusOK)
	runID := r.header.Get("X-Run-Id")
	var fileEvents []map[string]any
	for _, ev := range events {
		if ev.name == "file" {
			fileEvents = append(fileEvents, ev.data)
		}
	}
	if len(fileEvents) < 2 {
		t.Fatalf("expected streaming + done file SSE events, got %+v", fileEvents)
	}
	var streamed string
	var sawDone bool
	for _, fe := range fileEvents {
		if fe["status"] == "running" {
			if d, ok := fe["delta"].(string); ok {
				streamed += d
			}
		}
		if fe["status"] == "done" {
			sawDone = true
			if fe["path"] != "live.html" || fe["content"] != "<p>hello world</p>" {
				t.Fatalf("unexpected done file SSE event: %+v", fe)
			}
		}
	}
	if streamed != "<p>hello world</p>" || !sawDone {
		t.Fatalf("streamed=%q sawDone=%v events=%+v", streamed, sawDone, fileEvents)
	}

	// Reconnecting to the buffered run replays the exact same file SSE events.
	res, err := bob.http.Get(bob.a.srv.URL + fmt.Sprintf("/api/explorations/%d/runs/%s/stream", exp, runID))
	if err != nil {
		t.Fatalf("replay stream: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("replay status = %d", res.StatusCode)
	}
	var replayedFiles int
	for _, ev := range readEvents(t, bufio.NewScanner(res.Body)) {
		if ev.name == "file" {
			replayedFiles++
		}
	}
	if replayedFiles != len(fileEvents) {
		t.Fatalf("replayed %d file events, want %d", replayedFiles, len(fileEvents))
	}
}

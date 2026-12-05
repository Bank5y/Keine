package server_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/course"
)

func TestFreeExplorationCreateDialogueToolsFilesReportRenameDelete(t *testing.T) {
	t.Parallel()
	goodReport := "<rep_title>Pre-LN 机制</rep_title><rep_summary>自由探索整理。</rep_summary><rep_body>## 原理\n\n残差支路直接传播梯度。</rep_body><rep_points>- 梯度稳定</rep_points>"
	m := newScriptedModel(
		// Turn 1 of free exploration: creates a workspace file then answers.
		toolStep([]assistant.ToolCall{call("write_file", map[string]any{
			"path":    "notes.md",
			"content": "# Pre-LN\n\nGradient highway.\n",
		})}),
		texts("Pre-LN 把归一化放在子层之前，使主干残差通路无阻断。"),
		// Turn 2 on main node.
		texts("Post-LN 在深层网络初期更容易出现梯度不稳定，需要 warmup。"),
		// Fork child node from turn 1 (must NOT trigger course/paper auto-linking!).
		texts("残差缩放与 RMSNorm 可以进一步降低深层激活方差。"),
		// Report generation on the free exploration.
		texts(goodReport),
		// Course analysis for testing rename refusal on non-free explorations.
		texts(goodAnswer),
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	alice := a.user("alice")

	longQ := "为什么现代大型 Transformer 架构普遍采用 Pre-LN 而不是最初论文中的 Post-LN，它们在梯度流与深层训练稳定性上有何本质差异？"
	events, res := postEvents(t, bob, "/api/explorations/free", map[string]any{
		"question": question(longQ),
	})
	expectStatus(t, res, http.StatusOK)
	if res.header.Get("X-Run-Id") == "" || res.header.Get("X-Exploration-Id") == "" {
		t.Fatalf("missing X-Run-Id (%q) or X-Exploration-Id (%q)", res.header.Get("X-Run-Id"), res.header.Get("X-Exploration-Id"))
	}

	var createdExp map[string]any
	for _, ev := range events {
		if ev.name == "exploration" {
			createdExp = ev.data["exploration"].(map[string]any)
			break
		}
	}
	if createdExp == nil {
		t.Fatalf("missing exploration SSE event: %+v", events)
	}
	expID := int(createdExp["id"].(float64))
	if createdExp["source"] != "free" {
		t.Fatalf("source = %v, want free", createdExp["source"])
	}
	if createdExp["projectName"] != course.DefaultProjectName {
		t.Fatalf("projectName = %v, want %q", createdExp["projectName"], course.DefaultProjectName)
	}
	wantTitle := course.FreeExplorationTitle(longQ)
	if createdExp["title"] != wantTitle || !strings.HasSuffix(wantTitle, "…") {
		t.Fatalf("title = %q, want truncated %q", createdExp["title"], wantTitle)
	}
	done := lastEvent(t, events)
	if done.name != "done" {
		t.Fatalf("free exploration ended with %+v", done)
	}

	// Verify Turn 1 tools & messages: file tools mounted, NO course/paper tools.
	call0 := m.calls()[0]
	names0 := toolNames(call0)
	for _, forbidden := range []string{"read_lesson", "list_sections", "search_course", "read_section", "search_paper", "read_reference"} {
		if slices.Contains(names0, forbidden) {
			t.Errorf("free exploration mounted forbidden tool %q", forbidden)
		}
	}
	for _, want := range []string{"read_file", "write_file", "edit_file"} {
		if !slices.Contains(names0, want) {
			t.Errorf("free exploration missing workspace tool %q", want)
		}
	}
	if len(call0.Messages) != 2 {
		t.Fatalf("first turn messages = %d, want 2 (system + user, no snapshot)", len(call0.Messages))
	}

	// Verify GET /api/explorations/{id} persisted Turn 1 + workspace file.
	d := detail(t, bob, expID)
	if d["source"] != "free" || d["quote"] != "" || d["concept"] != "" || d["explanation"] != "" {
		t.Fatalf("unexpected free detail fields: %+v", d)
	}
	if int(d["courseId"].(float64)) != 0 || d["paperId"] != nil {
		t.Fatalf("free detail should have no courseId/paperId: %+v", d)
	}
	mainTurns := turnsOf(nodeOf(t, d, 0))
	if len(mainTurns) != 1 {
		t.Fatalf("main turns = %d, want 1", len(mainTurns))
	}
	turn1ID := idOf(mainTurns[0])
	files := mainTurns[0]["files"].([]any)
	if len(files) != 1 {
		t.Fatalf("turn 1 files = %v, want 1", files)
	}
	fileID := int(files[0].(map[string]any)["id"].(float64))
	fileBody := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/explorations/%d/files/%d", expID, fileID), nil)).json()
	if fileBody["path"] != "notes.md" || !strings.Contains(fileBody["content"].(string), "Gradient highway") {
		t.Fatalf("unexpected file snapshot: %+v", fileBody)
	}

	// Turn 2 on main node.
	t2, _ := ask(t, bob, expID, turn1ID, "那 Post-LN 为什么容易不稳定？")
	if !strings.Contains(t2["reply"].(string), "warmup") {
		t.Fatalf("turn 2 reply = %v", t2["reply"])
	}

	// Fork a child node from Turn 1 with a selection; verify NO auto-linking call.
	callsBeforeFork := len(m.calls())
	forkEvents, forkRes := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/nodes", expID), map[string]any{
		"fork": turn1ID,
		"kind": "child",
		"question": map[string]any{
			"text":        "怎么进一步稳定？",
			"attachments": []map[string]any{{"kind": "selection", "text": "主干残差通路无阻断"}},
		},
	})
	expectStatus(t, forkRes, http.StatusOK)
	forkDone := lastEvent(t, forkEvents)
	if forkDone.name != "done" {
		t.Fatalf("fork ended with %+v", forkDone)
	}
	if got := len(m.calls()) - callsBeforeFork; got != 1 {
		t.Fatalf("fork made %d model calls, want 1 (no course/paper linker call)", got)
	}
	forkNode := forkDone.data["result"].(map[string]any)
	forkTurns := forkNode["turns"].([]any)
	forkT1 := forkTurns[0].(map[string]any)
	if cl, _ := forkT1["courseLinks"].([]any); len(cl) != 0 {
		t.Fatalf("free fork unexpectedly produced courseLinks: %v", cl)
	}
	if pl, _ := forkT1["paperLinks"].([]any); len(pl) != 0 {
		t.Fatalf("free fork unexpectedly produced paperLinks: %v", pl)
	}

	// Generate exploration report on the free exploration.
	repEvents, repRes := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/reports", expID), nil)
	expectStatus(t, repRes, http.StatusOK)
	repDone := lastEvent(t, repEvents)
	if repDone.name != "done" || repDone.data["title"] != "Pre-LN 机制" {
		t.Fatalf("report ended with %+v", repDone)
	}
	repCall := m.calls()[len(m.calls())-1]
	if len(repCall.Messages) != 2 || strings.Contains(repCall.Messages[0].Content, "读一门课程") {
		t.Fatalf("free report messages unexpected: len=%d sys=%.80q", len(repCall.Messages), repCall.Messages[0].Content)
	}

	// Manual rename + validation + isolation.
	renamed := bob.mustOK(bob.do("PATCH", fmt.Sprintf("/api/explorations/%d", expID), map[string]any{
		"title": "  Transformer   Pre-LN 笔记  ",
	})).json()
	if renamed["title"] != "Transformer Pre-LN 笔记" {
		t.Fatalf("renamed title = %q", renamed["title"])
	}
	expectError(t, bob.do("PATCH", fmt.Sprintf("/api/explorations/%d", expID), map[string]any{"title": "   "}), http.StatusBadRequest, "invalid_title")
	expectError(t, bob.do("PATCH", fmt.Sprintf("/api/explorations/%d", expID), map[string]any{"title": strings.Repeat("字", 81)}), http.StatusBadRequest, "invalid_title")
	expectError(t, alice.do("PATCH", fmt.Sprintf("/api/explorations/%d", expID), map[string]any{"title": "盗改"}), http.StatusNotFound, "exploration_not_found")

	// Course exploration cannot be manually renamed.
	_, _, courseExp := pinnedExploration(t, bob)
	expectError(t, bob.do("PATCH", fmt.Sprintf("/api/explorations/%d", courseExp), map[string]any{"title": "改名"}), http.StatusBadRequest, "cannot_rename_exploration")

	// Delete free exploration.
	expectStatus(t, bob.do("DELETE", fmt.Sprintf("/api/explorations/%d", expID), nil), http.StatusNoContent)
	expectError(t, bob.do("GET", fmt.Sprintf("/api/explorations/%d", expID), nil), http.StatusNotFound, "exploration_not_found")
}

func TestFreeExplorationFirstTurnRetryAndBackgroundRun(t *testing.T) {
	t.Parallel()
	firstSent := make(chan struct{})
	release, closeRelease := gate(t)
	down := step{err: &assistant.Error{Category: assistant.ErrUnavailable, Detail: "down"}}
	m := newScriptedModel(
		// First free exploration: Turn 1 fails (retries once internally) -> retried -> succeeds.
		down, down,
		texts("重试后的首轮完整回答。"),
		// Second free exploration: stays streaming in background after disconnect.
		step{
			stream: func(ctx context.Context, _ assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
				if err := emit(assistant.Event{Kind: assistant.EventText, Text: "流式前段。"}); err != nil {
					return assistant.Result{}, err
				}
				close(firstSent)
				select {
				case <-release:
				case <-ctx.Done():
					return assistant.Result{}, ctx.Err()
				}
				if err := emit(assistant.Event{Kind: assistant.EventText, Text: "流式后段。"}); err != nil {
					return assistant.Result{}, err
				}
				return assistant.Result{Finish: assistant.FinishStop}, nil
			},
		},
	)
	a := aiApp(t, m)
	bob := a.user("bob")

	// 1) Turn 1 failure persists an interrupted turn 1 that can be retried in place.
	events, res := postEvents(t, bob, "/api/explorations/free", map[string]any{
		"question": question("首轮失败测试"),
	})
	expectStatus(t, res, http.StatusOK)
	end := lastEvent(t, events)
	if end.name != "error" || end.data["result"] == nil {
		t.Fatalf("expected failed persisted turn 1, got %+v", end)
	}
	var expID int
	for _, ev := range events {
		if ev.name == "exploration" {
			expID = int(ev.data["exploration"].(map[string]any)["id"].(float64))
		}
	}
	turn1ID := idOf(end.data["result"].(map[string]any))

	retryEvents, retryRes := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns/%d/retry", expID, turn1ID), map[string]any{})
	expectStatus(t, retryRes, http.StatusOK)
	retryDone := lastEvent(t, retryEvents)
	if retryDone.name != "done" {
		t.Fatalf("retry turn 1 ended with %+v", retryDone)
	}
	d := detail(t, bob, expID)
	turns := turnsOf(nodeOf(t, d, 0))
	if len(turns) != 1 || turns[0]["reply"] != "重试后的首轮完整回答。" {
		t.Fatalf("retried turn 1 = %+v", turns)
	}

	// 2) Background run visibility & persistence after client disconnect.
	reqCtx, cancelReq := context.WithCancel(context.Background())
	defer cancelReq()
	raw, _ := json.Marshal(map[string]any{"question": question("后台自由探索")})
	req, _ := http.NewRequestWithContext(reqCtx, "POST", bob.a.srv.URL+"/api/explorations/free", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	httpRes, err := bob.http.Do(req)
	if err != nil {
		t.Fatalf("start free exploration: %v", err)
	}
	var bgExpID int
	_, _ = fmt.Sscanf(httpRes.Header.Get("X-Exploration-Id"), "%d", &bgExpID)
	if bgExpID <= 0 {
		httpRes.Body.Close()
		t.Fatalf("missing X-Exploration-Id header")
	}
	sc := bufio.NewScanner(httpRes.Body)
	gotDelta := false
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "data: ") && strings.Contains(sc.Text(), "流式前段。") {
			gotDelta = true
			break
		}
	}
	if !gotDelta {
		httpRes.Body.Close()
		t.Fatal("never saw first delta")
	}
	cancelReq()
	httpRes.Body.Close()

	// Active run appears in GET /api/explorations/runs with source == "free" and no course/paper IDs.
	runs := bob.mustOK(bob.do("GET", "/api/explorations/runs", nil)).list("runs")
	var found map[string]any
	for _, item := range runs {
		row := item.(map[string]any)
		if int(row["explorationId"].(float64)) == bgExpID && row["status"] == "running" {
			found = row
			break
		}
	}
	if found == nil {
		t.Fatalf("active free run not listed in /api/explorations/runs: %+v", runs)
	}
	if found["source"] != "free" || found["courseId"] != nil || found["paperId"] != nil {
		t.Fatalf("unexpected free run summary: %+v", found)
	}

	closeRelease()
	waitUntil(t, 5*time.Second, "free turn 1 persisted after disconnect", func() bool {
		bd := detail(t, bob, bgExpID)
		ts := turnsOf(nodeOf(t, bd, 0))
		return len(ts) == 1 && ts[0]["reply"] == "流式前段。流式后段。"
	})
}

func TestRecentExplorationsCrossSourceAndOrdering(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(
		texts(goodAnswer), // course exploration
		texts(goodAnswer), // paper exploration
		texts("自由回复 1"),
		texts("自由回复 2"),
		texts("自由回复 3"),
		texts("自由回复 4"),
		texts("课程探索追问，让它回到第一位"),
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	alice := a.user("alice")

	// 1. Course exploration (oldest).
	courseID, lessonID, courseExpID := pinnedExploration(t, bob)
	time.Sleep(15 * time.Millisecond)

	// 2. Paper exploration.
	paperID := int(addPaper(t, bob, "2210.03629")["id"].(float64))
	waitText(t, bob, float64(paperID), "ready")
	pq := paperQuote(t, bob, paperID)
	pEvents, _ := postEvents(t, bob, fmt.Sprintf("/api/papers/%d/analysis", paperID), pq)
	pPinned := bob.do("POST", fmt.Sprintf("/api/papers/%d/explorations", paperID), map[string]any{
		"analysisId": lastEvent(t, pEvents).data["analysisId"],
	})
	expectStatus(t, pPinned, http.StatusCreated)
	paperExpID := int(pPinned.json()["id"].(float64))
	time.Sleep(15 * time.Millisecond)

	// 3-6. Four free explorations -> total 6 explorations across 3 sources.
	var freeIDs []int
	for i := 1; i <= 4; i++ {
		events, res := postEvents(t, bob, "/api/explorations/free", map[string]any{
			"question": question(fmt.Sprintf("自由问题 %d", i)),
		})
		expectStatus(t, res, http.StatusOK)
		for _, ev := range events {
			if ev.name == "exploration" {
				freeIDs = append(freeIDs, int(ev.data["exploration"].(map[string]any)["id"].(float64)))
			}
		}
		time.Sleep(15 * time.Millisecond)
	}

	// Default GET /api/explorations/recent returns fixed top 5 in active_at DESC order
	// (free[3], free[2], free[1], free[0], paperExpID — oldest courseExpID is 6th so excluded).
	recent := bob.mustOK(bob.do("GET", "/api/explorations/recent", nil)).list("explorations")
	if len(recent) != 5 {
		t.Fatalf("recent count = %d, want 5", len(recent))
	}
	wantOrder := []int{freeIDs[3], freeIDs[2], freeIDs[1], freeIDs[0], paperExpID}
	for i, wantID := range wantOrder {
		gotID := int(recent[i].(map[string]any)["id"].(float64))
		if gotID != wantID {
			t.Fatalf("recent[%d].id = %d, want %d (full: %+v)", i, gotID, wantID, recent)
		}
	}
	paperRow := recent[4].(map[string]any)
	if paperRow["source"] != "paper" || int(paperRow["paperId"].(float64)) != paperID {
		t.Fatalf("unexpected paper recent row: %+v", paperRow)
	}

	// Rename freeIDs[0]: title updates, ordering does NOT change.
	bob.mustOK(bob.do("PATCH", fmt.Sprintf("/api/explorations/%d", freeIDs[0]), map[string]any{"title": "已改名的自由探索"}))
	recentAfterRename := bob.mustOK(bob.do("GET", "/api/explorations/recent", nil)).list("explorations")
	if int(recentAfterRename[3].(map[string]any)["id"].(float64)) != freeIDs[0] || recentAfterRename[3].(map[string]any)["title"] != "已改名的自由探索" {
		t.Fatalf("rename affected ordering or title: %+v", recentAfterRename[3])
	}

	// Add a new turn to the oldest course exploration -> bumps it to #1!
	ask(t, bob, courseExpID, firstTurn(t, bob, courseExpID), "继续深入")
	recentAfterTurn := bob.mustOK(bob.do("GET", "/api/explorations/recent", nil)).list("explorations")
	top := recentAfterTurn[0].(map[string]any)
	if int(top["id"].(float64)) != courseExpID || top["source"] != "course" ||
		int(top["courseId"].(float64)) != courseID || int(top["lessonId"].(float64)) != lessonID {
		t.Fatalf("course exploration did not move to top with origin metadata: %+v", top)
	}

	// Isolation: alice sees empty recent list.
	aliceRecent := alice.mustOK(alice.do("GET", "/api/explorations/recent", nil)).list("explorations")
	if len(aliceRecent) != 0 {
		t.Fatalf("alice saw %d recent explorations, want 0", len(aliceRecent))
	}
}

func TestFreeExplorationValidationAndPreflight(t *testing.T) {
	t.Parallel()
	a := aiApp(t, newScriptedModel())
	bob := a.user("bob")

	// Empty question -> 400.
	expectError(t, bob.do("POST", "/api/explorations/free", map[string]any{
		"question": question("   "),
	}), http.StatusBadRequest, "bad_request")

	// Overlong question -> 400 question_too_long.
	expectError(t, bob.do("POST", "/api/explorations/free", map[string]any{
		"question": question(strings.Repeat("问", course.MaxQuestion+1)),
	}), http.StatusBadRequest, "question_too_long")

	// Non-existent projectId -> 404 project_not_found, leaves no ghost exploration.
	expectError(t, bob.do("POST", "/api/explorations/free", map[string]any{
		"projectId": 999999,
		"question":  question("测试项目校验"),
	}), http.StatusNotFound, "project_not_found")

	// Zero credits -> 402 credits_insufficient, leaves no ghost exploration.
	onPlan(t, a, bob, 0)
	expectError(t, bob.do("POST", "/api/explorations/free", map[string]any{
		"question": question("没积分测试"),
	}), http.StatusPaymentRequired, "credits_insufficient")

	recent := bob.mustOK(bob.do("GET", "/api/explorations/recent", nil)).list("explorations")
	if len(recent) != 0 {
		t.Fatalf("failed preflight left ghost explorations: %+v", recent)
	}
}

func TestFreeExplorationHonorsWebSearchAndThinkingToggles(t *testing.T) {
	t.Parallel()
	search := &fakeSearch{}
	m := newScriptedModel(
		texts("不联网但开启思考。"),
		texts("开启联网但关闭思考。"),
	)
	a := newApp(t, withModel(m), withSearch(search), withMasterKey(masterKey))
	admin := a.admin()
	bob := a.user("bob")
	folID := addModel(t, admin, map[string]any{
		"format": "openai", "provider": "deepseek", "key": "sk-ds-12345678",
		"model": "deepseek-chat", "displayName": "DeepSeek/deepseek-chat",
		"searchRoute": "deepseek", "supportsThinking": true, "rates": rates,
	})
	admin.mustOK(admin.do("PUT", "/api/admin/turns/followup", map[string]any{"modelId": folID}))

	events1, r1 := postEvents(t, bob, "/api/explorations/free", map[string]any{
		"question": question("只思考不联网"), "webSearch": false, "thinking": true,
	})
	expectStatus(t, r1, http.StatusOK)
	if last := lastEvent(t, events1); last.name != "done" {
		t.Fatalf("first toggle run failed: %+v", last)
	}
	c0 := m.calls()[0]
	if !c0.Thinking || slices.ContainsFunc(c0.Tools, func(ts assistant.ToolSpec) bool { return strings.HasPrefix(ts.Name, "web_") }) {
		t.Fatalf("free run 1 mismatch: thinking=%v tools=%v", c0.Thinking, toolNames(c0))
	}

	events2, r2 := postEvents(t, bob, "/api/explorations/free", map[string]any{
		"question": question("只联网不思考"), "webSearch": true, "thinking": false,
	})
	expectStatus(t, r2, http.StatusOK)
	if last := lastEvent(t, events2); last.name != "done" {
		t.Fatalf("second toggle run failed: %+v", last)
	}
	c1 := m.calls()[1]
	if c1.Thinking || !slices.ContainsFunc(c1.Tools, func(ts assistant.ToolSpec) bool { return ts.Name == "web_search" }) {
		t.Fatalf("free run 2 mismatch: thinking=%v tools=%v", c1.Thinking, toolNames(c1))
	}
}

func TestFreeExplorationCustomProjectDefaultImmutabilityAndEmptyReport(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(
		texts("归入自定义项目的自由探索回答。"),
		texts("归入默认项目的自由探索回答。"),
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	alice := a.user("alice")

	ctx := context.Background()
	conn, err := pgx.Connect(ctx, a.dbURL)
	if err != nil {
		t.Fatalf("connect db: %v", err)
	}
	defer conn.Close(ctx)

	var bobID, aliceID int64
	if err := conn.QueryRow(ctx, "SELECT id FROM users WHERE username = 'bob'").Scan(&bobID); err != nil {
		t.Fatalf("lookup bob: %v", err)
	}
	if err := conn.QueryRow(ctx, "SELECT id FROM users WHERE username = 'alice'").Scan(&aliceID); err != nil {
		t.Fatalf("lookup alice: %v", err)
	}

	// Create a custom project for bob and verify POST /api/explorations/free honors projectId.
	var customProjID int64
	if err := conn.QueryRow(ctx, `INSERT INTO exploration_projects (user_id, name, is_default) VALUES ($1, '体系结构调研', false) RETURNING id`, bobID).Scan(&customProjID); err != nil {
		t.Fatalf("insert custom project: %v", err)
	}
	events, res := postEvents(t, bob, "/api/explorations/free", map[string]any{
		"projectId": customProjID,
		"question":  question("自定义项目里的自由探索"),
	})
	expectStatus(t, res, http.StatusOK)
	if last := lastEvent(t, events); last.name != "done" {
		t.Fatalf("custom project exploration failed: %+v", last)
	}
	var customExpID int
	for _, ev := range events {
		if ev.name == "exploration" {
			exp := ev.data["exploration"].(map[string]any)
			customExpID = int(exp["id"].(float64))
			if int64(exp["projectId"].(float64)) != customProjID || exp["projectName"] != "体系结构调研" {
				t.Fatalf("unexpected custom project metadata: %+v", exp)
			}
		}
	}
	if d := detail(t, bob, customExpID); int64(d["projectId"].(float64)) != customProjID || d["projectName"] != "体系结构调研" {
		t.Fatalf("GET detail custom project mismatch: %+v", d)
	}
	// Another user cannot create an exploration in bob's custom project.
	expectError(t, alice.do("POST", "/api/explorations/free", map[string]any{
		"projectId": customProjID,
		"question":  question("跨用户访问项目"),
	}), http.StatusNotFound, "project_not_found")

	// Create a default-project exploration for alice, then verify DB protects the built-in 「默认」 project.
	aliceEvents, aliceRes := postEvents(t, alice, "/api/explorations/free", map[string]any{
		"question": question("默认项目不可变测试"),
	})
	expectStatus(t, aliceRes, http.StatusOK)
	if last := lastEvent(t, aliceEvents); last.name != "done" {
		t.Fatalf("alice free exploration failed: %+v", last)
	}
	var defaultProjID int64
	if err := conn.QueryRow(ctx, `SELECT id FROM exploration_projects WHERE user_id = $1 AND is_default = true`, aliceID).Scan(&defaultProjID); err != nil {
		t.Fatalf("default project missing: %v", err)
	}
	if _, err := conn.Exec(ctx, `UPDATE exploration_projects SET name = '已改名' WHERE id = $1`, defaultProjID); err == nil {
		t.Fatal("expected DB to reject renaming default exploration project")
	}
	if _, err := conn.Exec(ctx, `UPDATE exploration_projects SET is_default = false WHERE id = $1`, defaultProjID); err == nil {
		t.Fatal("expected DB to reject demoting default exploration project")
	}
	if _, err := conn.Exec(ctx, `DELETE FROM exploration_projects WHERE id = $1`, defaultProjID); err == nil {
		t.Fatal("expected DB to reject deleting default exploration project directly")
	}

	// Zero-turn exploration report returns dedicated 400 exploration_empty.
	var emptyExpID int64
	if err := conn.QueryRow(ctx, `INSERT INTO explorations (user_id, project_id, quote, title, concept, explanation, snapshot)
		VALUES ($1, $2, '', '空探索', '', '', '{}'::jsonb) RETURNING id`, bobID, customProjID).Scan(&emptyExpID); err != nil {
		t.Fatalf("seed empty exploration: %v", err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO exploration_nodes (exploration_id, kind, name) VALUES ($1, 'main', '空探索')`, emptyExpID); err != nil {
		t.Fatalf("seed main node: %v", err)
	}
	expectError(t, bob.do("POST", fmt.Sprintf("/api/explorations/%d/reports", emptyExpID), nil), http.StatusBadRequest, "exploration_empty")

	// Deleting a user still cascades cleanly across explorations and the default project.
	if _, err := conn.Exec(ctx, `DELETE FROM users WHERE id = $1`, aliceID); err != nil {
		t.Fatalf("deleting user with free exploration and default project failed: %v", err)
	}
}

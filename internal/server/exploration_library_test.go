package server_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/Bank5y/keine/internal/assistant"
)

func TestExplorationLibraryAggregationFilterDeleteAndIsolation(t *testing.T) {
	t.Parallel()
	htmlV1 := "<!doctype html><html><body>v1</body></html>"
	htmlV2 := "<!doctype html><html><body>v2 updated visualization</body></html>"
	htmlV3 := "<!doctype html><html><body>v3 final interactive canvas</body></html>"
	svgDoc := "<svg xmlns=\"http://www.w3.org/2000/svg\"><circle r=\"10\"/></svg>"
	pyCode := "def attention(q, k, v):\n    return q\n"
	goodReport := "<rep_title>可视化报告</rep_title><rep_summary>报告不应进入资源库。</rep_summary><rep_body>## 正文\n\n细节。</rep_body><rep_points>- 要点</rep_points>"

	m := newScriptedModel(
		// 1. Free exploration Turn 1: creates attention.html (v1) and attention.py.
		toolStep([]assistant.ToolCall{
			call("write_file", map[string]any{"path": "attention.html", "content": htmlV1}),
			call("write_file", map[string]any{"path": "src/attention.py", "content": pyCode}),
		}),
		texts("已生成第一版可视化与示例代码。"),
		// 2. Free exploration Turn 2: updates attention.html (v2).
		toolStep([]assistant.ToolCall{
			call("write_file", map[string]any{"path": "attention.html", "content": htmlV2}),
		}),
		texts("已更新第二版可视化。"),
		// 3. Free exploration Turn 3: updates attention.html (v3) so path deletion tests multi-snapshot cleanup.
		toolStep([]assistant.ToolCall{
			call("write_file", map[string]any{"path": "attention.html", "content": htmlV3}),
		}),
		texts("已更新第三版可视化。"),
		// 4. Report on free exploration (must NEVER show in Resource Library).
		texts(goodReport),
		// 5. Course exploration analysis + follow-up creating a diagram.svg.
		texts(goodAnswer),
		toolStep([]assistant.ToolCall{
			call("write_file", map[string]any{"path": "diagram.svg", "content": svgDoc}),
		}),
		texts("已在课程探索中生成架构图。"),
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	alice := a.user("alice")

	// Free exploration Turn 1 + Turn 2 + Report.
	ev1, r1 := postEvents(t, bob, "/api/explorations/free", map[string]any{
		"question": question("可视化 Attention 机制"),
	})
	expectStatus(t, r1, http.StatusOK)
	var freeExpID int
	for _, ev := range ev1 {
		if ev.name == "exploration" {
			freeExpID = int(ev.data["exploration"].(map[string]any)["id"].(float64))
		}
	}
	freeTurn1ID := idOf(lastEvent(t, ev1).data["result"].(map[string]any))
	freeTurn2, _ := ask(t, bob, freeExpID, freeTurn1ID, "再完善一下动画")
	ask(t, bob, freeExpID, idOf(freeTurn2), "加上交互缩放")
	repEv, repRes := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/reports", freeExpID), nil)
	expectStatus(t, repRes, http.StatusOK)
	if last := lastEvent(t, repEv); last.name != "done" {
		t.Fatalf("report failed: %+v", last)
	}

	// Course exploration + diagram.svg.
	_, _, courseExpID := pinnedExploration(t, bob)
	ask(t, bob, courseExpID, firstTurn(t, bob, courseExpID), "画一张 SVG 结构图")

	// 1) Aggregated list & quota check (5 snapshots -> 3 groups; report excluded).
	lib := bob.mustOK(bob.do("GET", "/api/exploration-files", nil)).json()
	storage := lib["storage"].(map[string]any)
	wantTotalBytes := int64(len(htmlV1) + len(htmlV2) + len(htmlV3) + len(pyCode) + len(svgDoc))
	if int64(storage["usedBytes"].(float64)) != wantTotalBytes || int(storage["fileCount"].(float64)) != 5 {
		t.Fatalf("storage = %+v, want usedBytes=%d fileCount=5", storage, wantTotalBytes)
	}
	groups := lib["groups"].([]any)
	if len(groups) != 3 {
		t.Fatalf("groups count = %d, want 3: %+v", len(groups), groups)
	}

	var htmlGroup, svgGroup map[string]any
	for _, raw := range groups {
		g := raw.(map[string]any)
		if g["path"] == "attention.html" {
			htmlGroup = g
		}
		if g["path"] == "diagram.svg" {
			svgGroup = g
		}
	}
	if htmlGroup == nil || svgGroup == nil {
		t.Fatalf("missing expected groups: %+v", groups)
	}
	if int(htmlGroup["snapshotCount"].(float64)) != 3 || htmlGroup["fileType"] != "html" || htmlGroup["source"] != "free" {
		t.Fatalf("unexpected htmlGroup: %+v", htmlGroup)
	}
	htmlSnaps := htmlGroup["snapshots"].([]any)
	newestHTML := htmlSnaps[0].(map[string]any)
	olderHTML := htmlSnaps[2].(map[string]any)
	if int(newestHTML["byteSize"].(float64)) != len(htmlV3) || int(olderHTML["byteSize"].(float64)) != len(htmlV1) {
		t.Fatalf("snapshots not ordered newest-first: %+v", htmlSnaps)
	}
	if svgGroup["fileType"] != "svg" || svgGroup["source"] != "course" {
		t.Fatalf("unexpected svgGroup: %+v", svgGroup)
	}

	// 2) Filtering by keyword (path & exploration title), type, and source.
	byType := bob.mustOK(bob.do("GET", "/api/exploration-files?type=code", nil)).json()["groups"].([]any)
	if len(byType) != 1 || byType[0].(map[string]any)["path"] != "src/attention.py" {
		t.Fatalf("type=code filter = %+v", byType)
	}
	bySource := bob.mustOK(bob.do("GET", "/api/exploration-files?source=course", nil)).json()["groups"].([]any)
	if len(bySource) != 1 || bySource[0].(map[string]any)["path"] != "diagram.svg" {
		t.Fatalf("source=course filter = %+v", bySource)
	}
	byTitle := bob.mustOK(bob.do("GET", "/api/exploration-files?q="+url.QueryEscape("可视化 Attention"), nil)).json()["groups"].([]any)
	if len(byTitle) != 2 {
		t.Fatalf("title search = %+v, want 2 groups from free exploration", byTitle)
	}
	byPath := bob.mustOK(bob.do("GET", "/api/exploration-files?q=diagram", nil)).json()["groups"].([]any)
	if len(byPath) != 1 || byPath[0].(map[string]any)["path"] != "diagram.svg" {
		t.Fatalf("path search = %+v", byPath)
	}

	// 3) Permission isolation: alice sees empty library and cannot read/delete bob's files.
	aliceLib := alice.mustOK(alice.do("GET", "/api/exploration-files", nil)).json()
	if len(aliceLib["groups"].([]any)) != 0 {
		t.Fatalf("alice saw bob's files: %+v", aliceLib)
	}
	olderHTMLID := int(olderHTML["id"].(float64))
	newestHTMLID := int(newestHTML["id"].(float64))
	expectError(t, alice.do("GET", fmt.Sprintf("/api/explorations/%d/files/%d", freeExpID, newestHTMLID), nil), http.StatusNotFound, "file_not_found")
	expectError(t, alice.do("DELETE", fmt.Sprintf("/api/explorations/%d/files/%d", freeExpID, newestHTMLID), nil), http.StatusNotFound, "file_not_found")
	expectError(t, alice.do("DELETE", fmt.Sprintf("/api/explorations/%d/files?path=%s", freeExpID, url.QueryEscape("attention.html")), nil), http.StatusNotFound, "exploration_not_found")

	// 4) Delete single historical snapshot (older v1 of attention.html) -> releases v1 bytes, keeps v2 & v3 intact.
	delOne := bob.mustOK(bob.do("DELETE", fmt.Sprintf("/api/explorations/%d/files/%d", freeExpID, olderHTMLID), nil)).json()
	if int(delOne["deletedFiles"].(float64)) != 1 || int64(delOne["freedBytes"].(float64)) != int64(len(htmlV1)) {
		t.Fatalf("delete single snapshot result = %+v", delOne)
	}
	afterOneStorage := delOne["storage"].(map[string]any)
	if int64(afterOneStorage["usedBytes"].(float64)) != wantTotalBytes-int64(len(htmlV1)) || int(afterOneStorage["fileCount"].(float64)) != 4 {
		t.Fatalf("quota after single delete = %+v", afterOneStorage)
	}
	expectError(t, bob.do("GET", fmt.Sprintf("/api/explorations/%d/files/%d", freeExpID, olderHTMLID), nil), http.StatusNotFound, "file_not_found")
	// Turn 1 of free exploration should now list only src/attention.py, not deleted attention.html v1.
	dAfterOne := detail(t, bob, freeExpID)
	t1Files := turnsOf(nodeOf(t, dAfterOne, 0))[0]["files"].([]any)
	if len(t1Files) != 1 || t1Files[0].(map[string]any)["path"] != "src/attention.py" {
		t.Fatalf("turn 1 files after v1 delete = %+v", t1Files)
	}

	// 5) Delete aggregated path group (all 2 remaining snapshots v2 + v3 of attention.html) -> releases both and removes group.
	delPath := bob.mustOK(bob.do("DELETE", fmt.Sprintf("/api/explorations/%d/files?path=%s", freeExpID, url.QueryEscape("attention.html")), nil)).json()
	wantMultiFreed := int64(len(htmlV2) + len(htmlV3))
	if int(delPath["deletedFiles"].(float64)) != 2 || int64(delPath["freedBytes"].(float64)) != wantMultiFreed {
		t.Fatalf("delete path result = %+v, want deletedFiles=2 freedBytes=%d", delPath, wantMultiFreed)
	}
	afterPathStorage := delPath["storage"].(map[string]any)
	wantRemaining := int64(len(pyCode) + len(svgDoc))
	if int64(afterPathStorage["usedBytes"].(float64)) != wantRemaining || int(afterPathStorage["fileCount"].(float64)) != 2 {
		t.Fatalf("quota after path delete = %+v, want usedBytes=%d fileCount=2", afterPathStorage, wantRemaining)
	}
	// Turn 2 & Turn 3 of free exploration still exist with their replies, but have 0 files.
	dAfterPath := detail(t, bob, freeExpID)
	turns := turnsOf(nodeOf(t, dAfterPath, 0))
	if turns[1]["reply"] != "已更新第二版可视化。" || len(turns[1]["files"].([]any)) != 0 {
		t.Fatalf("turn 2 after path delete = %+v", turns[1])
	}
	if turns[2]["reply"] != "已更新第三版可视化。" || len(turns[2]["files"].([]any)) != 0 {
		t.Fatalf("turn 3 after path delete = %+v", turns[2])
	}
	// Deleting missing path returns 404.
	expectError(t, bob.do("DELETE", fmt.Sprintf("/api/explorations/%d/files?path=attention.html", freeExpID), nil), http.StatusNotFound, "file_not_found")
}

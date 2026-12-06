package server_test

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/Bank5y/keine/internal/course"
)

func TestExplorationProjectCRUDFallbackAndMove(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(
		texts("在默认项目里的首轮回答。"),
		texts("在自定义项目里的首轮回答。"),
		texts(goodAnswer), // course exploration for move refusal check
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	alice := a.user("alice")

	// Initial sidebar always includes built-in 「默认」 project.
	sb0 := bob.mustOK(bob.do("GET", "/api/explorations/sidebar", nil)).json()
	free0 := sb0["free"].([]any)
	if len(free0) != 1 {
		t.Fatalf("initial free projects = %v, want 1 (默认)", free0)
	}
	defProj := free0[0].(map[string]any)
	defID := int(defProj["id"].(float64))
	if defProj["name"] != course.DefaultProjectName || defProj["isDefault"] != true {
		t.Fatalf("default project mismatch: %+v", defProj)
	}

	// Create custom projects + validation.
	expectError(t, bob.do("POST", "/api/exploration-projects", map[string]any{"name": "   "}), http.StatusBadRequest, "invalid_project_name")
	expectError(t, bob.do("POST", "/api/exploration-projects", map[string]any{"name": strings.Repeat("项", 41)}), http.StatusBadRequest, "invalid_project_name")
	expectError(t, bob.do("POST", "/api/exploration-projects", map[string]any{"name": "默认"}), http.StatusConflict, "project_name_taken")

	p1Res := bob.do("POST", "/api/exploration-projects", map[string]any{"name": "  系统架构  "})
	expectStatus(t, p1Res, http.StatusCreated)
	p1 := p1Res.json()
	p1ID := int(p1["id"].(float64))
	if p1["name"] != "系统架构" || p1["isDefault"] != false {
		t.Fatalf("created project = %+v", p1)
	}
	expectError(t, bob.do("POST", "/api/exploration-projects", map[string]any{"name": "系统架构"}), http.StatusConflict, "project_name_taken")

	p2 := bob.mustOK(bob.do("POST", "/api/exploration-projects", map[string]any{"name": "论文精读笔记"})).json()
	p2ID := int(p2["id"].(float64))

	// Rename custom project; protect built-in 「默认」 and cross-user isolation.
	renamed := bob.mustOK(bob.do("PATCH", fmt.Sprintf("/api/exploration-projects/%d", p1ID), map[string]any{"name": "分布式系统"})).json()
	if renamed["name"] != "分布式系统" {
		t.Fatalf("renamed project = %+v", renamed)
	}
	expectError(t, bob.do("PATCH", fmt.Sprintf("/api/exploration-projects/%d", defID), map[string]any{"name": "改默认"}), http.StatusBadRequest, "default_project_protected")
	expectError(t, bob.do("DELETE", fmt.Sprintf("/api/exploration-projects/%d", defID), nil), http.StatusBadRequest, "default_project_protected")
	expectError(t, alice.do("PATCH", fmt.Sprintf("/api/exploration-projects/%d", p1ID), map[string]any{"name": "越权改"}), http.StatusNotFound, "project_not_found")
	expectError(t, alice.do("DELETE", fmt.Sprintf("/api/exploration-projects/%d", p1ID), nil), http.StatusNotFound, "project_not_found")

	// Create one exploration in default, one directly in p1.
	ev1, r1 := postEvents(t, bob, "/api/explorations/free", map[string]any{"question": question("默认里的自由探索")})
	expectStatus(t, r1, http.StatusOK)
	var expDefID int
	for _, ev := range ev1 {
		if ev.name == "exploration" {
			expDefID = int(ev.data["exploration"].(map[string]any)["id"].(float64))
		}
	}
	ev2, r2 := postEvents(t, bob, "/api/explorations/free", map[string]any{
		"projectId": p1ID,
		"question":  question("分布式项目里的自由探索"),
	})
	expectStatus(t, r2, http.StatusOK)
	var expP1ID int
	for _, ev := range ev2 {
		if ev.name == "exploration" {
			expP1ID = int(ev.data["exploration"].(map[string]any)["id"].(float64))
		}
	}

	// Move free exploration from 默认 -> p1, then verify; reject invalid/cross-user targets & course exploration moves.
	moved := bob.mustOK(bob.do("PATCH", fmt.Sprintf("/api/explorations/%d", expDefID), map[string]any{"projectId": p1ID})).json()
	if int(moved["projectId"].(float64)) != p1ID || moved["projectName"] != "分布式系统" {
		t.Fatalf("moved exploration = %+v", moved)
	}
	aliceProj := alice.mustOK(alice.do("POST", "/api/exploration-projects", map[string]any{"name": "Alice项目"})).json()
	expectError(t, bob.do("PATCH", fmt.Sprintf("/api/explorations/%d", expDefID), map[string]any{"projectId": int(aliceProj["id"].(float64))}), http.StatusNotFound, "project_not_found")

	// Atomic PATCH: valid title + invalid projectId must NOT partially rename.
	origTitle := detail(t, bob, expDefID)["title"].(string)
	expectError(t, bob.do("PATCH", fmt.Sprintf("/api/explorations/%d", expDefID), map[string]any{
		"title":     "不应生效的半提交标题",
		"projectId": int(aliceProj["id"].(float64)),
	}), http.StatusNotFound, "project_not_found")
	if got := detail(t, bob, expDefID)["title"].(string); got != origTitle {
		t.Fatalf("non-atomic PATCH committed title %q, want %q", got, origTitle)
	}

	_, _, courseExpID := pinnedExploration(t, bob)
	expectError(t, bob.do("PATCH", fmt.Sprintf("/api/explorations/%d", courseExpID), map[string]any{"projectId": p2ID}), http.StatusBadRequest, "cannot_move_exploration")

	// Delete p1: both free explorations automatically fall back to 「默认」 without deleting dialogues.
	delRes := bob.mustOK(bob.do("DELETE", fmt.Sprintf("/api/exploration-projects/%d", p1ID), nil)).json()
	if int(delRes["moved"].(float64)) != 2 || int(delRes["defaultProjectId"].(float64)) != defID {
		t.Fatalf("delete project result = %+v, want moved=2 defaultProjectId=%d", delRes, defID)
	}
	for _, eid := range []int{expDefID, expP1ID} {
		d := detail(t, bob, eid)
		if int(d["projectId"].(float64)) != defID || d["projectName"] != course.DefaultProjectName {
			t.Fatalf("exploration %d did not fall back to default: %+v", eid, d)
		}
		if len(turnsOf(nodeOf(t, d, 0))) != 1 {
			t.Fatalf("exploration %d lost dialogue turns on project delete", eid)
		}
	}
}

func TestExplorationSidebarReadOnlyTreesAndProjectSearch(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(
		texts(goodAnswer), // course exploration
		texts("Raft 选举依靠随机超时避免活锁。"), // course follow-up turn (unique dialogue body keyword!)
		texts(goodAnswer), // paper exploration
		texts("自由探索回复：FlashAttention-3 利用异步张量核。"),
		texts("另一条不匹配的自由探索回复。"),
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	alice := a.user("alice")

	// 1. Course exploration + follow-up turn.
	courseID, _, courseExpID := pinnedExploration(t, bob)
	ask(t, bob, courseExpID, firstTurn(t, bob, courseExpID), "Raft 共识怎么避免活锁？")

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

	// 3. Free explorations in a custom project.
	proj := bob.mustOK(bob.do("POST", "/api/exploration-projects", map[string]any{"name": "GPU 算子"})).json()
	projID := int(proj["id"].(float64))
	// Paper explorations cannot be moved into free projects either.
	expectError(t, bob.do("PATCH", fmt.Sprintf("/api/explorations/%d", paperExpID), map[string]any{"projectId": projID}), http.StatusBadRequest, "cannot_move_exploration")
	e1, _ := postEvents(t, bob, "/api/explorations/free", map[string]any{
		"projectId": projID,
		"question": map[string]any{
			"text": "GPU 算子优化思路",
			"attachments": []map[string]any{
				{"kind": "selection", "text": "WarpSpecializationSnippet"},
			},
		},
	})
	var freeMatchID int
	for _, ev := range e1 {
		if ev.name == "exploration" {
			freeMatchID = int(ev.data["exploration"].(map[string]any)["id"].(float64))
		}
	}
	postEvents(t, bob, "/api/explorations/free", map[string]any{
		"projectId": projID,
		"question":  question("完全无关的话题"),
	})

	// Verify sidebar returns 3-level course tree, 2-level paper tree, and free projects.
	sb := bob.mustOK(bob.do("GET", "/api/explorations/sidebar", nil)).json()
	courses := sb["courses"].([]any)
	if len(courses) != 1 {
		t.Fatalf("sidebar courses = %v, want 1", courses)
	}
	cNode := courses[0].(map[string]any)
	lessons := cNode["lessons"].([]any)
	if int(cNode["courseId"].(float64)) != courseID || len(lessons) != 1 {
		t.Fatalf("course tree mismatch: %+v", cNode)
	}
	lessonKey := lessons[0].(map[string]any)["lessonKey"].(string)
	lessonExps := lessons[0].(map[string]any)["explorations"].([]any)
	if len(lessonExps) != 1 || int(lessonExps[0].(map[string]any)["id"].(float64)) != courseExpID {
		t.Fatalf("course lesson explorations mismatch: %+v", lessonExps)
	}

	papers := sb["papers"].([]any)
	if len(papers) != 1 || int(papers[0].(map[string]any)["paperId"].(float64)) != paperID {
		t.Fatalf("paper tree mismatch: %+v", papers)
	}
	paperExps := papers[0].(map[string]any)["explorations"].([]any)
	if len(paperExps) != 1 || int(paperExps[0].(map[string]any)["id"].(float64)) != paperExpID {
		t.Fatalf("paper explorations mismatch: %+v", paperExps)
	}

	// Verify free project homepage + dialogue-body search.
	freeAll := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/exploration-projects/free/%d", projID), nil)).json()
	if freeAll["title"] != "GPU 算子" || len(freeAll["explorations"].([]any)) != 2 {
		t.Fatalf("free project overview mismatch: %+v", freeAll)
	}
	freeSearch := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/exploration-projects/free/%d?q=%s", projID, url.QueryEscape("FlashAttention-3")), nil)).json()
	hits := freeSearch["explorations"].([]any)
	if len(hits) != 1 || int(hits[0].(map[string]any)["id"].(float64)) != freeMatchID {
		t.Fatalf("free project body search = %+v, want [%d]", hits, freeMatchID)
	}
	if !strings.Contains(hits[0].(map[string]any)["matchExcerpt"].(string), "FlashAttention-3") {
		t.Fatalf("expected matchExcerpt for dialogue body hit: %+v", hits[0])
	}
	// Title search, attachment-text search (with excerpt), and JSON key non-match regression.
	byTitle := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/exploration-projects/free/%d?q=%s", projID, url.QueryEscape("完全无关")), nil)).json()["explorations"].([]any)
	if len(byTitle) != 1 {
		t.Fatalf("free project title search = %+v, want 1", byTitle)
	}
	byAttachment := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/exploration-projects/free/%d?q=%s", projID, url.QueryEscape("WarpSpecializationSnippet")), nil)).json()["explorations"].([]any)
	if len(byAttachment) != 1 || int(byAttachment[0].(map[string]any)["id"].(float64)) != freeMatchID {
		t.Fatalf("free project attachment search = %+v, want [%d]", byAttachment, freeMatchID)
	}
	if !strings.Contains(byAttachment[0].(map[string]any)["matchExcerpt"].(string), "WarpSpecializationSnippet") {
		t.Fatalf("expected matchExcerpt for attachment hit: %+v", byAttachment[0])
	}
	for _, jsonKey := range []string{"attachments", "selection"} {
		falseHits := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/exploration-projects/free/%d?q=%s", projID, jsonKey), nil)).json()["explorations"].([]any)
		if len(falseHits) != 0 {
			t.Fatalf("search for JSON key %q falsely matched %d explorations", jsonKey, len(falseHits))
		}
	}

	// Verify course project homepage: dialogue-body search, question-text search, lesson filter + originHref.
	courseSearch := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/exploration-projects/course/%d?q=%s&lessonKey=%s", courseID, url.QueryEscape("随机超时"), url.QueryEscape(lessonKey)), nil)).json()
	if courseSearch["originHref"] != fmt.Sprintf("/courses/%d", courseID) {
		t.Fatalf("course originHref = %v", courseSearch["originHref"])
	}
	cHits := courseSearch["explorations"].([]any)
	if len(cHits) != 1 || int(cHits[0].(map[string]any)["id"].(float64)) != courseExpID {
		t.Fatalf("course project dialogue search = %+v", cHits)
	}
	courseByQuestion := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/exploration-projects/course/%d?q=%s", courseID, url.QueryEscape("怎么避免活锁")), nil)).json()["explorations"].([]any)
	if len(courseByQuestion) != 1 || int(courseByQuestion[0].(map[string]any)["id"].(float64)) != courseExpID {
		t.Fatalf("course project question search = %+v, want [%d]", courseByQuestion, courseExpID)
	}
	// Non-matching lesson filter returns 0 items while still keeping full lessons filter metadata.
	courseWrongLesson := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/exploration-projects/course/%d?lessonKey=nonexistent", courseID), nil)).json()
	if len(courseWrongLesson["explorations"].([]any)) != 0 || len(courseWrongLesson["lessons"].([]any)) != 1 {
		t.Fatalf("course wrong lesson filter = %+v", courseWrongLesson)
	}

	// Verify paper project homepage: quote search + originHref.
	paperSearch := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/exploration-projects/paper/%d?q=%s", paperID, url.QueryEscape("PaLM-540B")), nil)).json()
	if paperSearch["originHref"] != fmt.Sprintf("/papers/%d/read", paperID) {
		t.Fatalf("paper originHref = %v", paperSearch["originHref"])
	}
	if len(paperSearch["explorations"].([]any)) != 1 {
		t.Fatalf("paper quote search = %+v", paperSearch)
	}

	// Cross-user isolation: alice gets 404 on bob's project homepages.
	expectError(t, alice.do("GET", fmt.Sprintf("/api/exploration-projects/free/%d", projID), nil), http.StatusNotFound, "project_not_found")
	expectError(t, alice.do("GET", fmt.Sprintf("/api/exploration-projects/course/%d", courseID), nil), http.StatusNotFound, "project_not_found")
	expectError(t, alice.do("GET", fmt.Sprintf("/api/exploration-projects/paper/%d", paperID), nil), http.StatusNotFound, "project_not_found")
}

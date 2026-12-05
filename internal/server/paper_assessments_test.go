package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Bank5y/keine/internal/assistant"
)

func cardAssessment(t *testing.T, c *client, id any) map[string]any {
	t.Helper()
	return c.mustOK(c.do("GET", fmt.Sprintf("/api/papers/%v", id), nil)).json()["assessment"].(map[string]any)
}

// waitAssessment waits until the reader's card shows an assessment on the
// basis, and returns the card's assessment.
func waitAssessment(t *testing.T, c *client, id any, basis string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		a := cardAssessment(t, c, id)
		if cur, ok := a["current"].(map[string]any); ok && cur["basis"] == basis {
			return a
		}
		if time.Now().After(deadline) {
			t.Fatalf("assessment still %v, want one on the %s", a, basis)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func difficulties(t *testing.T, c *client, path string) map[string]float64 {
	t.Helper()
	out := map[string]float64{}
	for _, x := range c.mustOK(c.do("GET", path, nil)).list("papers") {
		p := x.(map[string]any)
		out[p["arxivId"].(string)] = p["difficulty"].(float64)
	}
	return out
}

// fives is an assessment that scores everything 5.
var fives = strings.ReplaceAll(threes, `"score": 3`, `"score": 5`)

func TestASharedPaperIsAssessedFromItsTextForEveryone(t *testing.T) {
	t.Parallel()
	m := newScriptedModel()
	a := aiApp(t, m)
	alice, bob := a.user("alice"), a.user("bob")
	p := addPaper(t, alice, "2210.03629")

	got := waitAssessment(t, bob, p["id"], "text")
	cur := got["current"].(map[string]any)
	if cur["overall"] != 3.0 || cur["mine"] != false || got["estimate"] != nil {
		t.Errorf("bob's: %v", got)
	}
	scores := cur["scores"].(map[string]any)
	for _, k := range append([]string{"overall"}, assistant.Dimensions...) {
		if s := scores[k].(map[string]any); s["score"] != 3.0 || s["reason"] == "" {
			t.Errorf("%s: %v", k, s)
		}
	}
	calls := m.assessCalls()
	last := calls[len(calls)-1]
	if !strings.Contains(last, "## 正文统计\n约 ") || !strings.Contains(last, "## 节目录\n- ") || !strings.Contains(last, "## 摘要\n") {
		t.Errorf("read: %.300s", last)
	}
	if d := difficulties(t, bob, "/api/papers"); d["2210.03629"] != 3 {
		t.Errorf("difficulty in the library: %v", d)
	}
	expectError(t, alice.do("POST", fmt.Sprintf("/api/papers/%v/assessment", p["id"]), nil), http.StatusConflict, "assessment_shared")
}

func TestAPersonalPaperIsAssessedFromAReadersCopyForThemAlone(t *testing.T) {
	t.Parallel()
	m := newScriptedModel()
	a := aiApp(t, m)
	alice, bob := a.user("alice"), a.user("bob")
	p := addPaper(t, alice, "hep-th/9711200")
	id := p["id"]

	// its preliminary assessment, from the abstract alone
	pre := waitAssessment(t, alice, id, "abstract")
	if pre["estimate"] != nil {
		t.Errorf("an estimate before alice's copy: %v", pre)
	}
	if calls := m.assessCalls(); len(calls) != 1 || strings.Contains(calls[0], "## 正文") {
		t.Errorf("read: %v", calls)
	}
	expectError(t, alice.do("POST", fmt.Sprintf("/api/papers/%v/assessment", id), nil), http.StatusNotFound, "no_paper_text")

	readyPaper(t, alice, "hep-th/9711200")
	if est := cardAssessment(t, alice, id)["estimate"].(map[string]any); est["credits"].(float64) <= 0 || est["own"] != false {
		t.Errorf("estimate: %v", est)
	}
	m.assess = func(assistant.Request) (string, error) { return fives, nil }
	mine := alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%v/assessment", id), nil)).json()["assessment"].(map[string]any)["current"].(map[string]any)
	if mine["basis"] != "text" || mine["mine"] != true || mine["stale"] != false || mine["overall"] != 5.0 {
		t.Errorf("alice's: %v", mine)
	}
	if d := difficulties(t, alice, "/api/my/papers"); d["hep-th/9711200"] != 5 {
		t.Errorf("alice's papers: %v", d)
	}

	// bob still sees the preliminary one
	if cur := cardAssessment(t, bob, id)["current"].(map[string]any); cur["basis"] != "abstract" || cur["mine"] != false || cur["overall"] != 3.0 {
		t.Errorf("bob's: %v", cur)
	}
	if d := difficulties(t, bob, "/api/papers"); d["hep-th/9711200"] != 3 {
		t.Errorf("bob's library: %v", d)
	}
}

func TestAnAssessmentThatDoesNotScoreIsNotKept(t *testing.T) {
	t.Parallel()
	m := newScriptedModel()
	m.assess = func(assistant.Request) (string, error) {
		return strings.Replace(threes, `"score": 3, "reason": "有推导"`, `"score": 7, "reason": "有推导"`, 1), nil
	}
	a := aiApp(t, m)
	alice := a.user("alice")
	id := readyPaper(t, alice, "hep-th/9711200")

	deadline := time.Now().Add(15 * time.Second)
	for len(m.assessCalls()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("not assessed")
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got := cardAssessment(t, alice, id); got["current"] != nil {
		t.Errorf("kept: %v", got)
	}
	r := alice.do("POST", fmt.Sprintf("/api/papers/%d/assessment", id), nil)
	if expectStatus(t, r, http.StatusBadGateway); r.json()["error"].(map[string]any)["code"] != "malformed_output" {
		t.Errorf("error: %v", r.json())
	}
	if len(m.assessCalls()) != 2 {
		t.Errorf("%d assessments, want the site's one try and alice's", len(m.assessCalls()))
	}
}

func TestSitePaperAssessmentForcesThinkingOff(t *testing.T) {
	t.Parallel()
	var seenThinking []bool
	m := newScriptedModel()
	m.assess = func(req assistant.Request) (string, error) {
		seenThinking = append(seenThinking, req.Thinking)
		return threes, nil
	}
	a := aiAppThinking(t, m, true)
	alice := a.user("alice")
	p := addPaper(t, alice, "2210.03629")
	_ = waitAssessment(t, alice, p["id"], "text")
	if len(seenThinking) == 0 {
		t.Fatal("expected site assessment call")
	}
	for i, th := range seenThinking {
		if th {
			t.Fatalf("site assessment call %d had Thinking=true, want false", i)
		}
	}
}

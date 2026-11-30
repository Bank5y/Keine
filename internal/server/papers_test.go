package server_test

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/Bank5y/keine/internal/paper"
	"github.com/Bank5y/keine/internal/server"
)

// fakeArxiv answers from the recorded arXivRaw records of internal/paper's
// testdata, and for ids given extra metadata; any other id is not on arXiv.
type fakeArxiv struct {
	extra map[string]paper.Meta
	calls *countedCalls
}

type countedCalls struct {
	mu sync.Mutex
	n  int
}

func (f fakeArxiv) Meta(_ context.Context, id string) (paper.Meta, error) {
	if f.calls != nil {
		f.calls.mu.Lock()
		f.calls.n++
		f.calls.mu.Unlock()
	}
	if m, ok := f.extra[id]; ok {
		return m, nil
	}
	name := map[string]string{"2210.03629": "raw-2210.03629.xml", "hep-th/9711200": "raw-hep-th-9711200.xml"}[id]
	if name == "" {
		return paper.Meta{}, paper.ErrNotOnArxiv
	}
	b, err := os.ReadFile("../paper/testdata/" + name)
	if err != nil {
		return paper.Meta{}, err
	}
	return paper.ParseRaw(b)
}

func withArxiv(src paper.Source) appOption {
	return func(o *server.Options) { o.Arxiv = src }
}

func addPaper(t *testing.T, c *client, input string) map[string]any {
	t.Helper()
	return c.mustOK(c.do("POST", "/api/papers", map[string]any{"input": input})).json()["paper"].(map[string]any)
}

func paperIDs(t *testing.T, c *client, path string) []string {
	t.Helper()
	var ids []string
	for _, x := range c.mustOK(c.do("GET", path, nil)).list("papers") {
		ids = append(ids, x.(map[string]any)["arxivId"].(string))
	}
	return ids
}

func TestAddingAPaperPutsItInTheLibraryOnce(t *testing.T) {
	t.Parallel()
	calls := &countedCalls{}
	a := newApp(t, withArxiv(fakeArxiv{calls: calls}))
	alice, bob := a.user("alice"), a.user("bob")

	r := alice.do("POST", "/api/papers", map[string]any{"input": "https://arxiv.org/abs/2210.03629v2"})
	expectStatus(t, r, http.StatusCreated)
	p := r.json()["paper"].(map[string]any)
	if p["arxivId"] != "2210.03629" || p["version"].(float64) != 3 || p["sharing"] != "shared" || p["licenceName"] != "CC BY 4.0" || p["mine"] != true {
		t.Fatalf("paper = %v", p)
	}
	if n := len(p["versions"].([]any)); n != 3 {
		t.Errorf("%d versions", n)
	}
	if c := p["categories"].([]any)[0].(map[string]any); c["code"] != "cs.CL" || c["name"] != "Computation and Language" {
		t.Errorf("category = %v", c)
	}

	r = bob.do("POST", "/api/papers", map[string]any{"input": "2210.03629"})
	expectStatus(t, r, http.StatusOK)
	if r.json()["paper"].(map[string]any)["id"] != p["id"] {
		t.Error("the same paper added twice became two")
	}
	if calls.n != 1 {
		t.Errorf("arXiv asked %d times", calls.n)
	}
	if ids := paperIDs(t, bob, "/api/papers"); len(ids) != 1 {
		t.Errorf("library = %v", ids)
	}
	if ids := paperIDs(t, bob, "/api/my/papers"); len(ids) != 1 {
		t.Errorf("bob's papers = %v", ids)
	}
}

func TestAddingWhatIsNotAPaperFails(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	alice := a.user("alice")

	expectError(t, alice.do("POST", "/api/papers", map[string]any{"input": "ReAct"}), http.StatusBadRequest, "bad_arxiv_id")
	expectError(t, alice.do("POST", "/api/papers", map[string]any{"input": "2210.99999"}), http.StatusNotFound, "not_on_arxiv")
	if ids := paperIDs(t, alice, "/api/papers"); len(ids) != 0 {
		t.Errorf("library = %v", ids)
	}
}

func TestPaperWithoutALicenceIsPersonal(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	alice := a.user("alice")

	p := addPaper(t, alice, "hep-th/9711200v3")
	if p["sharing"] != "personal" || p["doi"] != "10.1023/A:1026654312961" || p["licenceName"] != "arXiv 默认许可" {
		t.Errorf("paper = %v", p)
	}
}

func TestLibrarySearchFilterAndSort(t *testing.T) {
	t.Parallel()
	a := newApp(t, withArxiv(fakeArxiv{}))
	alice, bob := a.user("alice"), a.user("bob")
	addPaper(t, alice, "hep-th/9711200")
	addPaper(t, alice, "2210.03629")

	if ids := paperIDs(t, bob, "/api/papers"); fmt.Sprint(ids) != "[2210.03629 hep-th/9711200]" {
		t.Errorf("newest added first: %v", ids)
	}
	if ids := paperIDs(t, bob, "/api/papers?sort=submitted"); fmt.Sprint(ids) != "[2210.03629 hep-th/9711200]" {
		t.Errorf("newest submitted first: %v", ids)
	}
	for q, want := range map[string]string{"maldacena": "[hep-th/9711200]", "interleaved": "[2210.03629]", "react": "[2210.03629]", "100%": "[]"} {
		if ids := paperIDs(t, bob, "/api/papers?q="+url.QueryEscape(q)); fmt.Sprint(ids) != want {
			t.Errorf("q=%s: %v", q, ids)
		}
	}
	if ids := paperIDs(t, bob, "/api/papers?category=hep-th"); fmt.Sprint(ids) != "[hep-th/9711200]" {
		t.Errorf("category: %v", ids)
	}
	if ids := paperIDs(t, bob, "/api/my/papers"); len(ids) != 0 {
		t.Errorf("bob added none: %v", ids)
	}
	cats := bob.mustOK(bob.do("GET", "/api/papers", nil)).list("categories")
	if len(cats) != 2 {
		t.Errorf("categories = %v", cats)
	}
	id := addPaper(t, alice, "2210.03629")["id"].(float64)
	if p := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/papers/%d", int(id)), nil)).json()["paper"].(map[string]any); p["mine"] != false {
		t.Errorf("bob's view: %v", p)
	}
	expectError(t, bob.do("GET", "/api/papers/999", nil), http.StatusNotFound, "paper_not_found")
}

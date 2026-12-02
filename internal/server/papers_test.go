package server_test

import (
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Bank5y/keine/internal/paper"
	"github.com/Bank5y/keine/internal/server"
)

// fakeArxiv answers from the recorded arXivRaw records and HTML pages of
// internal/paper's testdata, and for ids given extra metadata; any other
// id is not on arXiv. ReAct has arXiv's HTML, Maldacena's paper only
// ar5iv's. htmlErrs, when set, fail the next HTML fetches of an id.
type fakeArxiv struct {
	extra    map[string]paper.Meta
	calls    *countedCalls
	htmlErrs *htmlErrs
}

type htmlErrs struct {
	mu   sync.Mutex
	errs map[string][]error
}

func (f fakeArxiv) HTML(_ context.Context, id string, version int) (paper.Page, error) {
	if f.htmlErrs != nil {
		f.htmlErrs.mu.Lock()
		errs := f.htmlErrs.errs[id]
		if len(errs) > 0 {
			f.htmlErrs.errs[id] = errs[1:]
		}
		f.htmlErrs.mu.Unlock()
		if len(errs) > 0 {
			return paper.Page{}, errs[0]
		}
	}
	var name, base, from string
	switch id {
	case "2210.03629":
		name, base, from = "react-v3", fmt.Sprintf("https://arxiv.org/html/%sv%d", id, version), "arxiv"
	case "hep-th/9711200", "2401.00002":
		name, base, from = "ar5iv-hep-th-9711200", "https://ar5iv.labs.arxiv.org/html/"+id, "ar5iv"
	default:
		return paper.Page{}, paper.ErrNoHTML
	}
	f2, err := os.Open("../paper/testdata/html/" + name + ".html.gz")
	if err != nil {
		return paper.Page{}, err
	}
	defer f2.Close()
	gz, err := gzip.NewReader(f2)
	if err != nil {
		return paper.Page{}, err
	}
	body, err := io.ReadAll(gz)
	return paper.Page{Body: body, Base: base, From: from}, err
}

func (fakeArxiv) Asset(_ context.Context, url string) ([]byte, error) {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg"><!-- ` + url + ` --></svg>`), nil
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
	for path, want := range map[string]string{
		"/api/papers?limit=1":                 "[2210.03629] 2",
		"/api/papers?limit=1&offset=1":        "[hep-th/9711200] 2",
		"/api/papers?limit=1&offset=2":        "[] 2",
		"/api/papers?limit=1&category=hep-th": "[hep-th/9711200] 1",
	} {
		r := bob.mustOK(bob.do("GET", path, nil))
		if got := fmt.Sprint(paperIDs(t, bob, path), " ", r.json()["total"]); got != want {
			t.Errorf("%s: %s, want %s", path, got, want)
		}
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

// waitText waits until the reader's text of the paper is in one of the
// states, and returns its status.
func waitText(t *testing.T, c *client, id float64, states ...string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		text := c.mustOK(c.do("GET", fmt.Sprintf("/api/papers/%d", int(id)), nil)).json()["text"].(map[string]any)
		for _, s := range states {
			if text["state"] == s {
				return text
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("text still %v, want %v", text, states)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestSharedTextComesInWhenAPaperIsAdded(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	alice, bob := a.user("alice"), a.user("bob")
	id := addPaper(t, alice, "2210.03629")["id"].(float64)

	st := waitText(t, bob, id, "ready")
	if st["source"] != "arxiv" || st["version"].(float64) != 3 || st["personal"] != false {
		t.Errorf("status = %v", st)
	}
	text := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/papers/%d/text", int(id)), nil)).json()["text"].(map[string]any)
	outline := text["outline"].([]any)
	if first := outline[1].(map[string]any); first["id"] != "S1" || first["title"] != "Introduction" {
		t.Errorf("outline[1] = %v", first)
	}
	html := text["html"].(string)
	src := fmt.Sprintf("/api/papers/%d/texts/%d/files/img1.svg", int(id), int(text["id"].(float64)))
	if !strings.Contains(html, `src="`+src+`"`) || !strings.Contains(html, `data-s="S1.p1.1.s1"`) {
		t.Error("the text has no stored image or no marked sentence")
	}
	r := bob.do("GET", src, nil)
	expectStatus(t, r, http.StatusOK)
	if !strings.Contains(string(r.body), "teaser-new.svg") || !strings.Contains(r.header.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("image: %q %v", r.body, r.header)
	}
	expectError(t, bob.do("GET", fmt.Sprintf("/api/papers/%d/texts/%d/files/..%%2Fx", int(id), int(text["id"].(float64))), nil), http.StatusNotFound, "no_paper_text")
}

func TestPersonalCopyIsOnlyItsReaders(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	alice, bob := a.user("alice"), a.user("bob")
	id := addPaper(t, alice, "hep-th/9711200")["id"].(float64)
	path := fmt.Sprintf("/api/papers/%d/text", int(id))

	if st := waitText(t, alice, id, "absent"); st["personal"] != true {
		t.Errorf("status = %v", st)
	}
	expectError(t, alice.do("GET", path, nil), http.StatusNotFound, "no_paper_text")
	alice.mustOK(alice.do("POST", path, nil))
	if st := waitText(t, alice, id, "ready"); st["source"] != "ar5iv" || st["version"] != nil {
		t.Errorf("alice's copy = %v", st)
	}
	alice.mustOK(alice.do("GET", path, nil))

	waitText(t, bob, id, "absent")
	expectError(t, bob.do("GET", path, nil), http.StatusNotFound, "no_paper_text")
	bob.mustOK(bob.do("POST", path, nil))
	waitText(t, bob, id, "ready")
	aliceText := alice.mustOK(alice.do("GET", path, nil)).json()["text"].(map[string]any)["id"]
	bobText := bob.mustOK(bob.do("GET", path, nil)).json()["text"].(map[string]any)["id"]
	if aliceText == bobText {
		t.Error("bob reads alice's copy")
	}
}

func TestFailedTextIsFetchedAgainAndMissingHTMLIsNone(t *testing.T) {
	t.Parallel()
	cc := paper.Meta{Title: "T", Licence: "http://creativecommons.org/licenses/by/4.0/", Versions: []paper.Version{{N: 1}}}
	errs := &htmlErrs{errs: map[string][]error{"2401.00002": {fmt.Errorf("%w: busy", paper.ErrUnavailable)}}}
	a := newApp(t, withArxiv(fakeArxiv{extra: map[string]paper.Meta{"2401.00001": cc, "2401.00002": cc}, htmlErrs: errs}))
	alice := a.user("alice")

	none := addPaper(t, alice, "2401.00001")["id"].(float64)
	waitText(t, alice, none, "none")

	flaky := addPaper(t, alice, "2401.00002")["id"].(float64)
	if st := waitText(t, alice, flaky, "failed"); st["error"] != "暂时连不上 arXiv" {
		t.Errorf("failed = %v", st)
	}
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/text", int(flaky)), nil))
	waitText(t, alice, flaky, "ready")
}

func TestReadingPositionAndReadMark(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	alice, bob := a.user("alice"), a.user("bob")
	id := int(addPaper(t, alice, "2210.03629")["id"].(float64))
	path := fmt.Sprintf("/api/papers/%d", id)

	expectStatus(t, bob.do("PUT", path+"/reading", map[string]any{"position": "S3.SS1.p2.1.s4"}), http.StatusNoContent)
	p := bob.mustOK(bob.do("GET", path, nil)).json()["paper"].(map[string]any)
	if r := p["reading"].(map[string]any); r["position"] != "S3.SS1.p2.1.s4" || r["read"] != false || p["mine"] != false {
		t.Errorf("after reading: %v", p)
	}
	if ids := paperIDs(t, bob, "/api/my/papers"); len(ids) != 0 {
		t.Errorf("opening a paper does not make it bob's: %v", ids)
	}
	expectStatus(t, bob.do("PUT", path+"/reading", map[string]any{"read": true}), http.StatusNoContent)
	p = bob.mustOK(bob.do("GET", path, nil)).json()["paper"].(map[string]any)
	if r := p["reading"].(map[string]any); r["read"] != true || r["position"] != "S3.SS1.p2.1.s4" || p["mine"] != true {
		t.Errorf("after marking read: %v", p)
	}
	if ids := paperIDs(t, bob, "/api/my/papers"); len(ids) != 1 {
		t.Errorf("a paper bob read is his: %v", ids)
	}
	expectStatus(t, bob.do("PUT", path+"/reading", map[string]any{"read": false}), http.StatusNoContent)
	if r := bob.mustOK(bob.do("GET", path, nil)).json()["paper"].(map[string]any)["reading"].(map[string]any); r["read"] != false {
		t.Errorf("unmarked: %v", r)
	}
	if r := alice.mustOK(alice.do("GET", path, nil)).json()["paper"].(map[string]any)["reading"].(map[string]any); r["position"] != "" {
		t.Errorf("alice's reading: %v", r)
	}
	expectError(t, bob.do("PUT", "/api/papers/999/reading", map[string]any{"read": true}), http.StatusNotFound, "paper_not_found")
}

func TestAnnotationsOnAPaper(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	alice, bob := a.user("alice"), a.user("bob")
	id := int(addPaper(t, alice, "2210.03629")["id"].(float64))
	waitText(t, alice, float64(id), "ready")
	base := fmt.Sprintf("/api/papers/%d", id)
	html := alice.mustOK(alice.do("GET", base+"/text", nil)).json()["text"].(map[string]any)["html"].(string)
	text := paper.TextOf(html)
	// a quote across a formula keeps the formula as its TeX
	at := strings.Index(text, "receives an observation $")
	if at < 0 {
		t.Fatal("no formula in the text")
	}
	quote := text[at : at+60]
	made := alice.do("POST", base+"/annotations", map[string]any{"style": "highlight", "color": "yellow", "quote": quote, "prefix": text[at-20 : at], "suffix": text[at+60 : at+80]})
	expectStatus(t, made, http.StatusCreated)
	ann := made.json()
	if ann["range"] == nil {
		t.Fatalf("annotation not located: %v", ann)
	}
	alice.mustOK(alice.do("POST", base+"/annotations", map[string]any{"style": "underline", "quote": "Consider the example of cooking up a dish in the kitchen."}))
	expectError(t, alice.do("POST", base+"/annotations", map[string]any{"style": "underline", "quote": "not in the paper at all"}), http.StatusUnprocessableEntity, "quote_not_found")

	list := alice.mustOK(alice.do("GET", base+"/annotations", nil)).list("annotations")
	if len(list) != 2 || list[1].(map[string]any)["range"] == nil {
		t.Fatalf("alice's annotations: %v", list)
	}
	if l := bob.mustOK(bob.do("GET", base+"/annotations", nil)).list("annotations"); len(l) != 0 {
		t.Errorf("bob sees alice's annotations: %v", l)
	}

	aid := int(ann["id"].(float64))
	alice.mustOK(alice.do("PUT", fmt.Sprintf("/api/annotations/%d/note", aid), map[string]any{"note": "o_t 是观察"}))
	nb := alice.mustOK(alice.do("GET", "/api/my/annotations", nil)).json()
	papers := nb["papers"].([]any)
	if len(papers) != 1 || papers[0].(map[string]any)["count"].(float64) != 2 {
		t.Errorf("notebook papers: %v", papers)
	}
	entry := nb["annotations"].([]any)[1].(map[string]any)
	if entry["paper"].(map[string]any)["title"] != "ReAct: Synergizing Reasoning and Acting in Language Models" || entry["course"] != nil || entry["note"] != "o_t 是观察" {
		t.Errorf("notebook entry: %v", entry)
	}
	for q, want := range map[string]int{"kind=paper": 2, "kind=course": 0, fmt.Sprintf("paper=%d", id): 2, "noted=1": 1} {
		if n := len(alice.mustOK(alice.do("GET", "/api/my/annotations?"+q, nil)).list("annotations")); n != want {
			t.Errorf("%s: %d entries, want %d", q, n, want)
		}
	}
	expectStatus(t, alice.do("DELETE", fmt.Sprintf("/api/annotations/%d", aid), nil), http.StatusNoContent)
	if l := alice.mustOK(alice.do("GET", base+"/annotations", nil)).list("annotations"); len(l) != 1 {
		t.Errorf("after deleting: %v", l)
	}

	personal := int(addPaper(t, alice, "hep-th/9711200")["id"].(float64))
	expectError(t, alice.do("GET", fmt.Sprintf("/api/papers/%d/annotations", personal), nil), http.StatusNotFound, "no_paper_text")
}

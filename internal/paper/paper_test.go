package paper

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"
	"time"
)

func TestParseID(t *testing.T) {
	ok := map[string]string{
		"2210.03629":                         "2210.03629",
		" 2210.03629v3 ":                     "2210.03629",
		"arXiv:2210.03629":                   "2210.03629",
		"ARXIV:2210.03629v1":                 "2210.03629",
		"1501.0001":                          "1501.0001",
		"hep-th/9711200":                     "hep-th/9711200",
		"hep-th/9711200v2":                   "hep-th/9711200",
		"math.AG/0601001":                    "math.AG/0601001",
		"cond-mat/0001001":                   "cond-mat/0001001",
		"https://arxiv.org/abs/2210.03629v3": "2210.03629",
		"https://arxiv.org/abs/2210.03629?context=cs":  "2210.03629",
		"http://www.arxiv.org/abs/hep-th/9711200":      "hep-th/9711200",
		"arxiv.org/abs/2210.03629":                     "2210.03629",
		"https://arxiv.org/pdf/2210.03629v3":           "2210.03629",
		"https://arxiv.org/pdf/2210.03629.pdf":         "2210.03629",
		"https://arxiv.org/pdf/hep-th/9711200v3.pdf":   "hep-th/9711200",
		"https://arxiv.org/html/2210.03629v3":          "2210.03629",
		"https://arxiv.org/html/2210.03629v3/":         "2210.03629",
		"https://ar5iv.labs.arxiv.org/html/2210.03629": "2210.03629",
		"https://export.arxiv.org/abs/2210.03629":      "2210.03629",
	}
	for in, want := range ok {
		got, err := ParseID(in)
		if err != nil || got != want {
			t.Errorf("ParseID(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "2210", "2210.036", "22100.03629", "ReAct", "https://example.com/abs/2210.03629",
		"https://arxiv.org/list/cs.CL/recent", "https://arxiv.org/abs/", "hep-th/97112", "2210.03629v", "../2210.03629"} {
		if got, err := ParseID(in); !errors.Is(err, ErrBadID) {
			t.Errorf("ParseID(%q) = %q, %v; want ErrBadID", in, got, err)
		}
	}
}

func TestSharingOf(t *testing.T) {
	cases := map[string]Sharing{
		"http://creativecommons.org/licenses/by/4.0/":         SharedAll,
		"http://creativecommons.org/licenses/by-sa/4.0/":      SharedAll,
		"http://creativecommons.org/licenses/by-nc-sa/4.0/":   SharedAll,
		"http://creativecommons.org/licenses/by-nc/4.0/":      SharedAll,
		"http://creativecommons.org/licenses/by/3.0/":         SharedAll,
		"http://creativecommons.org/publicdomain/zero/1.0/":   SharedAll,
		"http://creativecommons.org/licenses/by-nd/4.0/":      SharedBody,
		"http://creativecommons.org/licenses/by-nc-nd/4.0/":   SharedBody,
		"http://arxiv.org/licenses/nonexclusive-distrib/1.0/": Personal,
		"http://arxiv.org/licenses/assumed-1991-2003/":        Personal,
		"":                                 Personal,
		"https://example.com/some-licence": Personal,
	}
	for url, want := range cases {
		if got := SharingOf(url); got != want {
			t.Errorf("SharingOf(%q) = %s; want %s", url, got, want)
		}
	}
	names := map[string]string{
		"http://creativecommons.org/licenses/by/4.0/":         "CC BY 4.0",
		"http://creativecommons.org/licenses/by-nc-nd/4.0/":   "CC BY-NC-ND 4.0",
		"http://creativecommons.org/publicdomain/zero/1.0/":   "CC0 1.0",
		"http://arxiv.org/licenses/nonexclusive-distrib/1.0/": "arXiv 非独占分发许可",
		"": "arXiv 默认许可",
	}
	for url, want := range names {
		if got := LicenceName(url); got != want {
			t.Errorf("LicenceName(%q) = %q; want %q", url, got, want)
		}
	}
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseRaw(t *testing.T) {
	m, err := ParseRaw(readFixture(t, "raw-2210.03629.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "2210.03629" || m.Title != "ReAct: Synergizing Reasoning and Acting in Language Models" {
		t.Errorf("id/title = %q / %q", m.ID, m.Title)
	}
	wantAuthors := []string{"Shunyu Yao", "Jeffrey Zhao", "Dian Yu", "Nan Du", "Izhak Shafran", "Karthik Narasimhan", "Yuan Cao"}
	if !reflect.DeepEqual(m.Authors, wantAuthors) {
		t.Errorf("authors = %q", m.Authors)
	}
	if !reflect.DeepEqual(m.Categories, []string{"cs.CL", "cs.AI", "cs.LG"}) {
		t.Errorf("categories = %q", m.Categories)
	}
	if m.Licence != "http://creativecommons.org/licenses/by/4.0/" || SharingOf(m.Licence) != SharedAll {
		t.Errorf("licence = %q", m.Licence)
	}
	if len(m.Versions) != 3 || m.Latest().N != 3 || m.Latest().Size != "1255kb" {
		t.Errorf("versions = %+v", m.Versions)
	}
	if want := time.Date(2022, 10, 6, 1, 0, 32, 0, time.UTC); !m.Submitted().Equal(want) {
		t.Errorf("submitted = %v", m.Submitted())
	}
	if m.Withdrawn || m.Abstract == "" || m.Comments == "" {
		t.Errorf("withdrawn %v, abstract %q, comments %q", m.Withdrawn, m.Abstract, m.Comments)
	}

	old, err := ParseRaw(readFixture(t, "raw-hep-th-9711200.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if old.JournalRef != "Adv.Theor.Math.Phys.2:231-252,1998" || old.DOI != "10.1023/A:1026654312961" || old.ReportNo != "HUTP-98/A097" {
		t.Errorf("old: %+v", old)
	}
	if old.Licence != "" || SharingOf(old.Licence) != Personal || !reflect.DeepEqual(old.Authors, []string{"Juan M. Maldacena"}) {
		t.Errorf("old licence %q, authors %q", old.Licence, old.Authors)
	}
	if old.Abstract[0] == ' ' {
		t.Errorf("abstract keeps its leading space: %q", old.Abstract[:10])
	}

	if _, err := ParseRaw(readFixture(t, "raw-missing.xml")); !errors.Is(err, ErrNotOnArxiv) {
		t.Errorf("missing: %v", err)
	}
	if _, err := ParseRaw([]byte("<html>busy</html")); !errors.Is(err, ErrUnavailable) {
		t.Errorf("garbage: %v", err)
	}
}

func TestSplitAuthors(t *testing.T) {
	cases := map[string][]string{
		"A, B and C":                         {"A", "B", "C"},
		"A and B":                            {"A", "B"},
		"A (MIT, CSAIL), B (Stanford) and C": {"A (MIT, CSAIL)", "B (Stanford)", "C"},
		"A":                                  {"A"},
		"A, B, and C":                        {"A", "B", "C"},
	}
	for in, want := range cases {
		if got := splitAuthors(in); !reflect.DeepEqual(got, want) {
			t.Errorf("splitAuthors(%q) = %q; want %q", in, got, want)
		}
	}
	if m := (Meta{Comments: "This paper has been withdrawn by the author"}); !withdrawn.MatchString(m.Comments) {
		t.Error("withdrawal not seen")
	}
}

func TestGateSpacesRequests(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var starts []time.Time
	g := &Gate{Every: 3 * time.Second, Now: func() time.Time { return now },
		Sleep: func(_ context.Context, d time.Duration) error { now = now.Add(d); return nil }}
	for i := 0; i < 3; i++ {
		_ = g.Do(context.Background(), func() error {
			starts = append(starts, now)
			now = now.Add(500 * time.Millisecond) // the request takes a while
			return nil
		})
	}
	now = now.Add(10 * time.Second) // a quiet spell: no wait after it
	_ = g.Do(context.Background(), func() error { starts = append(starts, now); return nil })
	for i := 1; i < len(starts); i++ {
		if gap := starts[i].Sub(starts[i-1]); gap < 3*time.Second {
			t.Errorf("requests %d and %d %v apart", i-1, i, gap)
		}
	}
	if gap := starts[3].Sub(starts[2]); gap != 10*time.Second+500*time.Millisecond {
		t.Errorf("waited after a quiet spell: %v", gap)
	}
}

func TestArxivFallsBackToAr5iv(t *testing.T) {
	doc := `<html><body><article class="ltx_document">x</article></body></html>`
	mux := http.NewServeMux()
	mux.HandleFunc("/html/2210.03629v3", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, doc) })
	mux.HandleFunc("/html/2207.02345v1", func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) })
	mux.HandleFunc("/ar5iv/html/2207.02345", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, doc) })
	mux.HandleFunc("/html/1501.06789v1", func(w http.ResponseWriter, _ *http.Request) { http.NotFound(w, nil) })
	// ar5iv sends a paper it has no HTML for back to the abstract
	mux.HandleFunc("/ar5iv/html/1501.06789", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/abs/1501.06789", http.StatusTemporaryRedirect)
	})
	mux.HandleFunc("/abs/1501.06789", func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "<html>abstract</html>") })
	mux.HandleFunc("/html/2401.00001v1", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	a := NewArxiv()
	a.Gate.Every = 0
	a.Mirror(srv.URL)

	p, err := a.HTML(context.Background(), "2210.03629", 3)
	if err != nil || p.From != "arxiv" || p.Base != srv.URL+"/html/2210.03629v3" {
		t.Errorf("arxiv: %+v %v", p, err)
	}
	p, err = a.HTML(context.Background(), "2207.02345", 1)
	if err != nil || p.From != "ar5iv" || p.Base != srv.URL+"/ar5iv/html/2207.02345" {
		t.Errorf("ar5iv: %+v %v", p, err)
	}
	if _, err = a.HTML(context.Background(), "1501.06789", 1); !errors.Is(err, ErrNoHTML) {
		t.Errorf("neither: %v", err)
	}
	if _, err = a.HTML(context.Background(), "2401.00001", 1); !errors.Is(err, ErrUnavailable) {
		t.Errorf("busy: %v", err)
	}
}

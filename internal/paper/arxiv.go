package paper

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrNotOnArxiv is an identifier arXiv has no paper for.
var ErrNotOnArxiv = errors.New("no such paper on arXiv")

// ErrUnavailable is arXiv not answering as it should.
var ErrUnavailable = errors.New("arXiv is unavailable")

// Meta is what arXiv says of a paper: its arXivRaw record from OAI-PMH,
// which alone carries the licence and every version.
type Meta struct {
	ID         string
	Title      string
	Authors    []string
	Abstract   string
	Categories []string
	Comments   string
	JournalRef string
	DOI        string
	ReportNo   string
	// Licence is the licence's URL; empty for papers from before arXiv
	// recorded one.
	Licence   string
	Versions  []Version
	Withdrawn bool
}

// Version is one version of a paper as submitted.
type Version struct {
	N    int       `json:"n"`
	Date time.Time `json:"date"`
	Size string    `json:"size"`
}

// Latest is the newest version, the one Keine keeps.
func (m Meta) Latest() Version {
	var v Version
	for _, x := range m.Versions {
		if x.N > v.N {
			v = x
		}
	}
	return v
}

// Submitted is when the first version came.
func (m Meta) Submitted() time.Time {
	for _, x := range m.Versions {
		if x.N == 1 {
			return x.Date
		}
	}
	if len(m.Versions) > 0 {
		return m.Versions[0].Date
	}
	return time.Time{}
}

// ErrNoHTML is a paper arXiv has no HTML for, nor ar5iv.
var ErrNoHTML = errors.New("no HTML for the paper")

// Page is a paper's HTML as fetched, and where from: Base is its address,
// which the addresses of its images are relative to.
type Page struct {
	Body []byte
	Base string
	// From is "arxiv" (its own HTML, of the version asked for) or
	// "ar5iv" (the fallback: one version, which one unknown).
	From string
}

// Source tells what arXiv says of a paper and fetches its HTML.
type Source interface {
	Meta(ctx context.Context, id string) (Meta, error)
	// HTML fetches the version's HTML from arXiv, or else from ar5iv.
	HTML(ctx context.Context, id string, version int) (Page, error)
	// Asset fetches an image of a page.
	Asset(ctx context.Context, url string) ([]byte, error)
}

type oaiResponse struct {
	Error *struct {
		Code string `xml:"code,attr"`
		Text string `xml:",chardata"`
	} `xml:"error"`
	Raw *struct {
		ID       string `xml:"id"`
		Versions []struct {
			N    string `xml:"version,attr"`
			Date string `xml:"date"`
			Size string `xml:"size"`
		} `xml:"version"`
		Title      string `xml:"title"`
		Authors    string `xml:"authors"`
		Categories string `xml:"categories"`
		Comments   string `xml:"comments"`
		ReportNo   string `xml:"report-no"`
		JournalRef string `xml:"journal-ref"`
		DOI        string `xml:"doi"`
		License    string `xml:"license"`
		Abstract   string `xml:"abstract"`
	} `xml:"GetRecord>record>metadata>arXivRaw"`
}

var (
	spaces    = regexp.MustCompile(`\s+`)
	withdrawn = regexp.MustCompile(`(?i)\b(has been |was )?withdrawn\b`)
)

// ParseRaw reads an OAI-PMH GetRecord response in the arXivRaw format.
func ParseRaw(data []byte) (Meta, error) {
	var r oaiResponse
	if err := xml.Unmarshal(data, &r); err != nil {
		return Meta{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if r.Error != nil {
		if r.Error.Code == "idDoesNotExist" {
			return Meta{}, ErrNotOnArxiv
		}
		return Meta{}, fmt.Errorf("%w: %s: %s", ErrUnavailable, r.Error.Code, strings.TrimSpace(r.Error.Text))
	}
	raw := r.Raw
	if raw == nil {
		return Meta{}, fmt.Errorf("%w: no arXivRaw record", ErrUnavailable)
	}
	m := Meta{
		ID:         strings.TrimSpace(raw.ID),
		Title:      flat(raw.Title),
		Authors:    splitAuthors(flat(raw.Authors)),
		Abstract:   flat(raw.Abstract),
		Categories: strings.Fields(raw.Categories),
		Comments:   flat(raw.Comments),
		JournalRef: flat(raw.JournalRef),
		DOI:        flat(raw.DOI),
		ReportNo:   flat(raw.ReportNo),
		Licence:    strings.TrimSpace(raw.License),
	}
	for _, v := range raw.Versions {
		n, err := strconv.Atoi(strings.TrimPrefix(v.N, "v"))
		if err != nil {
			continue
		}
		d, _ := time.Parse(time.RFC1123, strings.TrimSpace(v.Date))
		m.Versions = append(m.Versions, Version{N: n, Date: d.UTC(), Size: strings.TrimSpace(v.Size)})
	}
	m.Withdrawn = withdrawn.MatchString(m.Comments)
	return m, nil
}

func flat(s string) string { return strings.TrimSpace(spaces.ReplaceAllString(s, " ")) }

// splitAuthors splits arXiv's author line, "A, B and C", keeping an
// affiliation in parentheses with its author.
func splitAuthors(s string) []string {
	var out []string
	depth, start := 0, 0
	push := func(end int) {
		if a := strings.TrimSpace(s[start:end]); a != "" {
			out = append(out, a)
		}
	}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case c == '(':
			depth++
		case c == ')':
			if depth > 0 {
				depth--
			}
		case depth == 0 && c == ',':
			push(i)
			start = i + 1
		case depth == 0 && strings.HasPrefix(s[i:], " and "):
			push(i)
			start = i + 5
			i += 4
		}
	}
	push(len(s))
	return out
}

// Gate keeps every request to arXiv on one connection, one at a time, at
// least Every apart (arXiv's terms of use: one request every three
// seconds, on a single connection, across all of a site's machines).
type Gate struct {
	Every time.Duration
	// Now and Sleep tell and wait out the time; tests put a fake clock
	// here.
	Now   func() time.Time
	Sleep func(ctx context.Context, d time.Duration) error

	mu   sync.Mutex
	last time.Time
}

// NewGate is a gate at arXiv's pace on the system clock.
func NewGate() *Gate {
	return &Gate{Every: 3 * time.Second, Now: time.Now, Sleep: sleep}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Do runs f once the previous request is far enough behind; no other
// request runs until f returns.
func (g *Gate) Do(ctx context.Context, f func() error) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.last.IsZero() {
		if wait := g.last.Add(g.Every).Sub(g.Now()); wait > 0 {
			if err := g.Sleep(ctx, wait); err != nil {
				return err
			}
		}
	}
	g.last = g.Now()
	return f()
}

// Arxiv reads papers from arXiv (metadata from its OAI-PMH service, HTML
// from arxiv.org, or else ar5iv), every request through Gate.
type Arxiv struct {
	HTTP *http.Client
	// OAI is the OAI-PMH endpoint (default https://oaipmh.arxiv.org/oai).
	OAI string
	// HTMLBase and Ar5ivBase are where papers' HTML is, the identifier
	// (and version) appended.
	HTMLBase, Ar5ivBase string
	Gate                *Gate
}

// NewArxiv is a client of the real arXiv at its pace.
func NewArxiv() *Arxiv {
	return &Arxiv{HTTP: &http.Client{Timeout: 60 * time.Second}, OAI: "https://oaipmh.arxiv.org/oai",
		HTMLBase: "https://arxiv.org/html/", Ar5ivBase: "https://ar5iv.labs.arxiv.org/html/", Gate: NewGate()}
}

// Mirror points every service of a at one stand-in (a demo's).
func (a *Arxiv) Mirror(base string) {
	a.OAI, a.HTMLBase, a.Ar5ivBase = base+"/oai", base+"/html/", base+"/ar5iv/html/"
}

// userAgent names Keine generically, as no contact detail of a deployment
// is Keine's to hand out.
const userAgent = "Keine (self-hosted reading site)"

// Get fetches url through the gate.
func (a *Arxiv) Get(ctx context.Context, rawURL string) ([]byte, int, error) {
	body, status, _, err := a.get(ctx, rawURL)
	return body, status, err
}

// get fetches url through the gate, following redirects, and tells where
// it ended up.
func (a *Arxiv) get(ctx context.Context, rawURL string) ([]byte, int, string, error) {
	var body []byte
	var status int
	var final string
	err := a.Gate.Do(ctx, func() error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", userAgent)
		res, err := a.HTTP.Do(req)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		defer res.Body.Close()
		status, final = res.StatusCode, res.Request.URL.String()
		body, err = io.ReadAll(io.LimitReader(res.Body, 64<<20))
		return err
	})
	return body, status, final, err
}

func (a *Arxiv) HTML(ctx context.Context, id string, version int) (Page, error) {
	at := a.HTMLBase + id + "v" + strconv.Itoa(version)
	body, status, _, err := a.get(ctx, at)
	switch {
	case err != nil:
		return Page{}, err
	case status == http.StatusOK && bytes.Contains(body, []byte("ltx_document")):
		return Page{Body: body, Base: at, From: "arxiv"}, nil
	case status != http.StatusOK && status != http.StatusNotFound:
		return Page{}, fmt.Errorf("%w: arXiv HTML status %d", ErrUnavailable, status)
	}
	// ar5iv sends a paper it has no HTML for back to arXiv's abstract
	at = a.Ar5ivBase + id
	body, status, final, err := a.get(ctx, at)
	switch {
	case err != nil:
		return Page{}, err
	case status == http.StatusOK && strings.HasPrefix(final, a.Ar5ivBase) && bytes.Contains(body, []byte("ltx_document")):
		return Page{Body: body, Base: final, From: "ar5iv"}, nil
	case status == http.StatusOK || status == http.StatusNotFound:
		return Page{}, ErrNoHTML
	}
	return Page{}, fmt.Errorf("%w: ar5iv status %d", ErrUnavailable, status)
}

func (a *Arxiv) Asset(ctx context.Context, rawURL string) ([]byte, error) {
	body, status, err := a.Get(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("%w: image status %d", ErrUnavailable, status)
	}
	return body, nil
}

func (a *Arxiv) Meta(ctx context.Context, id string) (Meta, error) {
	q := url.Values{"verb": {"GetRecord"}, "identifier": {"oai:arXiv.org:" + id}, "metadataPrefix": {"arXivRaw"}}
	body, status, err := a.Get(ctx, a.OAI+"?"+q.Encode())
	if err != nil {
		return Meta{}, err
	}
	if status != http.StatusOK {
		return Meta{}, fmt.Errorf("%w: status %d", ErrUnavailable, status)
	}
	return ParseRaw(body)
}

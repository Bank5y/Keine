package paper

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/assistant"
)

// TextReading is a paper's text as the assistant reads it (#241): its
// sections and subsections, its references and the citations in its text.
type TextReading struct {
	Sections []assistant.PaperSection
	Outline  []Section
	refs     []reference
	cites    []citation
}

type reference struct {
	id, text, arxiv string
}

type citation struct {
	text string
	refs []int
}

var arxivRef = regexp.MustCompile(`(?i)(?:arxiv[:\s]*|arxiv\.org/abs/)(\d{4}\.\d{4,5}|[a-z-]+(?:\.[A-Z]{2})?/\d{7})`)

// NewReading reads a stored text and its outline.
func NewReading(stored string, outline []Section) TextReading {
	r := TextReading{Outline: outline}
	root, err := html.Parse(strings.NewReader(stored))
	if err != nil {
		return r
	}
	titles := map[string]string{}
	subs := map[string]bool{}
	for _, s := range outline {
		titles[s.ID] = strings.TrimSpace(s.Number + " " + s.Title)
		for _, c := range s.Children {
			titles[c.ID] = strings.TrimSpace(c.Number + " " + c.Title)
			subs[c.ID] = true
		}
	}
	byID := map[string]*html.Node{}
	refAt := map[string]int{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			if id := attr(n, "id"); id != "" {
				byID[id] = n
			}
			if n.DataAtom == atom.Li && hasClass(n, "ltx_bibitem") {
				text := oneLine(PlainText(n))
				ref := reference{id: attr(n, "id"), text: text}
				if m := arxivRef.FindStringSubmatch(text); m != nil {
					ref.arxiv = m[1]
				}
				refAt[ref.id] = len(r.refs)
				r.refs = append(r.refs, ref)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	// the citations, now that every reference is numbered
	var cites func(*html.Node)
	cites = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "cite" && hasClass(n, "ltx_cite") {
			c := citation{text: oneLine(PlainText(n))}
			var links func(*html.Node)
			links = func(x *html.Node) {
				if x.Type == html.ElementNode && x.DataAtom == atom.A {
					if at, ok := refAt[strings.TrimPrefix(attr(x, "href"), "#")]; ok {
						c.refs = append(c.refs, at)
					}
				}
				for k := x.FirstChild; k != nil; k = k.NextSibling {
					links(k)
				}
			}
			links(n)
			if c.text != "" && len(c.refs) > 0 {
				r.cites = append(r.cites, c)
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			cites(c)
		}
	}
	cites(root)
	for _, s := range outline {
		for _, e := range append([]Section{s}, s.Children...) {
			n := byID[e.ID]
			if n == nil || e.Kind == "bibliography" {
				continue
			}
			r.Sections = append(r.Sections, assistant.PaperSection{ID: e.ID, Title: titles[e.ID], Sub: subs[e.ID], Text: readable(PlainText(n))})
		}
	}
	return r
}

// readable is a section's text with its blank lines kept as paragraph
// breaks and the space within lines tidied.
func readable(s string) string {
	var out []string
	for _, para := range regexp.MustCompile(`\n\s*\n`).Split(s, -1) {
		if p := oneLine(para); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

// OutlineLines is the outline as the assistant reads it: "[id] title",
// subsections indented.
func (r TextReading) OutlineLines() []string {
	var out []string
	for _, s := range r.Sections {
		indent := ""
		if s.Sub {
			indent = "  "
		}
		out = append(out, fmt.Sprintf("%s[%s] %s", indent, s.ID, s.Title))
	}
	return out
}

// Passage is a selection of the paper with what surrounds it: the section
// it is in, marked where it is, and the references it cites. marked tells
// whether the place was found.
func (r TextReading) Passage(d Detail, q anchor.Quote) (p assistant.PaperPassage, marked bool) {
	p = assistant.PaperPassage{
		Title: d.Title, Authors: strings.Join(d.Authors, ", "), Abstract: d.Abstract,
		Outline: r.OutlineLines(), Quote: q.Exact,
	}
	var cats []string
	for _, c := range d.Categories {
		cats = append(cats, c.Code)
	}
	p.Categories = strings.Join(cats, " ")
	if i, at, ok := r.place(q); ok {
		s := r.Sections[i]
		p.SectionID, p.Path = s.ID, []string{s.Title}
		p.Section, marked = markRange(s.Text, at)
		for _, sub := range r.Sections[i+1:] {
			if !sub.Sub {
				break
			}
			if strings.Contains(sub.Text, strings.TrimSpace(q.Exact)) {
				p.Path = append(p.Path, sub.Title)
				break
			}
		}
	}
	if p.SectionID == "" && len(r.Sections) > 0 {
		// not found in any one section: the first holds the reader's place
		p.SectionID, p.Path, p.Section = r.Sections[0].ID, []string{r.Sections[0].Title}, r.Sections[0].Text
	}
	quote := oneLine(q.Exact)
	seen := map[int]bool{}
	for _, c := range r.cites {
		if !strings.Contains(quote, c.text) {
			continue
		}
		for _, at := range c.refs {
			if !seen[at] {
				seen[at] = true
				p.Cited = append(p.Cited, fmt.Sprintf("[%d] %s", at+1, r.refs[at].text))
			}
		}
	}
	return p, marked
}

// place finds a quote in the paper's text, its sections read in order as
// one text so its surroundings tell apart the places that hold it, and
// returns the section it is in (its place in Sections) and where in that
// section's text.
func (r TextReading) place(q anchor.Quote) (int, anchor.Range, bool) {
	var whole strings.Builder
	var tops []int
	for i, s := range r.Sections {
		if !s.Sub {
			tops = append(tops, i)
			whole.WriteString(s.Text + "\n\n")
		}
	}
	at, ok := anchor.NewText(whole.String()).Locate(q)
	if !ok {
		return 0, anchor.Range{}, false
	}
	from := 0
	for _, i := range tops {
		n := anchor.NewText(r.Sections[i].Text).Len()
		if at.Start < from+n {
			return i, anchor.Range{Start: at.Start - from, End: min(at.End, from+n) - from}, true
		}
		from += n
	}
	return 0, anchor.Range{}, false
}

// markRange wraps the visible characters [r.Start, r.End) of text (as
// anchor counts them, white space left out) in the selection marks.
func markRange(text string, r anchor.Range) (string, bool) {
	start, end, i := -1, -1, 0
	for at, ch := range text {
		if unicode.IsSpace(ch) || ch == 0xFEFF {
			continue
		}
		if i == r.Start {
			start = at
		}
		i++
		if i == r.End {
			end = at + len(string(ch))
			break
		}
	}
	if start < 0 || end < 0 {
		return text, false
	}
	return text[:start] + assistant.SelectedOpen + text[start:end] + assistant.SelectedClose + text[end:], true
}

// ReferenceCount is how many references the paper has.
func (r TextReading) ReferenceCount() int { return len(r.refs) }

// Shelf is the paper as the paper tools read it; abstract fetches the
// abstract of a cited arXiv paper ("" when it cannot be had).
func (r TextReading) Shelf(abstract func(ctx context.Context, arxivID string) string) assistant.Shelf {
	return shelf{r: r, abstract: abstract}
}

type shelf struct {
	r        TextReading
	abstract func(context.Context, string) string
}

func (s shelf) Sections() []assistant.PaperSection { return s.r.Sections }
func (s shelf) References() int                    { return len(s.r.refs) }

func (s shelf) Reference(ctx context.Context, n int) (string, error) {
	ref := s.r.refs[n-1]
	out := fmt.Sprintf("[%d] %s", n, ref.text)
	if ref.arxiv != "" && s.abstract != nil {
		if a := s.abstract(ctx, ref.arxiv); a != "" {
			out += fmt.Sprintf("\n\narXiv:%s 的摘要：%s", ref.arxiv, a)
		}
	}
	return out, nil
}

// oneLine is text on one line, its runs of space one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

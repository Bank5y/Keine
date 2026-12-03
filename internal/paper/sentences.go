package paper

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/clipperhouse/uax29/v2/sentences"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Sentences are marked once, when the text comes in, so the reader, the
// translation and the reading position all count them the same way (#237):
// each paragraph (ltx_p) and caption is a hard boundary, and so is a
// table set in a paragraph, which is in no sentence of it (its cells'
// paragraphs are their own); inside it a
// formula, a citation or any other inline element is one unit that a
// sentence never ends inside; footnotes are left out of the split. The
// split is UAX #29, with the abbreviations of academic English held
// together and the source's line breaks read as spaces. A sentence becomes <span class="ltx_s" data-s="{paragraph}.s{n}">.

// abbreviations end a UAX #29 sentence that academic English does not end.
var abbreviations = []string{
	"e.g.", "i.e.", "et al.", "al.", "vs.", "resp.", "cf.", "approx.", "etc.",
	"Fig.", "Figs.", "Eq.", "Eqs.", "Sec.", "Secs.", "Tab.", "Ref.", "Refs.", "Ch.", "App.", "Alg.",
	"Thm.", "Def.", "Prop.", "Lem.", "Cor.", "No.", "Nos.", "Dr.", "Mr.", "Ms.", "Prof.", "pp.", "Vol.", "vol.",
	"ed.", "eds.", "Inc.", "Ltd.", "Corp.", "Jr.", "Sr.", "St.",
}

// enumeration starts a piece that continues the sentence before: "(b)", "(3)".
var enumeration = regexp.MustCompile(`^\s*\((?:[a-z]|[ivx]{1,4}|\d{1,2})\)`)

// lineBreaks are the source's line breaks in a paragraph's text, which
// LaTeXML keeps as the author wrapped their lines: UAX #29 ends a sentence
// at each, so they are split as spaces, byte for byte (the offsets hold).
var lineBreaks = strings.NewReplacer("\r", " ", "\n", " ")

// splitSentences splits s into sentences, as their end offsets.
func splitSentences(s string) []int {
	var ends []int
	it := sentences.FromString(lineBreaks.Replace(s))
	for it.Next() {
		ends = append(ends, it.End())
	}
	// hold an abbreviation with what follows it
	var out []int
	start := 0
	for i, end := range ends {
		piece := strings.TrimSpace(s[start:end])
		if i+1 < len(ends) && (endsWithAbbreviation(piece, s[end:ends[i+1]]) || enumeration.MatchString(s[end:ends[i+1]])) {
			continue
		}
		out = append(out, end)
		start = end
	}
	return out
}

func endsWithAbbreviation(piece, next string) bool {
	for _, a := range abbreviations {
		if !strings.HasSuffix(piece, a) {
			continue
		}
		// a whole word: "al." is not the end of "final."
		if before := piece[:len(piece)-len(a)]; before != "" && !strings.ContainsAny(before[len(before)-1:], " ( [") {
			continue
		}
		if a == "etc." { // etc. ends sentences too: held only before a lowercase word
			n := strings.TrimSpace(next)
			return n != "" && n[0] >= 'a' && n[0] <= 'z'
		}
		return true
	}
	return false
}

// markSentences marks the sentences of every paragraph and caption under
// n and tells how many it marked. A table cell's own paragraphs (a
// span.ltx_p in an inline block, as ReAct's prompts) are paragraphs too.
func markSentences(n *html.Node) int {
	m := marker{paras: map[string]int{}}
	m.walk(n, false)
	return m.count
}

type marker struct {
	count int
	paras map[string]int
}

// walk marks the paragraphs under n; inCell: n is in a table cell.
func (m *marker) walk(n *html.Node, inCell bool) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || c.Data == "math" || c.Namespace == "svg" {
			continue
		}
		cell := inCell || hasClass(c, "ltx_td") || c.DataAtom == atom.Td || c.DataAtom == atom.Th
		if (hasClass(c, "ltx_p") && (c.DataAtom == atom.P || cell)) || c.DataAtom == atom.Figcaption {
			base := attr(c, "id")
			if base == "" {
				owner := attr(enclosing(c), "id")
				m.paras[owner]++
				base = fmt.Sprintf("%s.p%d", owner, m.paras[owner])
			}
			m.count += m.markParagraph(c, base)
			continue
		}
		m.walk(c, cell)
	}
}

// enclosing is the nearest ancestor with an id, or the root.
func enclosing(n *html.Node) *html.Node {
	for p := n.Parent; p != nil; p = p.Parent {
		if p.Type == html.ElementNode && attr(p, "id") != "" {
			return p
		}
	}
	return n
}

type unit struct {
	node       *html.Node
	start, end int
	text       bool
}

// splitText stands for an inline element in the text a paragraph is split
// as: one word-like token, so no sentence ends inside it.
func splitText(n *html.Node) string {
	switch {
	case n.Data == "math":
		return "x"
	case hasClass(n, "ltx_cite"):
		return "[1]"
	case hasClass(n, "ltx_note"):
		return ""
	}
	return strings.TrimSpace(strings.Join(strings.Fields(PlainText(n)), " "))
}

// markParagraph marks the sentences of p. A table set in it (LaTeXML
// lays a minipage's table out in spans, as ReAct's prompts) is a hard
// boundary and no part of any sentence: its cells' own paragraphs are
// marked as paragraphs of their own.
func (m *marker) markParagraph(p *html.Node, base string) int {
	n := 0
	var run []*html.Node
	for c := p.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && holdsTable(c) {
			n = markRun(p, run, base, n)
			run = nil
			m.walk(c, hasClass(c, "ltx_td"))
			continue
		}
		run = append(run, c)
	}
	return markRun(p, run, base, n)
}

// holdsTable tells whether n is or holds a table outside a footnote.
func holdsTable(n *html.Node) bool {
	if hasClass(n, "ltx_note") {
		return false
	}
	if hasClass(n, "ltx_tabular") {
		return true
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && holdsTable(c) {
			return true
		}
	}
	return false
}

// markRun marks the sentences of the nodes, a run of p's children, the
// first numbered after the n already marked, and tells how many p has.
func markRun(p *html.Node, nodes []*html.Node, base string, n int) int {
	var units []unit
	var b strings.Builder
	for _, c := range nodes {
		u := unit{node: c, start: b.Len()}
		switch c.Type {
		case html.TextNode:
			b.WriteString(c.Data)
			u.text = true
		case html.ElementNode:
			t := splitText(c)
			if t != "" && c.Data != "math" && !hasClass(c, "ltx_cite") {
				// keep the element's own spacing out: it is one token
				t = strings.ReplaceAll(t, ".", "․")
			}
			b.WriteString(t)
		default:
			continue
		}
		u.end = b.Len()
		units = append(units, u)
	}
	s := b.String()
	if strings.TrimSpace(s) == "" {
		return n
	}
	ends := splitSentences(s)
	// a sentence ending inside an element ends after it
	var cuts []int
	for _, e := range ends[:len(ends)-1] {
		for i := range units {
			u := units[i]
			if e > u.start && e < u.end && !u.text {
				e = u.end
				break
			}
		}
		if len(cuts) == 0 || e > cuts[len(cuts)-1] {
			cuts = append(cuts, e)
		}
	}
	// split text nodes at the cuts
	for _, cut := range cuts {
		for i := range units {
			u := units[i]
			if !u.text || cut <= u.start || cut >= u.end {
				continue
			}
			k := cut - u.start
			rest := &html.Node{Type: html.TextNode, Data: u.node.Data[k:]}
			u.node.Data = u.node.Data[:k]
			p.InsertBefore(rest, u.node.NextSibling)
			units[i].end = cut
			units = append(units[:i+1], append([]unit{{node: rest, start: cut, end: u.end, text: true}}, units[i+1:]...)...)
			break
		}
	}
	// group the units by sentence and wrap each group
	sentence := func(u unit) int {
		k := 0
		for _, cut := range cuts {
			if cut <= u.start && !(u.start == u.end && cut == u.start) {
				k++
			}
		}
		return k
	}
	groups := make([][]*html.Node, len(cuts)+1)
	for _, u := range units {
		k := sentence(u)
		groups[k] = append(groups[k], u.node)
	}
	for _, g := range groups {
		if len(g) == 0 || blank(g) {
			continue
		}
		n++
		span := &html.Node{Type: html.ElementNode, Data: "span", DataAtom: atom.Span,
			Attr: []html.Attribute{{Key: "class", Val: "ltx_s"}, {Key: "data-s", Val: fmt.Sprintf("%s.s%d", base, n)}}}
		p.InsertBefore(span, g[0])
		for _, node := range g {
			p.RemoveChild(node)
			span.AppendChild(node)
		}
	}
	return n
}

func blank(nodes []*html.Node) bool {
	for _, n := range nodes {
		if n.Type != html.TextNode || strings.TrimSpace(n.Data) != "" {
			return false
		}
	}
	return true
}

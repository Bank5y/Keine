package paper

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// A full translation (#255, #244) translates the paper's text unit by
// unit: the title, each heading, each paragraph and caption by the
// sentences marked in it (#237), and each footnote. What the reader keeps
// as it is stays out of the text the model sees: a formula, a citation, a
// cross-reference, a footnote mark and a figure's tag ("Figure 1:") are
// placeholders such as ⟦m1⟧ that must come back, and go back in as the
// original markup. The references, code, algorithms and display formulas
// are not translated, nor a table cell but for its own paragraphs (a
// prompt in ReAct's C.1), each a unit.

// UnitKind is what a translation unit is in the paper.
type UnitKind string

const (
	UnitTitle     UnitKind = "title"
	UnitHeading   UnitKind = "heading"
	UnitParagraph UnitKind = "paragraph"
	UnitCaption   UnitKind = "caption"
	UnitFootnote  UnitKind = "footnote"
)

// TranslationUnit is a paragraph, caption, heading, footnote or the title,
// as its sentences are sent to be translated.
type TranslationUnit struct {
	// ID is the paragraph's id (its sentences' ids less ".sN"), the
	// footnote's, "{section}.title" for a heading and "title" for the
	// paper's.
	ID   string   `json:"id"`
	Kind UnitKind `json:"kind"`
	// Section is the top-level section the unit is in ("" before the
	// first: the title).
	Section   string           `json:"section"`
	Sentences []SourceSentence `json:"sentences"`
	// Marks are the markup each placeholder stands for.
	Marks map[string]string `json:"marks,omitempty"`
}

// SourceSentence is a sentence as the model sees it: its id and its
// text, placeholders in.
type SourceSentence struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// Tokens is about how many tokens the unit's text takes.
func (u TranslationUnit) Tokens() int {
	n := 0
	for _, s := range u.Sentences {
		n += estimateTokens(s.Text) + 8 // its id and JSON around it
	}
	return n
}

// estimateTokens is assistant.EstimateTokens, kept here so the package
// does not lean on the assistant for a count: one a CJK character, one per
// four bytes otherwise.
func estimateTokens(s string) int {
	n, other := 0, 0
	for _, r := range s {
		if r >= 0x2E80 {
			n++
		} else {
			other += len(string(r))
		}
	}
	return n + (other+3)/4
}

// skipped are the parts of the text a translation leaves alone.
var skipped = []string{"ltx_bibliography", "ltx_listing", "ltx_algorithm", "ltx_float_algorithm", "ltx_authors", "ltx_equation", "ltx_equationgroup"}

var sentenceSuffix = regexp.MustCompile(`\.s\d+$`)

// TranslationUnits are the units of a stored text, in reading order.
func TranslationUnits(stored string, outline []Section) []TranslationUnit {
	root, err := html.Parse(strings.NewReader(stored))
	if err != nil {
		return nil
	}
	tops := map[string]bool{}
	for _, s := range outline {
		tops[s.ID] = true
	}
	var out []TranslationUnit
	var walk func(n *html.Node, section string)
	walk = func(n *html.Node, section string) {
		if n.Type != html.ElementNode {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c, section)
			}
			return
		}
		if n.Data == "math" || n.Namespace == "svg" {
			return
		}
		for _, c := range skipped {
			if hasClass(n, c) {
				return
			}
		}
		if id := attr(n, "id"); tops[id] {
			section = id
		}
		if hasClass(n, "ltx_title") && isHeading(n) {
			if u, ok := heading(n, section); ok {
				out = append(out, u)
			}
			return
		}
		if hasSentences(n) {
			u := paragraph(n, section)
			if len(u.Sentences) > 0 {
				out = append(out, u)
			}
			var notes func(*html.Node)
			notes = func(x *html.Node) {
				for c := x.FirstChild; c != nil; c = c.NextSibling {
					// a table set in it: its cells' paragraphs, after it
					if x == n && c.Type == html.ElementNode && holdsTable(c) {
						continue
					}
					if isFootnote(c) {
						if f, ok := footnote(c, section); ok {
							out = append(out, f)
						}
						continue
					}
					notes(c)
				}
			}
			notes(n)
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.ElementNode && holdsTable(c) {
					walk(c, section)
				}
			}
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, section)
		}
	}
	walk(root, "")
	return out
}

func isHeading(n *html.Node) bool {
	switch n.DataAtom {
	case atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6:
		return true
	}
	return false
}

func hasSentences(n *html.Node) bool {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode && hasClass(c, "ltx_s") {
			return true
		}
	}
	return false
}

func isFootnote(n *html.Node) bool {
	return n.Type == html.ElementNode && hasClass(n, "ltx_note") && hasClass(n, "ltx_role_footnote")
}

func heading(n *html.Node, section string) (TranslationUnit, bool) {
	id := "title"
	kind := UnitTitle
	if !hasClass(n, "ltx_title_document") {
		kind = UnitHeading
		id = attr(enclosing(n), "id") + ".title"
	}
	u := TranslationUnit{ID: id, Kind: kind, Section: section}
	text := u.inline(n)
	if strings.Trim(text, " ⟦⟧t0123456789") == "" {
		return u, false
	}
	u.Sentences = []SourceSentence{{ID: id, Text: text}}
	return u, true
}

func paragraph(n *html.Node, section string) TranslationUnit {
	u := TranslationUnit{Kind: UnitParagraph, Section: section}
	if n.DataAtom == atom.Figcaption {
		u.Kind = UnitCaption
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type != html.ElementNode || !hasClass(c, "ltx_s") {
			continue
		}
		id := attr(c, "data-s")
		if u.ID == "" {
			u.ID = sentenceSuffix.ReplaceAllString(id, "")
		}
		if text := u.inline(c); text != "" {
			u.Sentences = append(u.Sentences, SourceSentence{ID: id, Text: text})
		}
	}
	return u
}

func footnote(n *html.Node, section string) (TranslationUnit, bool) {
	id := attr(n, "id")
	content := find(n, func(x *html.Node) bool { return hasClass(x, "ltx_note_content") })
	if id == "" || content == nil {
		return TranslationUnit{}, false
	}
	u := TranslationUnit{ID: id, Kind: UnitFootnote, Section: section}
	text := u.inline(content)
	if text == "" {
		return u, false
	}
	u.Sentences = []SourceSentence{{ID: id, Text: text}}
	return u, true
}

// inline is the text of n's children, the markup the reader keeps held as
// placeholders, on one line.
func (u *TranslationUnit) inline(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch {
			case c.Type == html.TextNode:
				b.WriteString(c.Data)
			case c.Type != html.ElementNode:
			case hasClass(c, "ltx_note_mark"), hasClass(c, "ltx_note_type"), hasClass(c, "ltx_tag_note"):
			case c.Data == "math":
				b.WriteString(u.hold("m", c))
			case hasClass(c, "ltx_cite"):
				b.WriteString(u.hold("c", c))
			case isFootnote(c):
				b.WriteString(u.hold("n", c))
			case c.DataAtom == atom.A && hasClass(c, "ltx_ref"):
				b.WriteString(u.hold("r", c))
			case hasClass(c, "ltx_tag"):
				b.WriteString(u.hold("t", c))
			case c.DataAtom == atom.Br:
				b.WriteString(" ")
			default:
				walk(c)
			}
		}
	}
	walk(n)
	return oneLine(b.String())
}

// hold puts the markup of n in the unit's marks and stands a placeholder
// of the kind for it.
func (u *TranslationUnit) hold(kind string, n *html.Node) string {
	if u.Marks == nil {
		u.Marks = map[string]string{}
	}
	k := 1
	for {
		p := fmt.Sprintf("⟦%s%d⟧", kind, k)
		if _, taken := u.Marks[p]; !taken {
			var b strings.Builder
			_ = html.Render(&b, n)
			u.Marks[p] = b.String()
			return p
		}
		k++
	}
}

// BatchTokens is about how much source text a batch of a translation
// sends at once.
const BatchTokens = 1500

// NextBatch is how many of the units, from the first, go in one request:
// the next units of the first's section while they fit in budget tokens;
// a unit over the budget alone.
func NextBatch(units []TranslationUnit, budget int) int {
	if len(units) == 0 {
		return 0
	}
	n, size := 1, units[0].Tokens()
	for _, u := range units[1:] {
		if u.Section != units[0].Section || size+u.Tokens() > budget {
			break
		}
		n++
		size += u.Tokens()
	}
	return n
}

// TranslatedUnit is a unit's translation: each sentence's markup by the
// sentence's id, or, Whole, the whole unit's as one, by the unit's id
// (its sentences could not be aligned one to one).
type TranslatedUnit struct {
	Whole     bool                 `json:"whole,omitempty"`
	Sentences []TranslatedSentence `json:"sentences"`
}

// TranslatedSentence is a sentence's translation as markup: its text, and
// the markup its placeholders stood for.
type TranslatedSentence struct {
	ID   string `json:"id"`
	HTML string `json:"html"`
}

var placeholder = regexp.MustCompile(`⟦[a-z]\d+⟧`)

// ErrUnreadableReply is a model's reply that holds no array of sentences.
var ErrUnreadableReply = errors.New("the reply is no JSON array of sentences")

// ReadReply reads the sentences of a model's reply: a JSON array of
// {id, text}, in a code fence or not.
func ReadReply(reply string) ([]SourceSentence, error) {
	from, to := strings.Index(reply, "["), strings.LastIndex(reply, "]")
	if from < 0 || to < from {
		return nil, ErrUnreadableReply
	}
	var out []SourceSentence
	if err := json.Unmarshal([]byte(reply[from:to+1]), &out); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreadableReply, err)
	}
	return out, nil
}

// CheckReply checks a reply unit by unit: a unit whose sentences all came
// back once each, in order, none more, each with the placeholders of its
// source, is translated; the rest are bad, in the batch's order.
func CheckReply(batch []TranslationUnit, reply []SourceSentence) (map[string]TranslatedUnit, []TranslationUnit) {
	good := map[string]TranslatedUnit{}
	var bad []TranslationUnit
	for _, u := range batch {
		got := u.itemsOf(reply)
		if len(got) != len(u.Sentences) {
			bad = append(bad, u)
			continue
		}
		t := TranslatedUnit{}
		for i, s := range u.Sentences {
			if got[i].ID != s.ID || strings.TrimSpace(got[i].Text) == "" || !samePlaceholders(s.Text, got[i].Text) {
				t.Sentences = nil
				break
			}
			t.Sentences = append(t.Sentences, TranslatedSentence{ID: s.ID, HTML: u.restore(got[i].Text)})
		}
		if t.Sentences == nil {
			bad = append(bad, u)
			continue
		}
		good[u.ID] = t
	}
	return good, bad
}

// WholeOf is the unit's translation as one whole, from the reply's
// sentences of it, when they hold each of its placeholders once.
func WholeOf(u TranslationUnit, reply []SourceSentence) (TranslatedUnit, bool) {
	var src, got []string
	for _, s := range u.Sentences {
		src = append(src, s.Text)
	}
	for _, s := range u.itemsOf(reply) {
		if t := strings.TrimSpace(s.Text); t != "" {
			got = append(got, t)
		}
	}
	text := strings.Join(got, "")
	if text == "" || !samePlaceholders(strings.Join(src, " "), text) {
		return TranslatedUnit{}, false
	}
	return TranslatedUnit{Whole: true, Sentences: []TranslatedSentence{{ID: u.ID, HTML: u.restore(text)}}}, true
}

// itemsOf are the reply's sentences of the unit, in the reply's order:
// those with one of its sentences' ids, or an id it might have had.
func (u TranslationUnit) itemsOf(reply []SourceSentence) []SourceSentence {
	ids := map[string]bool{}
	for _, s := range u.Sentences {
		ids[s.ID] = true
	}
	var out []SourceSentence
	for _, s := range reply {
		if ids[s.ID] || sentenceSuffix.ReplaceAllString(s.ID, "") == u.ID {
			out = append(out, s)
		}
	}
	return out
}

func samePlaceholders(a, b string) bool {
	x, y := placeholder.FindAllString(a, -1), placeholder.FindAllString(b, -1)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(x, y)
}

// restore is a translated text as markup: the text escaped, each
// placeholder the markup it stood for.
func (u TranslationUnit) restore(text string) string {
	var b strings.Builder
	at := 0
	for _, m := range placeholder.FindAllStringIndex(text, -1) {
		b.WriteString(html.EscapeString(text[at:m[0]]))
		b.WriteString(u.Marks[text[m[0]:m[1]]])
		at = m[1]
	}
	b.WriteString(html.EscapeString(text[at:]))
	return b.String()
}

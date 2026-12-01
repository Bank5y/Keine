package paper

import (
	"context"
	"strings"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/bm25"
)

// The answer of the turn a node forks with is linked to the paper's other
// sections (#253, ADR 0011): recalled by its passages with BM25 (ADR
// 0015), the model then picks those that bear on the answer.

// A passage is a window of passageWindow characters of a section's own
// text; the next starts passageStep characters later, as a course's are.
const (
	passageWindow = 700
	passageStep   = 600
	// maxLinks is how many sections the linking step is offered.
	maxLinks = 5
)

// SectionLinks finds, for an answer, the sections of a paper outside the
// selection's, and remembers those it offered.
type SectionLinks struct {
	sections []assistant.PaperSection
	// of is the section (its place in sections) of each passage
	of    []int
	index bm25.Index
	// Offered are the sections Find gave the model, in the order it gave
	// them: a link's Candidate is a place in it.
	Offered []assistant.PaperSection
}

// Links links answers to the sections of the paper outside the section
// identified by selection (the selection's, read whole by the analysis)
// and its subsections.
func (r TextReading) Links(selection string) *SectionLinks {
	l := &SectionLinks{}
	var bodies []string
	inSelection := false
	for i, s := range r.Sections {
		if !s.Sub {
			inSelection = s.ID == selection
		}
		if inSelection || s.ID == selection {
			continue
		}
		l.sections = append(l.sections, s)
		for _, p := range windows(r.ownText(i)) {
			l.of = append(l.of, len(l.sections)-1)
			bodies = append(bodies, p)
		}
	}
	l.index = bm25.New(bodies)
	return l
}

// SectionOf is the section a selection is in, as Passage finds it.
func (r TextReading) SectionOf(q anchor.Quote) string {
	p, _ := r.Passage(Detail{}, q)
	return p.SectionID
}

// ownText is the text of the section at i without its subsections'.
func (r TextReading) ownText(i int) string {
	text := r.Sections[i].Text
	if r.Sections[i].Sub {
		return text
	}
	for _, s := range r.Sections[i+1:] {
		if !s.Sub {
			break
		}
		text = strings.Replace(text, s.Text, "", 1)
	}
	return strings.TrimSpace(text)
}

// windows cuts text into passages of passageWindow characters, each
// passageStep after the last.
func windows(text string) []string {
	runes := []rune(text)
	if len(runes) == 0 {
		return nil
	}
	var out []string
	for from := 0; ; from += passageStep {
		to := min(from+passageWindow, len(runes))
		out = append(out, string(runes[from:to]))
		if to == len(runes) {
			return out
		}
	}
}

// Find is an assistant.Linker: the sections whose passages best match the
// answer, each once, at most maxLinks, labelled by their titles.
func (l *SectionLinks) Find(_ context.Context, answer string) ([]assistant.LinkCandidate, error) {
	var out []assistant.LinkCandidate
	seen := map[int]bool{}
	for _, h := range l.index.Rank(answer) {
		at := l.of[h.Doc]
		if seen[at] {
			continue
		}
		seen[at] = true
		s := l.sections[at]
		l.Offered = append(l.Offered, s)
		out = append(out, assistant.LinkCandidate{Label: s.Title, Section: s.Title, Text: s.Text})
		if len(out) == maxLinks {
			break
		}
	}
	return out, nil
}

package paper

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/assistant"
)

var update = flag.Bool("update", false, "rewrite the snapshots in testdata")

// TestThePaperAnalysisContextSnapshot keeps the request an analysis of a
// sentence of ReAct's section 2 sends: the paper info, the outline, the
// selection, its section marked and the reference it cites; no other
// section's text.
func TestThePaperAnalysisContextSnapshot(t *testing.T) {
	d := clean(t, "react-v3")
	r := NewReading(d.HTML, d.Outline)
	text := TextOf(d.HTML)
	at := strings.Index(text, "a frozen large language model, PaLM-540B")
	q := anchor.Quote{Exact: text[at : at+120], Prefix: text[at-30 : at], Suffix: text[at+120 : at+150]}
	p, _ := r.Passage(Detail{Summary: Summary{Title: "ReAct: Synergizing Reasoning and Acting in Language Models", Authors: []string{"Shunyu Yao", "Jeffrey Zhao"}},
		Abstract: "We explore the use of LLMs to generate both reasoning traces and task-specific actions.", Categories: []Category{{Code: "cs.CL"}}}, q)
	got := assistant.PaperAnalysisPrompt.PaperMessages(p)[1].Content

	for _, s := range r.Sections {
		if s.Sub || s.ID == "S2" {
			continue
		}
		// a sentence of each other section stays out
		para := strings.SplitN(s.Text, "\n\n", 2)[0]
		if len(para) > 80 && strings.Contains(got, para[:80]) {
			t.Errorf("the text of %s is in the context", s.ID)
		}
	}

	golden := filepath.Join("testdata", "react-analysis-context.golden")
	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (go test ./internal/paper -run Snapshot -update writes it)", err)
	}
	if got != string(want) {
		t.Errorf("the context changed; if on purpose, rewrite it with -update.\ngot:\n%s", got)
	}
}

// TestASelectionPlacedInNoSectionIsAnalysedWithoutOne: a quote the
// sections do not hold (a reference's text) is given no section, and the
// context says so, instead of the first section posing as its place (#264).
func TestASelectionPlacedInNoSectionIsAnalysedWithoutOne(t *testing.T) {
	d := clean(t, "react-v3")
	r := NewReading(d.HTML, d.Outline)
	ref := r.refs[0].text
	p, marked := r.Passage(Detail{Summary: Summary{Title: "ReAct"}}, anchor.Quote{Exact: ref[:40]})
	if marked || p.SectionID != "" || p.Section != "" || len(p.Path) != 0 {
		t.Fatalf("placed in %q (%v, marked %v)", p.SectionID, p.Path, marked)
	}
	got := assistant.PaperAnalysisPrompt.PaperMessages(p)[1].Content
	if strings.Contains(got, r.Sections[0].Text[:60]) {
		t.Errorf("the first section is in the context: %.400s", got)
	}
	for _, want := range []string{"没能在正文的节里定位到这段选文", "read_section", "search_paper"} {
		if !strings.Contains(got, want) {
			t.Errorf("the context does not say %q: %.600s", want, got)
		}
	}
	if r.SectionOf(anchor.Quote{Exact: ref[:40]}) != "" {
		t.Error("SectionOf placed it")
	}
}

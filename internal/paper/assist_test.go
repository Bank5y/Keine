package paper

import (
	"context"
	"strings"
	"testing"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/assistant"
)

func TestReadingAPaperForTheAssistant(t *testing.T) {
	d := clean(t, "react-v3")
	r := NewReading(d.HTML, d.Outline)
	if r.ReferenceCount() < 40 {
		t.Errorf("%d references", r.ReferenceCount())
	}
	lines := r.OutlineLines()
	if lines[1] != "[S1] 1 Introduction" || !strings.Contains(strings.Join(lines, "\n"), "\n  [S3.SS1] 3.1 Setup") {
		t.Errorf("outline: %q", lines[:6])
	}
	for _, s := range r.Sections {
		if s.ID == "bib" {
			t.Error("the bibliography is read as a section")
		}
	}

	text := TextOf(d.HTML)
	at := strings.Index(text, "a frozen large language model, PaLM-540B")
	quote := text[at : at+120]
	p, marked := r.Passage(Detail{Summary: Summary{Title: "ReAct", Authors: []string{"Shunyu Yao", "Jeffrey Zhao"}}, Abstract: "abs",
		Categories: []Category{{Code: "cs.CL"}, {Code: "cs.AI"}}}, anchor.Quote{Exact: quote, Prefix: text[at-30 : at], Suffix: text[at+120 : at+150]})
	if !marked || p.SectionID != "S2" || p.Path[0] != "2 ReAct: Synergizing Reasoning + Acting" {
		t.Fatalf("passage: marked %v, section %q, path %q", marked, p.SectionID, p.Path)
	}
	if !strings.Contains(p.Section, assistant.SelectedOpen+"a frozen large language model") || strings.Count(p.Section, assistant.SelectedClose) != 1 {
		t.Errorf("selection not marked in the section")
	}
	if len(p.Cited) != 1 || !strings.Contains(p.Cited[0], "Chowdhery") || !strings.HasPrefix(p.Cited[0], "[") {
		t.Errorf("cited: %q", p.Cited)
	}
	if p.Authors != "Shunyu Yao, Jeffrey Zhao" || p.Categories != "cs.CL cs.AI" {
		t.Errorf("info: %+v", p)
	}
	msgs := assistant.PaperAnalysisPrompt.PaperMessages(p)
	if !strings.Contains(msgs[1].Content, "## 论文信息\n论文：ReAct") || !strings.Contains(msgs[1].Content, "## 选中处所在的节") {
		t.Errorf("request: %s", msgs[1].Content[:300])
	}

	tools := assistant.PaperTools(r.Shelf(func(_ context.Context, id string) string { return "abstract of " + id }))
	run := func(name, args string) string {
		for _, tool := range tools {
			if tool.Spec().Name == name {
				out, err := tool.Execute(context.Background(), args)
				if err != nil {
					return "error: " + err.Error()
				}
				return out
			}
		}
		return "no tool"
	}
	if out := run(assistant.ToolReadSection, `{"section":"S3.SS1"}`); !strings.HasPrefix(out, "# 3.1 Setup") || !strings.Contains(out, "HotPotQA") {
		t.Errorf("read_section: %.80q", out)
	}
	if out := run(assistant.ToolReadSection, `{"section":"S99"}`); !strings.HasPrefix(out, "error") {
		t.Errorf("read_section of no section: %.80q", out)
	}
	if out := run(assistant.ToolSearchPaper, `{"query":"ALFWorld"}`); !strings.Contains(out, "[S4]") {
		t.Errorf("search_paper: %.200q", out)
	}
	if out := run(assistant.ToolReadReference, `{"number":1}`); !strings.HasPrefix(out, "[1] ") {
		t.Errorf("read_reference: %.80q", out)
	}
	if out := run(assistant.ToolReadReference, `{"number":999}`); !strings.HasPrefix(out, "error") {
		t.Errorf("read_reference past the list: %.80q", out)
	}
}

func TestLinkingAnAnswerToThePapersOtherSections(t *testing.T) {
	d := clean(t, "react-v3")
	r := NewReading(d.HTML, d.Outline)
	titles := map[string]string{}
	for _, s := range r.Sections {
		titles[s.ID] = s.Title
	}
	links := r.Links("S2")
	answer := "ReAct 在 ALFWorld 和 WebShop 这两个交互式决策任务上，比只做动作的 Act 基线成功率高得多。"
	cs, err := links.Find(context.Background(), answer)
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) == 0 || len(cs) > 5 {
		t.Fatalf("%d candidates", len(cs))
	}
	seen := map[string]bool{}
	for i, c := range cs {
		at := links.Offered[i]
		if c.Lesson != "" || c.Label != titles[at.ID] || c.Section != titles[at.ID] || c.Text == "" {
			t.Errorf("candidate %d: %+v (offered %s)", i, c, at.ID)
		}
		if at.ID == "S2" || strings.HasPrefix(at.ID, "S2.") {
			t.Errorf("the selection's own section %s offered", at.ID)
		}
		if seen[at.ID] {
			t.Errorf("%s offered twice", at.ID)
		}
		seen[at.ID] = true
	}
	if !strings.HasPrefix(links.Offered[0].ID, "S4") {
		t.Errorf("best candidate %s %q, want the decision-making section", links.Offered[0].ID, cs[0].Label)
	}
	if cs, _ := r.Links("S2").Find(context.Background(), "量子色动力学"); len(cs) != 0 {
		t.Errorf("an answer sharing no word offered %d", len(cs))
	}
}

func TestAQuoteStandingInTwoSectionsIsPlacedByItsSurroundings(t *testing.T) {
	d := clean(t, "react-v3")
	r := NewReading(d.HTML, d.Outline)
	var s4 string
	for _, s := range r.Sections {
		if s.ID == "S4" {
			s4 = s.Text
		}
	}
	at := strings.Index(s4, "ALFWorld")
	if at < 30 {
		t.Fatal("S4 does not name ALFWorld")
	}
	q := anchor.Quote{Exact: "ALFWorld", Prefix: s4[at-30 : at], Suffix: s4[at+8 : at+38]}
	if got := r.SectionOf(q); got != "S4" {
		t.Fatalf("placed in %s, want S4", got)
	}
	p, marked := r.Passage(Detail{}, q)
	if !marked || !strings.Contains(p.Section, assistant.SelectedOpen+"ALFWorld"+assistant.SelectedClose) || p.SectionID != "S4" {
		t.Errorf("passage: %s marked %v", p.SectionID, marked)
	}
	if got := r.SectionOf(anchor.Quote{Exact: "ALFWorld"}); got != r.Sections[0].ID {
		t.Errorf("with no surroundings, the first place: %s", got)
	}
}

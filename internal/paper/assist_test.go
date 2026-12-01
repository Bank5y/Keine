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

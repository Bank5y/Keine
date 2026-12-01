package paper

import (
	"fmt"
	"strings"
	"testing"
)

func unitsByID(t *testing.T, name string) ([]TranslationUnit, map[string]TranslationUnit) {
	t.Helper()
	d := clean(t, name)
	units := TranslationUnits(d.HTML, d.Outline)
	by := map[string]TranslationUnit{}
	for _, u := range units {
		if _, dup := by[u.ID]; dup {
			t.Fatalf("two units %s", u.ID)
		}
		by[u.ID] = u
	}
	return units, by
}

// TestWhatAFullTranslationTranslates: the title, the abstract, the
// headings, the paragraphs, the captions and the footnotes, each sentence
// with its formulas, citations, cross-references and footnote marks held
// as placeholders; not the references.
func TestWhatAFullTranslationTranslates(t *testing.T) {
	units, by := unitsByID(t, "react-v3")

	title := by["title"]
	if title.Kind != UnitTitle || !strings.Contains(title.Sentences[0].Text, "Synergizing Reasoning and Acting") {
		t.Errorf("title: %+v", title)
	}
	if h := by["S1.title"]; h.Kind != UnitHeading || h.Section != "S1" || !strings.HasSuffix(h.Sentences[0].Text, "Introduction") {
		t.Errorf("heading: %+v", h)
	}
	abs := by["abstract1.1"]
	if abs.Section != "abstract1" || len(abs.Sentences) < 3 || abs.Sentences[0].ID != "abstract1.1.s1" {
		t.Errorf("abstract: %+v", abs)
	}

	p := by["S1.p1.1"]
	if p.Kind != UnitParagraph || p.Section != "S1" {
		t.Fatalf("paragraph: %+v", p)
	}
	s1 := p.Sentences[0].Text
	if strings.Contains(s1, "Alderson-Day") || !strings.Contains(s1, "⟦c1⟧") || !strings.Contains(s1, "⟦c3⟧") {
		t.Errorf("citations not held: %q", s1)
	}
	if !strings.Contains(p.Marks["⟦c1⟧"], `href="#bib.bib3"`) {
		t.Errorf("c1 is %q", p.Marks["⟦c1⟧"])
	}

	if c := by["S1.F1.p1"]; c.Kind != UnitCaption || !strings.HasPrefix(c.Sentences[0].Text, "⟦t1⟧") {
		t.Errorf("caption: %+v", c)
	}

	// the footnote is its own unit; its mark is held in its sentence
	note := by["footnote1"]
	if note.Kind != UnitFootnote || note.Section != "S2" || !strings.HasPrefix(note.Sentences[0].Text, "We show some GPT-3 ⟦c1⟧ results in Appendix ⟦r1⟧") {
		t.Errorf("footnote: %+v", note)
	}
	if s := by["S2.p3.1"]; !strings.Contains(strings.Join(texts(s), " "), "⟦n1⟧") {
		t.Errorf("the footnote mark is not held: %v", texts(s))
	}

	for _, u := range units {
		for _, s := range u.Sentences {
			if strings.Contains(s.Text, "Alderson-Day, B. and Fernyhough") || strings.TrimSpace(s.Text) == "" {
				t.Errorf("%s: %q", s.ID, s.Text)
			}
		}
	}
	if _, ok := by["bib.bib3"]; ok {
		t.Error("a reference is translated")
	}
}

// TestAFormulaIsHeldAsAPlaceholder: an inline formula leaves the text.
func TestAFormulaIsHeldAsAPlaceholder(t *testing.T) {
	_, by := unitsByID(t, "prl-1903.05678")
	p := by["p1.1"]
	var s4 string
	for _, s := range p.Sentences {
		if s.ID == "p1.1.s4" {
			s4 = s.Text
		}
	}
	if !strings.HasPrefix(s4, "For a non-interacting system with dispersion ⟦m1⟧, the single-particle") {
		t.Errorf("s4: %q", s4)
	}
	if !strings.Contains(p.Marks["⟦m1⟧"], `alttext="\epsilon_{k}"`) {
		t.Errorf("m1: %q", p.Marks["⟦m1⟧"])
	}
}

func texts(u TranslationUnit) []string {
	var out []string
	for _, s := range u.Sentences {
		out = append(out, s.Text)
	}
	return out
}

func testUnit(id, section string, sentences ...string) TranslationUnit {
	u := TranslationUnit{ID: id, Kind: UnitParagraph, Section: section, Marks: map[string]string{}}
	for i, s := range sentences {
		u.Sentences = append(u.Sentences, SourceSentence{ID: fmt.Sprintf("%s.s%d", id, i+1), Text: s})
		for _, p := range placeholder.FindAllString(s, -1) {
			u.Marks[p] = "<math>" + p + "</math>"
		}
	}
	return u
}

// TestABatchIsTheSectionsNextParagraphsUpToTheBudget.
func TestABatchIsTheSectionsNextParagraphsUpToTheBudget(t *testing.T) {
	long := strings.Repeat("word ", 400) // about 500 tokens
	units := []TranslationUnit{testUnit("S1.p1", "S1", long), testUnit("S1.p2", "S1", long), testUnit("S1.p3", "S1", long), testUnit("S1.p4", "S1", long), testUnit("S2.p1", "S2", "short")}
	if n := NextBatch(units, 1500); n != 2 {
		t.Errorf("first batch: %d units", n)
	}
	if n := NextBatch(units[3:], 1500); n != 1 {
		t.Errorf("a batch crossed into the next section: %d", n)
	}
	huge := testUnit("S3.p1", "S3", strings.Repeat("word ", 4000))
	if n := NextBatch([]TranslationUnit{huge, testUnit("S3.p2", "S3", "x")}, 1500); n != 1 {
		t.Errorf("a unit over the budget goes alone: %d", n)
	}
}

func items(pairs ...string) []SourceSentence {
	var out []SourceSentence
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, SourceSentence{ID: pairs[i], Text: pairs[i+1]})
	}
	return out
}

// TestAReplyIsCheckedUnitByUnit: a unit whose sentences came back in
// full, in order, with every placeholder, is translated; one missing a
// sentence, with one more, out of order or short of a placeholder is not.
func TestAReplyIsCheckedUnitByUnit(t *testing.T) {
	ok := testUnit("p1", "S1", "Let ⟦m1⟧ be small.", "It <grows>.")
	missing := testUnit("p2", "S1", "One.", "Two.")
	extra := testUnit("p3", "S1", "One.")
	swapped := testUnit("p4", "S1", "One.", "Two.")
	lost := testUnit("p5", "S1", "See ⟦c1⟧ and ⟦m1⟧.")
	reply := items(
		"p1.s1", "设 ⟦m1⟧ 很小。", "p1.s2", "它 <增长>。",
		"p2.s1", "一。",
		"p3.s1", "一。", "p3.s2", "多出来的。",
		"p4.s2", "二。", "p4.s1", "一。",
		"p5.s1", "见 ⟦c1⟧。",
		"zz.s1", "无关的。",
	)
	good, bad := CheckReply([]TranslationUnit{ok, missing, extra, swapped, lost}, reply)
	if len(good) != 1 || len(bad) != 4 {
		t.Fatalf("good %v, bad %d", good, len(bad))
	}
	got := good["p1"]
	want := []TranslatedSentence{{ID: "p1.s1", HTML: "设 <math>⟦m1⟧</math> 很小。"}, {ID: "p1.s2", HTML: "它 &lt;增长&gt;。"}}
	if got.Whole || fmt.Sprint(got.Sentences) != fmt.Sprint(want) {
		t.Errorf("p1: %+v", got)
	}
	for i, id := range []string{"p2", "p3", "p4", "p5"} {
		if bad[i].ID != id {
			t.Errorf("bad[%d] = %s", i, bad[i].ID)
		}
	}
}

// TestAUnitWhoseSentencesDoNotAlignIsTranslatedWhole: the sentences of a
// retry that merged two still make the paragraph's translation, marked
// whole, when every placeholder came back; not when one is lost.
func TestAUnitWhoseSentencesDoNotAlignIsTranslatedWhole(t *testing.T) {
	u := testUnit("p1", "S1", "Let ⟦m1⟧ be small.", "Then ⟦m2⟧ grows.", "Done.")
	got, ok := WholeOf(u, items("p1.s1", "设 ⟦m1⟧ 很小，于是 ⟦m2⟧ 增长。", "p1.s3", "完毕。"))
	if !ok || !got.Whole || len(got.Sentences) != 1 || got.Sentences[0].ID != "p1" ||
		got.Sentences[0].HTML != "设 <math>⟦m1⟧</math> 很小，于是 <math>⟦m2⟧</math> 增长。完毕。" {
		t.Errorf("whole: %+v %v", got, ok)
	}
	if _, ok := WholeOf(u, items("p1.s1", "设 ⟦m1⟧ 很小，于是它增长。", "p1.s3", "完毕。")); ok {
		t.Error("a whole short of a placeholder")
	}
	if _, ok := WholeOf(u, nil); ok {
		t.Error("a whole from nothing")
	}
}

// TestAReplyIsReadFromTheModelsText: a JSON array, fenced or not.
func TestAReplyIsReadFromTheModelsText(t *testing.T) {
	got, err := ReadReply("好的：\n```json\n[{\"id\": \"p1.s1\", \"text\": \"一。\"}]\n```")
	if err != nil || len(got) != 1 || got[0].Text != "一。" {
		t.Errorf("%v %v", got, err)
	}
	if _, err := ReadReply("我不能翻译这段。"); err == nil {
		t.Error("no array read")
	}
}

// TestATablesCellParagraphsAreTranslated: a table set in a paragraph
// (ReAct's C.1 prompts) is translated cell by cell, each cell's own
// paragraph a unit after the paragraph's; a label cell is not.
func TestATablesCellParagraphsAreTranslated(t *testing.T) {
	units, by := unitsByID(t, "react-v3")
	outer, cell := -1, -1
	for i, u := range units {
		switch u.ID {
		case "A3.SS1.tab1.1":
			outer = i
		case "A3.SS1.tab1.1.1.2.2.1.1":
			cell = i
		}
	}
	if outer < 0 || cell < outer {
		t.Fatalf("the paragraph at %d, its first question at %d", outer, cell)
	}
	if got := texts(by["A3.SS1.tab1.1"]); len(got) != 1 || got[0] != "Hotpot QA Prompts" {
		t.Errorf("the paragraph: %q", got)
	}
	q := by["A3.SS1.tab1.1.1.2.2.1.1"]
	if q.Kind != UnitParagraph || q.Section != "A3" || !strings.Contains(strings.Join(texts(q), " "), "Colorado orogeny") {
		t.Errorf("the question: %+v", q)
	}
	for _, u := range units {
		for _, s := range u.Sentences {
			if s.Text == "Question" || s.Text == "Answer" {
				t.Errorf("a label cell is translated: %s", s.ID)
			}
		}
	}
}

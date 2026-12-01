package paper

import (
	"strings"
	"testing"
)

// TestRemarkingAFreshTextChangesNothing: a text marked as Clean marks it
// now is marked again the same.
func TestRemarkingAFreshTextChangesNothing(t *testing.T) {
	d := clean(t, "react-v3")
	got, n, err := Remark(d.HTML)
	if err != nil {
		t.Fatal(err)
	}
	if got != d.HTML || n != d.Sentences {
		t.Errorf("remarked: %d sentences, want %d; same html: %v", n, d.Sentences, got == d.HTML)
	}
}

// TestRemarkingAnOldTextTakesATableOutOfItsSentence: a text marked before
// a table in a paragraph was kept out of its sentences (ReAct's C.1, the
// table in one sentence) is marked as now: the table in none, its cells'
// paragraphs their own, the text the same.
func TestRemarkingAnOldTextTakesATableOutOfItsSentence(t *testing.T) {
	old := `<article class="ltx_document"><section id="S1" class="ltx_section"><p id="S1.p1" class="ltx_p"><span class="ltx_s" data-s="S1.p1.s1">Hotpot QA Prompts
</span><span class="ltx_s" data-s="S1.p1.s2"><span class="ltx_tabular"><span class="ltx_tr"><span class="ltx_td">Question</span><span class="ltx_td"><span class="ltx_inline-block"><span class="ltx_p">What is it? It is.</span></span></span></span></span></span></p></section></article>`
	got, n, err := Remark(old)
	if err != nil {
		t.Fatal(err)
	}
	ss := sentencesOf(t, Doc{HTML: got})
	want := map[string]string{"S1.p1.s1": "Hotpot QA Prompts", "S1.p1.p1.s1": "What is it?", "S1.p1.p1.s2": "It is."}
	if n != len(want) || len(ss) != len(want) {
		t.Errorf("%d sentences: %q", n, ss)
	}
	for id, text := range want {
		if ss[id] != text {
			t.Errorf("%s = %q, want %q", id, ss[id], text)
		}
	}
	if TextOf(got) != TextOf(old) {
		t.Errorf("the text changed: %q", TextOf(got))
	}
	if !strings.HasPrefix(got, `<article class="ltx_document">`) {
		t.Errorf("not the article: %.60q", got)
	}
}

// TestUnitsKeptAcrossARemarking: a unit sent as before keeps what it has;
// one that changed or is new is to translate, at the site's cost.
func TestUnitsKeptAcrossARemarking(t *testing.T) {
	payer := int64(7)
	same := TranslationUnit{ID: "S1.p1", Kind: UnitParagraph, Sentences: []SourceSentence{{ID: "S1.p1.s1", Text: "Hotpot QA Prompts"}}, Marks: map[string]string{}}
	changed := TranslationUnit{ID: "S1.p2", Kind: UnitParagraph, Sentences: []SourceSentence{{ID: "S1.p2.s1", Text: "One."}}}
	old := map[string]StoredUnit{
		"S1.p1": {Unit: TranslationUnit{ID: "S1.p1", Kind: UnitParagraph, Sentences: same.Sentences}, State: "done", Result: []byte(`{"sentences":[]}`), Payer: &payer, Round: 2},
		"S1.p2": {Unit: TranslationUnit{ID: "S1.p2", Kind: UnitParagraph, Sentences: []SourceSentence{{ID: "S1.p2.s1", Text: "One. Table"}}}, State: "done", Round: 2},
	}
	cell := TranslationUnit{ID: "S1.p1.p1", Kind: UnitParagraph, Sentences: []SourceSentence{{ID: "S1.p1.p1.s1", Text: "What is it?"}}}
	got := KeepUnits(old, []TranslationUnit{same, cell, changed}, 2)
	if len(got) != 3 {
		t.Fatalf("%d units", len(got))
	}
	if got[0].State != "done" || got[0].Payer != &payer || string(got[0].Result) != `{"sentences":[]}` {
		t.Errorf("kept: %+v", got[0])
	}
	for _, u := range got[1:] {
		if u.State != "pending" || u.Payer != nil || u.Result != nil || u.Round != 2 {
			t.Errorf("%s: %+v", u.Unit.ID, u)
		}
	}
}

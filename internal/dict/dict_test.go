package dict

import (
	"os"
	"strings"
	"testing"
)

func lemmas(t *testing.T) map[string]string {
	t.Helper()
	f, err := os.Open("testdata/lemma.en.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	m, err := ReadLemmas(f)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestWhatASelectionIsToldLocally: one word, two to five words, or else a
// sentence; a word is looked up by its lemma.
func TestWhatASelectionIsToldLocally(t *testing.T) {
	for in, want := range map[string]Kind{
		"agent":                                 Word,
		" Gave, ":                               Word,
		"in-context":                            Word,
		"neural network":                        Phrase,
		"a chain of thought prompt":             Phrase,
		"one two three four five six":           Sentence,
		"We show that the large N limit holds.": Sentence,
		"$h_{t}$":                               Sentence,
		"PaLM-540B":                             Word,
		"ReAct (Yao)":                           Sentence,
		"Section 3.2":                           Sentence,
		"":                                      Sentence,
	} {
		if got := Classify(in); got != want {
			t.Errorf("Classify(%q) = %s, want %s", in, got, want)
		}
	}
	m := lemmas(t)
	for in, want := range map[string]string{"gave": "give", "Gave": "give", "reasoning": "reason", "networks": "network", "agent": "agent", "was": "be"} {
		if got := Lemma(in, m); got != want {
			t.Errorf("Lemma(%q) = %q, want %q", in, got, want)
		}
	}
	if Normal(" Gave, ") != "gave" {
		t.Errorf("Normal = %q", Normal(" Gave, "))
	}
}

// TestADictionaryTranslationIsReadByPartOfSpeech: one line a part of
// speech; domain senses ([计]) first, the web's ([网络]) last and apart.
func TestADictionaryTranslationIsReadByPartOfSpeech(t *testing.T) {
	s := ReadSenses(`n. 行动, 行为, 幕, 法案\nvi. 行动, 表演\nvt. 扮演, 装作\n[网络] 法案；行为；动作\n[计] 先进通信技术, 自动代码翻译技术`)
	want := []Sense{
		{Domain: "计", Text: "先进通信技术, 自动代码翻译技术"},
		{POS: "n.", Text: "行动, 行为, 幕, 法案"},
		{POS: "vi.", Text: "行动, 表演"},
		{POS: "vt.", Text: "扮演, 装作"},
		{Domain: "网络", Text: "法案；行为；动作", Web: true},
	}
	if len(s) != len(want) {
		t.Fatalf("senses %+v", s)
	}
	for i := range want {
		if s[i] != want[i] {
			t.Errorf("sense %d = %+v, want %+v", i, s[i], want[i])
		}
	}
	// a line with no part of speech is a sense of its own
	if s := ReadSenses(`[荷兰语]海牙(= Hague)`); len(s) != 1 || s[0].Domain != "荷兰语" || s[0].Text != "海牙(= Hague)" {
		t.Errorf("%+v", s)
	}
	if s := ReadSenses(`give的过去式`); len(s) != 1 || s[0].Text != "give的过去式" || s[0].POS != "" {
		t.Errorf("%+v", s)
	}
}

// TestAWordsFormsAreNamed: the exchange field, labelled; the lemma and
// what kind of form the word is are left out.
func TestAWordsFormsAreNamed(t *testing.T) {
	got := ReadForms("d:given/p:gave/i:giving/3:gives")
	var parts []string
	for _, f := range got {
		parts = append(parts, f.Label+" "+f.Word)
	}
	if strings.Join(parts, "，") != "过去式 gave，过去分词 given，现在分词 giving，第三人称单数 gives" {
		t.Errorf("forms %v", parts)
	}
	if got := ReadForms("0:give/1:p"); len(got) != 0 {
		t.Errorf("forms of gave %v", got)
	}
}

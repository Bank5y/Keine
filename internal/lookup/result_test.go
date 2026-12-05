package lookup

import (
	"reflect"
	"testing"

	"github.com/Bank5y/keine/internal/dict"
)

// TestADictionaryEntryIsAResult: each part of speech's senses split into
// its meanings (a comma in brackets is not a split), the phonetic and the
// forms as the structure has them, credited to ECDICT.
func TestADictionaryEntryIsAResult(t *testing.T) {
	e := dict.Entry{
		Kind: dict.Word, Headword: "Gave", Lemma: "give", Phonetic: "giv",
		Senses: []dict.Sense{
			{Domain: "计", Text: "给出"},
			{POS: "vt.", Text: "给, 授予；(使)发生, 让出"},
			{POS: "n.", Text: "弹性(物体, 材料)"},
			{Domain: "网络", Text: "给予", Web: true},
		},
		Forms: []dict.Form{{Label: "过去式", Word: "gave"}, {Label: "过去分词", Word: "given"}},
	}
	want := Result{
		Source: SourceDict, Credit: CreditECDICT, Kind: "word", Found: true, DictionaryReady: true,
		Headword: "Gave", Lemma: "give",
		Phonetics: []Phonetic{{Symbol: "giv"}},
		Senses: []Sense{
			{Domain: "计", Means: []string{"给出"}},
			{POS: "vt.", Means: []string{"给", "授予", "(使)发生", "让出"}},
			{POS: "n.", Means: []string{"弹性(物体, 材料)"}},
			{Domain: "网络", Means: []string{"给予"}, Web: true},
		},
		Forms: []Form{{Name: "过去式", Words: []string{"gave"}}, {Name: "过去分词", Words: []string{"given"}}},
	}
	if got := FromEntry(e); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

// TestAnEntryWithoutAPhoneticHasNone.
func TestAnEntryWithoutAPhoneticHasNone(t *testing.T) {
	r := FromEntry(dict.Entry{Kind: dict.Phrase, Headword: "neural network", Senses: []dict.Sense{{Text: "神经网络"}}, Forms: []dict.Form{}})
	if r.Phonetics != nil || r.Forms != nil || r.Kind != "phrase" || !reflect.DeepEqual(r.Senses, []Sense{{Means: []string{"神经网络"}}}) {
		t.Fatalf("%+v", r)
	}
}

// Seam under test (Slice 3a): lookup.FromWiktionary converts dict.WiktionaryEntry into lookup.Result.
// Catches: CreditWiktionary attribution, UK/US phonetics, Chinese + English senses ordering,
// English-only entries without translations, multi-word forms, lemma propagation.
// Misses: DB persistence and HTTP layering (tested in server/lookup_test.go).
func TestFromWiktionaryEntry(t *testing.T) {
	e := dict.WiktionaryEntry{
		Kind:     dict.Word,
		Headword: "Gave",
		Lemma:    "give",
		Phonetics: []dict.Phonetic{
			{Region: "uk", Symbol: "ɡɪv"},
			{Region: "us", Symbol: "ɡɪv"},
		},
		Senses: []dict.WiktionarySense{
			{POS: "v.", Translations: []string{"给", "给予"}, Glosses: []string{"To transfer possession."}},
			{POS: "n.", Translations: []string{"弹性"}, Glosses: []string{"Amount of bending."}},
		},
		Forms: []dict.WiktionaryForm{
			{Label: "过去式", Words: []string{"gave"}},
			{Label: "过去分词", Words: []string{"given"}},
		},
	}
	want := Result{
		Source:          SourceDict,
		Credit:          CreditWiktionary,
		Kind:            "word",
		Found:           true,
		DictionaryReady: true,
		Headword:        "Gave",
		Lemma:           "give",
		Phonetics:       []Phonetic{{Region: "uk", Symbol: "ɡɪv"}, {Region: "us", Symbol: "ɡɪv"}},
		Senses: []Sense{
			{POS: "v.", Means: []string{"给", "给予"}},
			{POS: "v.", Means: []string{"To transfer possession."}},
			{POS: "n.", Means: []string{"弹性"}},
			{POS: "n.", Means: []string{"Amount of bending."}},
		},
		Forms: []Form{
			{Name: "过去式", Words: []string{"gave"}},
			{Name: "过去分词", Words: []string{"given"}},
		},
	}
	if got := FromWiktionary(e); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}

	engOnly := FromWiktionary(dict.WiktionaryEntry{
		Kind:     dict.Word,
		Headword: "agentic",
		Senses:   []dict.WiktionarySense{{POS: "adj.", Glosses: []string{"Relating to agency."}}},
		Forms:    []dict.WiktionaryForm{},
	})
	if engOnly.Credit != CreditWiktionary || !engOnly.Found || !engOnly.DictionaryReady ||
		engOnly.Phonetics != nil || engOnly.Forms != nil ||
		!reflect.DeepEqual(engOnly.Senses, []Sense{{POS: "adj.", Means: []string{"Relating to agency."}}}) {
		t.Fatalf("english only = %+v", engOnly)
	}
}

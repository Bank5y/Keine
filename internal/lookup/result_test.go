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

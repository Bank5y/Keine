package lookup

import (
	"reflect"
	"testing"

	"github.com/Bank5y/keine/internal/dict"
)

// Seams under test:
// - Seam 3: lookup.FromWordNet and lookup.WithWordNetRelations in internal/lookup.
//   Catches: standalone WordNet result mapping (with/without OMW credit) and
//   Layer-1 result enrichment (relations + layered credit, no-op on empty).
//   Misses: PostgreSQL queries and HTTP handler orchestration.

func TestFromWordNetMapsEntryAndOMWCredit(t *testing.T) {
	e := dict.WordNetEntry{
		Kind:      dict.Word,
		Headword:  "Gave",
		Lemma:     "give",
		Phonetics: []dict.WordNetPhonetic{{Region: "uk", Symbol: "ɡɪv"}},
		Senses:    []dict.WordNetSense{{POS: "v.", Means: []string{"给", "给予", "transfer possession"}, OMW: true}},
		Forms:     []string{"gave", "given"},
		Relations: []dict.Relation{
			{Type: "synonym", Words: []string{"grant", "bestow"}},
			{Type: "antonym", Words: []string{"take"}},
		},
		HasOMW: true,
	}
	want := Result{
		Source:          SourceDict,
		Credit:          CreditWordNetOMW,
		Kind:            "word",
		Found:           true,
		DictionaryReady: true,
		Headword:        "Gave",
		Lemma:           "give",
		Phonetics:       []Phonetic{{Region: "uk", Symbol: "ɡɪv"}},
		Senses:          []Sense{{POS: "v.", Means: []string{"给", "给予", "transfer possession"}}},
		Forms:           []Form{{Name: "词形变化", Words: []string{"gave", "given"}}},
		Relations: []Relation{
			{Type: "synonym", Words: []string{"grant", "bestow"}},
			{Type: "antonym", Words: []string{"take"}},
		},
	}
	if got := FromWordNet(e); !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}

	e.HasOMW = false
	if got := FromWordNet(e); got.Credit != CreditWordNet {
		t.Errorf("without OMW credit = %q, want %q", got.Credit, CreditWordNet)
	}
}

func TestWithWordNetRelationsEnrichesLayer1AndLeavesEmptyUntouched(t *testing.T) {
	base := Result{Source: SourceDict, Credit: CreditECDICT, Kind: "word", Found: true, DictionaryReady: true, Headword: "give"}

	if got := WithWordNetRelations(base, nil); !reflect.DeepEqual(got, base) {
		t.Fatalf("empty relations mutated result: %+v", got)
	}

	rels := []dict.Relation{
		{Type: "synonym", Words: []string{"grant"}},
		{Type: "hypernym", Words: []string{"transfer"}},
	}
	got := WithWordNetRelations(base, rels)
	if got.Credit != "ECDICT（MIT）· WordNet（CC BY 4.0）" {
		t.Errorf("credit = %q", got.Credit)
	}
	wantRels := []Relation{
		{Type: "synonym", Words: []string{"grant"}},
		{Type: "hypernym", Words: []string{"transfer"}},
	}
	if !reflect.DeepEqual(got.Relations, wantRels) {
		t.Errorf("relations = %+v, want %+v", got.Relations, wantRels)
	}
}

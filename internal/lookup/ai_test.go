package lookup

import (
	"errors"
	"reflect"
	"testing"
)

// TestAModelsExplanationIsAResult: the JSON object in the reply, fenced
// or not, as the structure has it; the headword is the selection's, not
// what the model wrote.
func TestAModelsExplanationIsAResult(t *testing.T) {
	reply := "```json\n" + `{"kind": "word", "headword": "GIVE", "phonetics": [{"region": "uk", "symbol": "ɡeɪv"}, {"region": "mars", "symbol": "x"}],
	"senses": [{"pos": "v.", "means": ["给", " ", "提出"]}, {"pos": "n.", "means": []}],
	"forms": [{"name": "原形", "words": ["give"]}],
	"relations": [{"type": "synonym", "words": ["offered"]}, {"type": "rhymes", "words": ["wave"]}, {"type": "antonym", "words": []}],
	"contextual": " 在本句中指「提出」证明。", "mood": "happy"}` + "\n```"
	got, err := ParseExplanation(reply, "word", "gave")
	if err != nil {
		t.Fatal(err)
	}
	want := Result{
		Source: SourceAI, Credit: CreditAI, Kind: "word", Found: true, Headword: "gave",
		Phonetics:  []Phonetic{{Region: "uk", Symbol: "ɡeɪv"}, {Symbol: "x"}},
		Senses:     []Sense{{POS: "v.", Means: []string{"给", "提出"}}},
		Forms:      []Form{{Name: "原形", Words: []string{"give"}}},
		Relations:  []Relation{{Type: "synonym", Words: []string{"offered"}}},
		Contextual: "在本句中指「提出」证明。",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

// TestAProperNounIsAnEntity: told as one only with a name; its senses
// may be none.
func TestAProperNounIsAnEntity(t *testing.T) {
	got, err := ParseExplanation(`{"kind": "entity", "entity": {"name": "反德西特空间", "category": "物理概念", "intro": "负常曲率的时空。"}}`, "word", "AdS")
	if err != nil {
		t.Fatal(err)
	}
	if got.Kind != "entity" || got.Headword != "AdS" || !reflect.DeepEqual(got.Entity, &Entity{Name: "反德西特空间", Category: "物理概念", Intro: "负常曲率的时空。"}) {
		t.Fatalf("%+v", got)
	}
	// an entity with no name is the selection's own kind, by its senses
	got, err = ParseExplanation(`{"kind": "entity", "entity": {"name": ""}, "senses": [{"pos": "n.", "means": ["网络"]}]}`, "phrase", "neural nets")
	if err != nil || got.Kind != "phrase" || got.Entity != nil {
		t.Fatalf("%+v %v", got, err)
	}
}

// TestAnExplanationThatTellsNothingIsMalformed: not JSON, or nothing to
// show.
func TestAnExplanationThatTellsNothingIsMalformed(t *testing.T) {
	for name, reply := range map[string]string{
		"prose":        "It means to give.",
		"broken JSON":  `{"kind": "word", "senses": [`,
		"no senses":    `{"kind": "word", "senses": [{"pos": "v.", "means": [""]}]}`,
		"empty object": `{}`,
	} {
		if _, err := ParseExplanation(reply, "word", "gave"); !errors.Is(err, ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// the context alone is something to show
	if _, err := ParseExplanation(`{"contextual": "在本句中指提出。"}`, "word", "gave"); err != nil {
		t.Errorf("contextual only: %v", err)
	}
}

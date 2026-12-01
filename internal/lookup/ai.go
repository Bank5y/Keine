package lookup

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// ErrMalformed: the model's explanation is not the JSON object asked
// for, or has nothing to show.
var ErrMalformed = errors.New("the explanation is not a usable JSON object")

// relationTypes are the semantic relations a result may show.
var relationTypes = []string{"synonym", "antonym", "hypernym", "hyponym"}

// explanation is the model's reply, as the prompt asks for it.
type explanation struct {
	Kind       string     `json:"kind"`
	Phonetics  []Phonetic `json:"phonetics"`
	Senses     []Sense    `json:"senses"`
	Forms      []Form     `json:"forms"`
	Relations  []Relation `json:"relations"`
	Contextual string     `json:"contextual"`
	Entity     *Entity    `json:"entity"`
}

// ParseExplanation reads the model's explanation of a selection of the
// kind (word or phrase), shown as headword: the JSON object in the reply,
// what it leaves empty or gets wrong dropped. ErrMalformed when it is
// not one, or it tells nothing.
func ParseExplanation(reply, kind, headword string) (Result, error) {
	from, to := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	var x explanation
	if from < 0 || to < from || json.Unmarshal([]byte(reply[from:to+1]), &x) != nil {
		return Result{}, ErrMalformed
	}
	r := Result{Source: SourceAI, Credit: CreditAI, Kind: kind, Found: true, Headword: headword, Contextual: strings.TrimSpace(x.Contextual)}
	if x.Kind == "entity" && x.Entity != nil && strings.TrimSpace(x.Entity.Name) != "" {
		r.Kind = "entity"
		r.Entity = &Entity{Name: strings.TrimSpace(x.Entity.Name), Category: strings.TrimSpace(x.Entity.Category), Intro: strings.TrimSpace(x.Entity.Intro)}
	}
	for _, p := range x.Phonetics {
		if p.Symbol = strings.TrimSpace(p.Symbol); p.Symbol == "" {
			continue
		}
		if p.Region != "uk" && p.Region != "us" {
			p.Region = ""
		}
		r.Phonetics = append(r.Phonetics, p)
	}
	for _, s := range x.Senses {
		if s.Means = words(s.Means); len(s.Means) > 0 {
			r.Senses = append(r.Senses, Sense{POS: strings.TrimSpace(s.POS), Domain: strings.TrimSpace(s.Domain), Means: s.Means})
		}
	}
	for _, f := range x.Forms {
		if f.Words = words(f.Words); len(f.Words) > 0 && strings.TrimSpace(f.Name) != "" {
			r.Forms = append(r.Forms, Form{Name: strings.TrimSpace(f.Name), Words: f.Words})
		}
	}
	for _, rel := range x.Relations {
		if rel.Words = words(rel.Words); len(rel.Words) > 0 && slices.Contains(relationTypes, rel.Type) {
			r.Relations = append(r.Relations, rel)
		}
	}
	if r.Entity == nil && len(r.Senses) == 0 && r.Contextual == "" {
		return Result{}, ErrMalformed
	}
	return r, nil
}

// words is ws trimmed, the empty ones dropped.
func words(ws []string) []string {
	var out []string
	for _, w := range ws {
		if w = strings.TrimSpace(w); w != "" {
			out = append(out, w)
		}
	}
	return out
}

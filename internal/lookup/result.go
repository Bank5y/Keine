// Package lookup is what selection translation answers (#282, #275): one
// structured result whichever path told it (the local dictionary, a
// translation API or the AI), which the card renders field by field.
package lookup

import (
	"slices"
	"strings"

	"github.com/Bank5y/keine/internal/dict"
)

// Source is the path a result came by.
type Source string

const (
	SourceDict Source = "dict"
	SourceAPI  Source = "api"
	SourceAI   Source = "ai"
)

// Result is a selection told: a word's or phrase's entry, a proper noun,
// or a sentence's translation. Empty fields are not shown.
type Result struct {
	Source Source `json:"source"`
	// Credit names where the content is from, under the card.
	Credit string `json:"credit,omitempty"`
	// Kind: word, phrase, entity or sentence.
	Kind string `json:"kind"`
	// Found false: nothing to show of the selection (a word the
	// dictionary lacks, or a sentence not translated).
	Found bool `json:"found"`
	// DictionaryReady: the local dictionary is downloaded.
	DictionaryReady bool       `json:"dictionary"`
	Headword        string     `json:"headword,omitempty"`
	Lemma           string     `json:"lemma,omitempty"`
	Phonetics       []Phonetic `json:"phonetics,omitempty"`
	Senses          []Sense    `json:"senses,omitempty"`
	Forms           []Form     `json:"forms,omitempty"`
	Relations       []Relation `json:"relations,omitempty"`
	Contextual      string     `json:"contextual,omitempty"`
	Entity          *Entity    `json:"entity,omitempty"`
	Translation     string     `json:"translation,omitempty"`
	Fallback        *Fallback  `json:"fallback,omitempty"`
}

// Phonetic is a pronunciation; Region uk or us, "" when not told.
type Phonetic struct {
	Region string `json:"region,omitempty"`
	Symbol string `json:"symbol"`
}

// Sense is a part of speech's (or a domain's) meanings; Web: the web's,
// shown last, folded.
type Sense struct {
	POS    string   `json:"pos,omitempty"`
	Domain string   `json:"domain,omitempty"`
	Means  []string `json:"means"`
	Web    bool     `json:"web,omitempty"`
}

// Form is a form of the word (过去式) and the words it is.
type Form struct {
	Name  string   `json:"name"`
	Words []string `json:"words"`
}

// Relation is a semantic relation and the words in it.
type Relation struct {
	Type  string   `json:"type"`
	Words []string `json:"words"`
}

// Entity is a proper noun: its usual Chinese name ("通常不译" when it is
// not translated), what kind of thing it is, and a line on it.
type Entity struct {
	Name     string `json:"name"`
	Category string `json:"category,omitempty"`
	Intro    string `json:"intro,omitempty"`
}

// Fallback says the reader's path failed and the result is the local
// dictionary's instead: the path (ai) and why (Reason*).
type Fallback struct {
	From   Source `json:"from"`
	Reason Reason `json:"reason"`
}

// Reason is why a path fell back.
type Reason string

const (
	ReasonUnavailable Reason = "unavailable" // the site has no model for it
	ReasonCredits     Reason = "credits"     // the reader cannot afford it
	ReasonError       Reason = "error"       // the call failed
	ReasonOwnError    Reason = "own_error"   // the reader's own model failed
	ReasonNoKey       Reason = "no_key"      // the reader has not set an API key
	ReasonInvalidKey  Reason = "invalid_key" // the API key or credentials are invalid
	ReasonQuota       Reason = "quota"       // the API quota or balance is exhausted
)

// What a result's content is credited to.
const (
	CreditECDICT     = "ECDICT（MIT）"
	CreditWiktionary = "Wiktionary（CC BY-SA 4.0）"
	CreditWordNet    = "WordNet（CC BY 4.0）"
	CreditWordNetOMW = "WordNet（CC BY 4.0）· OMW"
	CreditAI         = "AI 生成"
)

// FromEntry is a dictionary entry as a result.
func FromEntry(e dict.Entry) Result {
	r := Result{Source: SourceDict, Credit: CreditECDICT, Kind: string(e.Kind), Found: true, DictionaryReady: true, Headword: e.Headword, Lemma: e.Lemma}
	if e.Phonetic != "" {
		r.Phonetics = []Phonetic{{Symbol: e.Phonetic}}
	}
	for _, s := range e.Senses {
		r.Senses = append(r.Senses, Sense{POS: s.POS, Domain: s.Domain, Means: splitMeans(s.Text), Web: s.Web})
	}
	for _, f := range e.Forms {
		r.Forms = append(r.Forms, Form{Name: f.Label, Words: []string{f.Word}})
	}
	return r
}

// FromWiktionary converts a pruned Wiktionary entry into a lookup result.
func FromWiktionary(e dict.WiktionaryEntry) Result {
	r := Result{
		Source:          SourceDict,
		Credit:          CreditWiktionary,
		Kind:            string(e.Kind),
		Found:           true,
		DictionaryReady: true,
		Headword:        e.Headword,
		Lemma:           e.Lemma,
	}
	for _, p := range e.Phonetics {
		r.Phonetics = append(r.Phonetics, Phonetic{Region: p.Region, Symbol: p.Symbol})
	}
	for _, s := range e.Senses {
		if len(s.Translations) > 0 {
			r.Senses = append(r.Senses, Sense{POS: s.POS, Means: slices.Clone(s.Translations)})
		}
		if len(s.Glosses) > 0 {
			r.Senses = append(r.Senses, Sense{POS: s.POS, Means: slices.Clone(s.Glosses)})
		}
	}
	for _, f := range e.Forms {
		r.Forms = append(r.Forms, Form{Name: f.Label, Words: slices.Clone(f.Words)})
	}
	return r
}

// FromWordNet turns a standalone WordNet lookup entry into a Result.
func FromWordNet(e dict.WordNetEntry) Result {
	credit := CreditWordNet
	if e.HasOMW {
		credit = CreditWordNetOMW
	}
	r := Result{
		Source:          SourceDict,
		Credit:          credit,
		Kind:            string(e.Kind),
		Found:           true,
		DictionaryReady: true,
		Headword:        e.Headword,
		Lemma:           e.Lemma,
	}
	for _, p := range e.Phonetics {
		r.Phonetics = append(r.Phonetics, Phonetic{Region: p.Region, Symbol: p.Symbol})
	}
	for _, s := range e.Senses {
		r.Senses = append(r.Senses, Sense{POS: s.POS, Means: slices.Clone(s.Means)})
	}
	if len(e.Forms) > 0 {
		r.Forms = []Form{{Name: "词形变化", Words: slices.Clone(e.Forms)}}
	}
	r.Relations = convertRelations(e.Relations)
	return r
}

// WithWordNetRelations enriches a Layer 1 result with Layer 2 WordNet
// semantic relations and appends WordNet attribution when relations exist.
func WithWordNetRelations(r Result, rels []dict.Relation) Result {
	if len(rels) == 0 {
		return r
	}
	r.Relations = convertRelations(rels)
	if r.Credit == "" {
		r.Credit = CreditWordNet
	} else if !strings.Contains(r.Credit, CreditWordNet) {
		if strings.HasSuffix(r.Credit, "）") {
			r.Credit = r.Credit + "· " + CreditWordNet
		} else {
			r.Credit = r.Credit + " · " + CreditWordNet
		}
	}
	return r
}

func convertRelations(rels []dict.Relation) []Relation {
	if len(rels) == 0 {
		return nil
	}
	out := make([]Relation, 0, len(rels))
	for _, rel := range rels {
		if len(rel.Words) > 0 {
			out = append(out, Relation{Type: rel.Type, Words: slices.Clone(rel.Words)})
		}
	}
	return out
}

// splitMeans splits a line of meanings at its commas and semicolons,
// those in brackets aside.
func splitMeans(text string) []string {
	var out []string
	depth, from := 0, 0
	add := func(s string) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	for i, r := range text {
		switch r {
		case '(', '（', '[', '【':
			depth++
		case ')', '）', ']', '】':
			depth = max(depth-1, 0)
		case ',', '，', ';', '；':
			if depth == 0 {
				add(text[from:i])
				from = i + len(string(r))
			}
		}
	}
	add(text[from:])
	return out
}

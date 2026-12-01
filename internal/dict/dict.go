// Package dict is the dictionary of selection translation (#258, #245,
// #238): ECDICT (MIT, https://github.com/skywind3000/ECDICT), downloaded by
// an admin and kept in Postgres, with its lemma list; and the local
// reading of a selection: a word, a phrase or a sentence.
package dict

import (
	"bufio"
	"io"
	"regexp"
	"slices"
	"strings"
)

// Kind is what a selection is, told locally without a model.
type Kind string

const (
	// Word: one word, looked up by its lemma.
	Word Kind = "word"
	// Phrase: two to five words, looked up as they are.
	Phrase Kind = "phrase"
	// Sentence: anything else, translated.
	Sentence Kind = "sentence"
)

var token = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9'’-]*$`)

// Normal is a selection as it is looked up: trimmed of space and the
// punctuation around it, on one line, lower case.
func Normal(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.ToLower(strings.Trim(s, " ,.;:!?\"'“”‘’()[]"))
}

// Shown is a selection as a card heads it: on one line, trimmed of space
// and the punctuation around it, its case kept.
func Shown(s string) string {
	return strings.Trim(strings.Join(strings.Fields(s), " "), " ,.;:!?\"'“”‘’()[]")
}

// Classify tells what a selection is: one word, two to five words, or
// else a sentence.
func Classify(s string) Kind {
	words := strings.Fields(Normal(s))
	if len(words) == 0 || len(words) > 5 {
		return Sentence
	}
	for _, w := range words {
		if !token.MatchString(w) {
			return Sentence
		}
	}
	if len(words) == 1 {
		return Word
	}
	return Phrase
}

// ReadLemmas reads ECDICT's lemma list: "lemma/frequency -> form,form",
// comments after ";". It maps each form, lower case, to its lemma.
func ReadLemmas(r io.Reader) (map[string]string, error) {
	out := map[string]string{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, ";") {
			continue
		}
		head, forms, ok := strings.Cut(line, "->")
		if !ok {
			continue
		}
		lemma := strings.ToLower(strings.TrimSpace(strings.SplitN(head, "/", 2)[0]))
		for _, f := range strings.Split(forms, ",") {
			if f = strings.ToLower(strings.TrimSpace(f)); f != "" && f != lemma {
				if _, taken := out[f]; !taken {
					out[f] = lemma
				}
			}
		}
	}
	return out, sc.Err()
}

// Lemma is a word's lemma by the list, or the word (lower case).
func Lemma(word string, lemmas map[string]string) string {
	w := Normal(word)
	if l, ok := lemmas[w]; ok {
		return l
	}
	return w
}

// Sense is a line of a dictionary translation: a part of speech's senses
// ("n."), or a domain's ("[计]"); Web: the web's, which comes last, folded.
type Sense struct {
	POS    string `json:"pos,omitempty"`
	Domain string `json:"domain,omitempty"`
	Text   string `json:"text"`
	Web    bool   `json:"web,omitempty"`
}

var (
	posPrefix    = regexp.MustCompile(`^([a-z]{1,5}\.(?:\s*[a-z]{1,5}\.)?|[a-z]{1,4})\s+`)
	domainPrefix = regexp.MustCompile(`^\[([^\]]+)\]\s*`)
)

// ReadSenses reads ECDICT's translation field, its lines split at "\n"
// (written as the two characters): the domain senses first, as a paper's
// reader wants them; then those of each part of speech, as they come;
// then the web's.
func ReadSenses(translation string) []Sense {
	var domains, rest, web []Sense
	for _, line := range strings.Split(strings.ReplaceAll(translation, `\n`, "\n"), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if m := domainPrefix.FindStringSubmatch(line); m != nil {
			s := Sense{Domain: m[1], Text: strings.TrimSpace(line[len(m[0]):])}
			if s.Domain == "网络" {
				s.Web = true
				web = append(web, s)
			} else {
				domains = append(domains, s)
			}
			continue
		}
		if m := posPrefix.FindStringSubmatch(line); m != nil {
			rest = append(rest, Sense{POS: strings.TrimSpace(m[1]), Text: strings.TrimSpace(line[len(m[0]):])})
			continue
		}
		rest = append(rest, Sense{Text: line})
	}
	return slices.Concat(domains, rest, web)
}

// Form is a form of a word: what it is, and the word.
type Form struct {
	Label string `json:"label"`
	Word  string `json:"word"`
}

var formLabels = []struct{ key, label string }{
	{"p", "过去式"}, {"d", "过去分词"}, {"i", "现在分词"}, {"3", "第三人称单数"}, {"s", "复数"}, {"r", "比较级"}, {"t", "最高级"},
}

// ReadForms reads ECDICT's exchange field ("p:gave/d:given"), in a set
// order; the lemma (0) and what form the word itself is (1) are not forms.
func ReadForms(exchange string) []Form {
	by := map[string]string{}
	for _, part := range strings.Split(exchange, "/") {
		if k, v, ok := strings.Cut(part, ":"); ok {
			by[k] = v
		}
	}
	var out []Form
	for _, f := range formLabels {
		if w := by[f.key]; w != "" {
			out = append(out, Form{Label: f.label, Word: w})
		}
	}
	return out
}

// formOnly tells an entry that only names its word as a form of another
// ("give的过去式"), which is looked up by its lemma instead.
var formOnly = regexp.MustCompile(`的(名词)?(过去式|过去分词|现在分词|复数|第三人称单数|比较级|最高级)`)

// lemmaOf is the lemma an entry's exchange names (0:give), "" for none.
func lemmaOf(exchange string) string {
	for _, part := range strings.Split(exchange, "/") {
		if k, v, ok := strings.Cut(part, ":"); ok && k == "0" {
			return strings.ToLower(v)
		}
	}
	return ""
}

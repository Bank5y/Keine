// Package bm25 ranks passages of text against a text with BM25 (ADR
// 0015): what a course's passages and a paper's sections are recalled by.
package bm25

import (
	"math"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// BM25's parameters (#223).
const (
	k1 = 1.5
	b  = 0.75
)

// Index is a list of passages with their words counted.
type Index struct {
	docs   []doc
	df     map[string]int
	avgLen float64
}

type doc struct {
	terms  map[string]int
	length int
}

// New counts the words of passages, in order.
func New(passages []string) Index {
	x := Index{docs: make([]doc, len(passages)), df: map[string]int{}}
	total := 0
	for i, p := range passages {
		terms := map[string]int{}
		words := Terms(p)
		for _, w := range words {
			terms[w]++
		}
		for w := range terms {
			x.df[w]++
		}
		x.docs[i] = doc{terms, len(words)}
		total += len(words)
	}
	if len(passages) > 0 {
		x.avgLen = float64(total) / float64(len(passages))
	}
	return x
}

// Hit is a passage, by its place in the index, and its score.
type Hit struct {
	Doc   int
	Score float64
}

// Rank scores every passage against text (each of its terms counted
// once), best first, ties in index order; passages that share no term
// with it are left out.
func (x Index) Rank(text string) []Hit {
	query := map[string]bool{}
	for _, w := range Terms(text) {
		query[w] = true
	}
	n := float64(len(x.docs))
	var hits []Hit
	for i, d := range x.docs {
		score := 0.0
		for w := range query {
			tf := float64(d.terms[w])
			if tf == 0 {
				continue
			}
			df := float64(x.df[w])
			idf := math.Log(1 + (n-df+0.5)/(df+0.5))
			score += idf * tf * (k1 + 1) / (tf + k1*(1-b+b*float64(d.length)/x.avgLen))
		}
		if score > 0 {
			hits = append(hits, Hit{i, score})
		}
	}
	slices.SortStableFunc(hits, func(a, b Hit) int {
		switch {
		case a.Score > b.Score:
			return -1
		case a.Score < b.Score:
			return 1
		}
		return 0
	})
	return hits
}

// Terms are the words BM25 counts in s, normalized (NFKC, lower case):
// runs of Chinese, Japanese or Korean characters as overlapping pairs of
// characters (a lone character as itself), other letters and digits as
// words.
func Terms(s string) []string {
	var out []string
	var run []rune
	cjk := false
	flush := func() {
		switch {
		case len(run) == 0:
		case !cjk:
			out = append(out, string(run))
		case len(run) == 1:
			out = append(out, string(run))
		default:
			for i := 0; i+1 < len(run); i++ {
				out = append(out, string(run[i:i+2]))
			}
		}
		run = run[:0]
	}
	for _, r := range strings.ToLower(norm.NFKC.String(s)) {
		isCJK := unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
		word := isCJK || unicode.IsLetter(r) || unicode.IsDigit(r)
		if !word || isCJK != cjk {
			flush()
		}
		if word {
			cjk = isCJK
			run = append(run, r)
		}
	}
	flush()
	return out
}

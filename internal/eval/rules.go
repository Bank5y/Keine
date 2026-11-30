package eval

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/Bank5y/keine/internal/assistant"
)

// The hard rules: an analysis that fails any of them is a hard failure,
// of which there must be none.
const (
	// RuleServer: the server's own check (three parts, no heading, no
	// link, one diagram of an allowed kind, no raw tool call markup…).
	RuleServer = "server_check"
	// RuleMermaid: a diagram mermaid's own parser cannot parse.
	RuleMermaid = "mermaid_parses"
	// RuleLanguage: the title is not in the language of the lesson.
	RuleLanguage       = "title_language"
	RuleMustInclude    = "must_include"
	RuleMustNotInclude = "must_not_include"
	// RuleCase: the case no longer matches the course (the course, lesson
	// or selection is gone, or the course has a newer version), so stale
	// cases get rewritten.
	RuleCase = "case_valid"
	// RuleRun: the run did not end with an answer (the model failing, a
	// timeout).
	RuleRun = "run_completes"
	// RuleReply: a reply of the dialogue breaks what the follow-up prompt
	// asks (a link, SVG, raw tool call markup, a diagram not allowed).
	RuleReply = "reply_check"
	// RuleNarration: a reply talks about the document or the course instead
	// of answering («本文档», «基于本讲»).
	RuleNarration = "no_meta_narration"
	// RuleLinkCourse: the linking step named a section it was not offered.
	RuleLinkCourse = "link_course_candidates"
	// RuleMustNotLink: the turn linked a concept the case says it must not.
	RuleMustNotLink = "must_not_link"
	// RuleCitation: a reply cites a number it was not offered (ADR 0013):
	// none of the sources of its chain or of its own searches.
	RuleCitation = "citations_offered"
	// RuleKind: the analysis named a selection kind other than the case's
	// (#233).
	RuleKind = "selection_kind"
	// RuleOverDefense: a contextual concept's explanation guards against
	// the course's analogy (过度防御: where it breaks, what it is not)
	// instead of explaining it (#233).
	RuleOverDefense = "no_over_defense"
	// RuleSearchFirst: a standalone entity was answered without a search,
	// on a model that can search (#233).
	RuleSearchFirst = "standalone_searched"
)

// overDefense is what an explanation says when it guards against an
// analogy rather than explaining it.
var overDefense = []string{"不成立", "不完全成立", "并不等同", "不完全等同", "别误以为", "不要误解", "容易误解"}

// Failure is a hard rule an analysis or a turn after it broke, and how.
type Failure struct {
	// Turn is the turn of a follow-up case that broke it, from 1; 0 for
	// the analysis.
	Turn   int    `json:"turn,omitempty"`
	Rule   string `json:"rule"`
	Detail string `json:"detail"`
}

// MermaidParser parses diagrams with mermaid's own parser: an error for
// each diagram that does not parse (nil for one that does), or err when
// the parser could not be run.
type MermaidParser interface {
	Parse(diagrams []string) (errs []error, err error)
}

// Check judges a finished answer by the hard rules: raw is what the model
// wrote, lesson the lesson's text.
func Check(raw string, c Case, lesson string, mermaid MermaidParser) []Failure {
	var out []Failure
	a, problems := assistant.CheckAnalysis(raw)
	for _, p := range problems {
		out = append(out, Failure{Rule: RuleServer, Detail: p})
	}
	out = append(out, parseDiagrams(a.Explanation, mermaid)...)
	if title := strings.TrimSpace(a.Title); title != "" && !titleFollows(title, c.Quote, lesson) {
		out = append(out, Failure{Rule: RuleLanguage, Detail: fmt.Sprintf("正文是%s, 标题不是", languageName(chinese(prose(lesson))))})
	}
	kind := assistant.AnswerKind(raw)
	if c.SelectionKind != "" && kind != c.SelectionKind {
		out = append(out, Failure{Rule: RuleKind, Detail: fmt.Sprintf("类别是 %s, 用例是 %s", kind, c.SelectionKind)})
	}
	if kind == assistant.KindContextual {
		for _, w := range overDefense {
			if strings.Contains(a.Explanation, w) {
				out = append(out, Failure{Rule: RuleOverDefense, Detail: "出现了「" + w + "」"})
			}
		}
	}
	return append(out, keywords(a.Title+"\n"+a.Concept+"\n"+a.Explanation, c.MustInclude, c.MustNotInclude)...)
}

// narration is what a reply of the dialogue says when it talks about the
// document or the course rather than answering.
var narration = []string{"本文档", "这份文档", "本课程中", "基于本讲", "根据本讲"}

// CheckReply judges a reply of the dialogue by the hard rules.
func CheckReply(reply string, t Turn, mermaid MermaidParser) []Failure {
	var out []Failure
	for _, p := range assistant.CheckReply(reply) {
		out = append(out, Failure{Rule: RuleReply, Detail: p})
	}
	out = append(out, parseDiagrams(reply, mermaid)...)
	for _, w := range narration {
		if strings.Contains(reply, w) {
			out = append(out, Failure{Rule: RuleNarration, Detail: "出现了「" + w + "」"})
		}
	}
	return append(out, keywords(reply, t.MustInclude, t.MustNotInclude)...)
}

// CheckCitations judges the numbers a reply cites by those it was offered.
func CheckCitations(reply string, offered []int) []Failure {
	var out []Failure
	for _, n := range assistant.Cited(reply) {
		if !slices.Contains(offered, n) {
			out = append(out, Failure{Rule: RuleCitation, Detail: fmt.Sprintf("引用了没有的编号 [%d]", n)})
		}
	}
	return out
}

func parseDiagrams(md string, mermaid MermaidParser) []Failure {
	diagrams := assistant.MermaidBlocks(md)
	if len(diagrams) == 0 {
		return nil
	}
	var out []Failure
	errs, err := mermaid.Parse(diagrams)
	if err != nil {
		out = append(out, Failure{Rule: RuleMermaid, Detail: "mermaid 的解析器没有运行: " + err.Error()})
	}
	for i, e := range errs {
		if e != nil {
			out = append(out, Failure{Rule: RuleMermaid, Detail: fmt.Sprintf("第 %d 张图: %s", i+1, firstLine(e.Error()))})
		}
	}
	return out
}

func keywords(text string, must, mustNot []string) []Failure {
	var out []Failure
	text = strings.ToLower(text)
	for _, k := range must {
		if !strings.Contains(text, strings.ToLower(k)) {
			out = append(out, Failure{Rule: RuleMustInclude, Detail: "没有「" + k + "」"})
		}
	}
	for _, k := range mustNot {
		if strings.Contains(text, strings.ToLower(k)) {
			out = append(out, Failure{Rule: RuleMustNotInclude, Detail: "出现了「" + k + "」"})
		}
	}
	return out
}

// chinese tells whether a text is mostly Chinese: at least a third of its
// letters are Han.
func chinese(s string) bool {
	han, letters := 0, 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
			letters++
		case unicode.IsLetter(r):
			letters++
		}
	}
	return letters > 0 && han*3 >= letters
}

func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

var inlineCode = regexp.MustCompile("`[^`\\n]*`")

// prose is a lesson's text without its code, whose language is not the
// lesson's.
func prose(md string) string {
	var b strings.Builder
	fence := ""
	for _, line := range strings.Split(md, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case fence != "":
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
		case strings.HasPrefix(t, "```"), strings.HasPrefix(t, "~~~"):
			fence = t[:3]
		default:
			b.WriteString(inlineCode.ReplaceAllString(line, ""))
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// titleFollows tells whether a title is in the lesson's language, which
// its prose tells. In a Chinese lesson a title with no Han may only be the
// selected term as it is written; in any other, a title has no Han.
func titleFollows(title, quote, lesson string) bool {
	if chinese(prose(lesson)) {
		return hasHan(title) || strings.EqualFold(strings.TrimSpace(quote), title)
	}
	return !hasHan(title)
}

func languageName(zh bool) string {
	if zh {
		return "中文"
	}
	return "外文"
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

package paper

import (
	"bytes"
	"compress/gzip"
	"io"
	"regexp"
	"strings"
	"testing"
)

func page(t *testing.T, name string) []byte {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(readFixture(t, "html/"+name+".html.gz")))
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func clean(t *testing.T, name string) Doc {
	t.Helper()
	d, err := Clean(page(t, name), func(n string) string { return "/files/" + n })
	if err != nil {
		t.Fatal(err)
	}
	return d
}

var sentenceSpan = regexp.MustCompile(`<span class="ltx_s" data-s="([^"]+)">`)

// sentencesOf is the text of each marked sentence, by id.
func sentencesOf(t *testing.T, d Doc) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, m := range sentenceSpan.FindAllStringSubmatchIndex(d.HTML, -1) {
		id := d.HTML[m[2]:m[3]]
		rest := d.HTML[m[1]:]
		depth, i := 1, 0
		for depth > 0 && i < len(rest) {
			switch {
			case strings.HasPrefix(rest[i:], "<span"):
				depth++
			case strings.HasPrefix(rest[i:], "</span>"):
				depth--
			}
			i++
		}
		out[id] = stripTags(rest[:i-1])
	}
	return out
}

var tags = regexp.MustCompile(`<[^>]*>`)

func stripTags(s string) string {
	return strings.Join(strings.Fields(tags.ReplaceAllString(s, "")), " ")
}

func titles(secs []Section) []string {
	var out []string
	for _, s := range secs {
		out = append(out, strings.TrimSpace(s.Number+" "+s.Title))
	}
	return out
}

func TestCleanReAct(t *testing.T) {
	d := clean(t, "react-v3")
	want := []string{"摘要", "1 Introduction", "2 ReAct: Synergizing Reasoning + Acting", "3 Knowledge-Intensive Reasoning Tasks",
		"4 Decision Making Tasks", "5 Related Work", "6 Conclusion", "参考文献", "Appendix A Additional Results",
		"Appendix B Experiment Details", "Appendix C Prompts", "Appendix D Trajectories", "Appendix E More Analysis"}
	if got := titles(d.Outline); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("outline:\n%q\nwant\n%q", got, want)
	}
	if got := titles(d.Outline[3].Children); strings.Join(got, "|") != "3.1 Setup|3.2 Methods|3.3 Results and Observations" {
		t.Errorf("subsections of 3: %q", got)
	}
	if d.Outline[1].ID != "S1" || d.Outline[3].Children[0].ID != "S3.SS1" || d.Outline[7].Kind != "bibliography" {
		t.Errorf("ids/kinds: %+v", d.Outline)
	}
	if len(d.Assets) != 6 || d.Assets[0] != (Asset{Src: "2210.03629v3/teaser-new.svg", Name: "img1.svg"}) {
		t.Errorf("assets: %v", d.Assets)
	}
	if !strings.Contains(d.HTML, `<img src="/files/img1.svg"`) || strings.Contains(d.HTML, "<object") {
		t.Error("the SVG figure is not an image of a stored file")
	}
	ss := sentencesOf(t, d)
	if len(ss) != d.Sentences || d.Sentences < 250 {
		t.Errorf("%d sentences marked, %d counted", len(ss), d.Sentences)
	}
	if got := ss["S1.p1.1.s2"]; got != "Consider the example of cooking up a dish in the kitchen." {
		t.Errorf("S1.p1.1.s2 = %q", got)
	}
	held := 0
	for id, text := range ss {
		for _, a := range []string{"e.g.", "i.e.", "et al.", "Fig.", "Eq.", "Sec.", "vs."} {
			if strings.HasSuffix(text, " "+a) || strings.HasSuffix(text, "("+a) {
				t.Errorf("%s ends at %q: %q", id, a, text)
			}
		}
		if strings.Contains(text, "(e.g. chain-of-thought prompting) and acting (e.g. action plan generation)") {
			held++
		}
	}
	if held != 1 {
		t.Errorf("the abstract's first sentence is split at e.g. (%d whole)", held)
	}
}

func TestCleanLooseAndSectionless(t *testing.T) {
	prl := clean(t, "prl-1903.05678")
	if got := titles(prl.Outline); got[0] != "摘要" || got[1] != "正文" || got[2] != "I Acknowledgments" || got[3] != "参考文献" || got[4] != "II Supplementary Material" {
		t.Errorf("PRL outline: %q", got)
	}
	if len(prl.Assets) != 11 {
		t.Errorf("PRL assets: %d", len(prl.Assets))
	}
	old := clean(t, "ar5iv-hep-th-9711200")
	if got := titles(old.Outline); len(got) != 1 || got[0] != "正文" || old.Sentences < 500 {
		t.Errorf("sectionless outline: %q, %d sentences", got, old.Sentences)
	}
}

func TestCleanIsStable(t *testing.T) {
	a, b := clean(t, "react-v3"), clean(t, "react-v3")
	if a.HTML != b.HTML {
		t.Error("the same page cleaned twice differs")
	}
}

func TestCleanKeepsNothingThatRuns(t *testing.T) {
	evil := `<html><body><nav class="ltx_TOC">toc</nav><article class="ltx_document" onload="x()">
<script>alert(1)</script><style>p{}</style>
<section id="S1" class="ltx_section"><h2 class="ltx_title"><span class="ltx_tag">1 </span>Intro</h2>
<div class="ltx_para" id="S1.p1"><p class="ltx_p" id="S1.p1.1" style="color:red" onclick="x()">See <a href="javascript:alert(1)">this</a> and <a href="#bib.bib1" class="ltx_ref">[1]</a>.
<img src="x.png" onerror="x()"><iframe src="https://evil"></iframe><button>b</button>
<math alttext="h_t" display="inline" onmouseover="x()"><semantics><mi>h</mi><annotation-xml><svg onload="x()"></svg></annotation-xml><annotation encoding="application/x-tex">h_t</annotation></semantics></math></p></div>
<svg><script>alert(1)</script><use href="#x"/><g onclick="x()"><path d="M0 0"/></g></svg>
<custom-el>kept text</custom-el><object data="x.swf"></object>
<p class="ltx_p"><math class="ltx_Math ltx_math_unparsed" alttext="\\setmathfont{x}"><mi>x</mi></math> and <span class="ltx_ERROR undefined">\\foo</span>.</p>
</section></article></body></html>`
	d, err := Clean([]byte(evil), func(n string) string { return "/files/" + n })
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"<script", "alert", "onload", "onclick", "onerror", "onmouseover", "style=", "<iframe", "<button", "javascript:", "<nav", "<use", "annotation-xml", "<object", "custom-el", "toc"} {
		if strings.Contains(d.HTML, bad) {
			t.Errorf("kept %q:\n%s", bad, d.HTML)
		}
	}
	for _, good := range []string{`href="#bib.bib1"`, `<img src="/files/img1.png"`, `alttext="h_t"`, "kept text", `data-s="S1.p1.1.s1"`,
		`<code class="ltx_tex" title="此处公式转换失败，显示 TeX 原文">$\\setmathfont{x}$</code>`, `<span class="ltx_ERROR" title="此处转换失败">`} {
		if !strings.Contains(d.HTML, good) {
			t.Errorf("lost %q:\n%s", good, d.HTML)
		}
	}
	if _, err := Clean([]byte("<html><body><p>no paper</p></body></html>"), nil); err != ErrNoDocument {
		t.Errorf("not a paper: %v", err)
	}
}

func TestSplitSentences(t *testing.T) {
	cases := map[string][]string{
		"We use e.g. this one. Next one.":           {"We use e.g. this one. ", "Next one."},
		"As Fig. 3 shows, it works. Done.":          {"As Fig. 3 shows, it works. ", "Done."},
		"Smith et al. (2019) showed x. Then we go.": {"Smith et al. (2019) showed x. ", "Then we go."},
		"Two cases: (a) one. (b) two.":              {"Two cases: (a) one. (b) two."},
		"Tools, data, etc. They help.":              {"Tools, data, etc. ", "They help."},
		"Tools, data, etc. are kept.":               {"Tools, data, etc. are kept."},
		"It is final. Not al. done.":                {"It is final. ", "Not al. done."},
	}
	for in, want := range cases {
		var got []string
		start := 0
		for _, end := range splitSentences(in) {
			got = append(got, in[start:end])
			start = end
		}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%q -> %q; want %q", in, got, want)
		}
	}
}

// A table LaTeXML lays out in spans inside a paragraph (ReAct's C.1
// prompts) is no part of a sentence: the text around it is, and a cell's
// own paragraph is one of its own; a label cell with none is no sentence.
func TestCleanTableInParagraphIsNoSentence(t *testing.T) {
	page := `<html><body><article class="ltx_document"><section id="S1" class="ltx_section">
<p id="S1.p1" class="ltx_p ltx_minipage">Hotpot QA Prompts
<span class="ltx_tabular"><span class="ltx_tr"><span class="ltx_td">Question</span><span class="ltx_td"><span class="ltx_inline-block"><span class="ltx_p">What is it? It is.</span></span></span></span></span>
That was all<span class="ltx_note ltx_role_footnote"><span class="ltx_note_outer"><span class="ltx_note_content"><span class="ltx_p">A note.</span></span></span></span>. Done.</p></section></article></body></html>`
	d, err := Clean([]byte(page), func(n string) string { return "/files/" + n })
	if err != nil {
		t.Fatal(err)
	}
	ss := sentencesOf(t, d)
	want := map[string]string{"S1.p1.s1": "Hotpot QA Prompts", "S1.p1.s2": "That was allA note..", "S1.p1.s3": "Done.", "S1.p1.p1.s1": "What is it?", "S1.p1.p1.s2": "It is."}
	if len(ss) != len(want) {
		t.Errorf("sentences: %q", ss)
	}
	for id, text := range want {
		if ss[id] != text {
			t.Errorf("%s = %q, want %q", id, ss[id], text)
		}
	}
	react := clean(t, "react-v3")
	for id, text := range sentencesOf(t, react) {
		if strings.Contains(text, "Question") && strings.Contains(text, "Answer") {
			t.Errorf("%s holds a prompt table: %.80q", id, text)
		}
	}
}

// A box of paragraphs in a paragraph that is no table (an old paper's
// title, set in an inline block) is still read as a sentence.
func TestCleanBoxInParagraphIsASentence(t *testing.T) {
	ss := sentencesOf(t, clean(t, "ar5iv-hep-th-9711200"))
	found := false
	for _, text := range ss {
		if strings.Contains(text, "The Large N Limit of Superconformal field theories and supergravity") {
			found = true
		}
	}
	if !found {
		t.Error("the title in its box is no sentence")
	}
}

// A colour the paper gives its text (Reflexion's green ✓ and red ✗) is
// kept, as LaTeXML's own property, and nothing else of the style: a grey
// (black in the paper, unreadable on a dark page) or a colour not in hex
// goes, as does a style that tries more.
func TestCleanKeepsTextColour(t *testing.T) {
	page := `<html><body><article class="ltx_document"><section id="S1" class="ltx_section">
<table class="ltx_tabular"><tr class="ltx_tr">
<td class="ltx_td"><span class="ltx_text" id="a" style="font-size:90%;--ltx-fg-color:#24D624;">✓</span></td>
<td class="ltx_td"><span class="ltx_text" id="b" style="color:#EB1E1E">✗</span></td>
<td class="ltx_td"><span class="ltx_text" id="c" style="--ltx-fg-color:#000000;">black</span></td>
<td class="ltx_td"><span class="ltx_text" id="d" style="color:red">named</span></td>
<td class="ltx_td"><span class="ltx_text" id="e" style="--ltx-fg-color:#24D624;background:url(x)">more</span></td>
<td class="ltx_td"><span class="ltx_text" id="f" style="--ltx-fg-color:#24D624);x:y">bad</span></td>
<td class="ltx_td"><span class="ltx_text" id="g" style="color:#1g2g3g">bad</span></td>
</tr></table></section></article></body></html>`
	d, err := Clean([]byte(page), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, good := range []string{`id="a" style="--ltx-fg-color:#24d624"`, `id="b" style="--ltx-fg-color:#eb1e1e"`} {
		if !strings.Contains(d.HTML, good) {
			t.Errorf("lost %q:\n%s", good, d.HTML)
		}
	}
	if n := strings.Count(d.HTML, "style="); n != 3 {
		t.Errorf("%d styles kept, want 3 (a, b, e's colour):\n%s", n, d.HTML)
	}
	for _, bad := range []string{"url(", "font-size", "x:y", "#000000", "red"} {
		if strings.Contains(d.HTML, bad) {
			t.Errorf("kept %q:\n%s", bad, d.HTML)
		}
	}
}

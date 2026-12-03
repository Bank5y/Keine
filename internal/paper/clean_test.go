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
<p class="ltx_p"><math class="ltx_Math ltx_math_unparsed" alttext="\\setmathfont{x}"><merror class="ltx_ERROR undefined"><mtext>\\setmathfont</mtext></merror><mi>x</mi></math> and <span class="ltx_ERROR undefined">\\foo</span>.</p>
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
		// a line break in the paper's source is no sentence end (HAT's appendix)
		"For the reader\nfamiliar with it, it is easy. Next one.": {"For the reader\nfamiliar with it, it is easy. ", "Next one."},
		"It ends here.\nThe next one starts.":                     {"It ends here.\n", "The next one starts."},
		"Over two\r\nlines.":                                      {"Over two\r\nlines."},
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

// A background the paper sets (Coordination Avoidance's \rowcolor on its
// ℐ-confluent rows) is kept once, on the row, not again on each cell's
// text: a grey as a shade a dark page can draw lighter, a colour as
// itself; white, or a colour not in hex, goes.
func TestCleanKeepsBackground(t *testing.T) {
	page := `<html><body><article class="ltx_document"><section id="S1" class="ltx_section">
<table class="ltx_tabular">
<tr class="ltx_tr" id="r1" style="--ltx-bg-color:#EBEBEB;"><td class="ltx_td" id="c1"><span class="ltx_text" id="t1" style="font-size:70%;--ltx-bg-color:#EBEBEB;">Yes</span></td></tr>
<tr class="ltx_tr" id="r2"><td class="ltx_td" id="c2" style="background-color:#FFFF99"><span class="ltx_text" id="t2" style="--ltx-bg-color:#ffff99">hi</span></td></tr>
<tr class="ltx_tr" id="r3"><td class="ltx_td"><span class="ltx_text" id="t3" style="--ltx-bg-color:#000000;--ltx-fg-color:#FFFFFF">inverse</span></td>
<td class="ltx_td"><span class="ltx_text" id="t4" style="--ltx-bg-color:#FFFFFF">white</span></td>
<td class="ltx_td"><span class="ltx_text" id="t5" style="--ltx-bg-color:gray">named</span></td></tr>
</table></section></article></body></html>`
	d, err := Clean([]byte(page), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, good := range []string{`id="r1" style="--ltx-bg-shade:7%"`, `id="c2" style="--ltx-bg-color:#ffff99"`, `id="t3" style="--ltx-bg-shade:30%"`} {
		if !strings.Contains(d.HTML, good) {
			t.Errorf("lost %q:\n%s", good, d.HTML)
		}
	}
	if n := strings.Count(d.HTML, "style="); n != 3 {
		t.Errorf("%d styles kept, want 3 (r1, c2, t3):\n%s", n, d.HTML)
	}
}

// A formula LaTeXML could not parse but set all the same (an unbalanced
// bracket in Coordination Avoidance's appendix) is drawn, the OPEN it puts
// for the missing bracket left out (from a parsed one's too); its size, the paper's \footnotesize,
// goes with the text's, a \big bracket's stays.
func TestCleanDrawsAnUnparsedFormula(t *testing.T) {
	page := `<html><body><article class="ltx_document"><section id="S1" class="ltx_section"><div class="ltx_para"><p class="ltx_p">
<span style="font-size:70%;">but </span><math id="m1" class="ltx_math_unparsed" alttext="I(S_{1})\sqcup S_{2})" display="inline"><semantics><mrow><mo fence="true" rspace="0em">OPEN</mo><mi mathsize="0.700em">I</mi><mo maxsize="0.700em" minsize="0.700em">(</mo><mo maxsize="1.200em" minsize="1.200em">)</mo><mo>OPEN</mo></mrow><annotation encoding="application/x-tex">x</annotation></semantics></math>
<math id="m2" class="ltx_Math" alttext="a)" display="inline"><mrow><mi>a</mi><mo fence="true" lspace="0em">CLOSE</mo></mrow></math>.</p></div></section></article></body></html>`
	d, err := Clean([]byte(page), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, good := range []string{`<math id="m1" class="ltx_math_unparsed"`, `<mi>I</mi>`, `<mo>(</mo>`, `<mo maxsize="1.200em" minsize="1.200em">)</mo>`, `<mo>OPEN</mo>`} {
		if !strings.Contains(d.HTML, good) {
			t.Errorf("lost %q:\n%s", good, d.HTML)
		}
	}
	for _, bad := range []string{`fence="true"`, "0.700em", "ltx_tex", "CLOSE"} {
		if strings.Contains(d.HTML, bad) {
			t.Errorf("kept %q:\n%s", bad, d.HTML)
		}
	}
}

// An equation set as a table is put in a box of its own, which scrolls it
// when it is wider than the column; a group's rows, also ltx_equation,
// stay in their table.
func TestCleanBoxesEquations(t *testing.T) {
	page := `<html><body><article class="ltx_document"><section id="S1" class="ltx_section"><div class="ltx_para" id="S1.p1"><p class="ltx_p" id="S1.p1.1">Consider:</p>
<table id="E1" class="ltx_equation ltx_eqn_table"><tbody><tr class="ltx_equation ltx_eqn_row"><td class="ltx_eqn_cell"><math alttext="x"><mi>x</mi></math></td></tr></tbody></table>
<table id="EG1" class="ltx_equationgroup ltx_eqn_align ltx_eqn_table"><tbody id="E2"><tr class="ltx_equation ltx_eqn_row"><td class="ltx_eqn_cell"><math alttext="y"><mi>y</mi></math></td></tr></tbody></table>
</div></section></article></body></html>`
	d, err := Clean([]byte(page), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, good := range []string{`<div class="ltx_eqn_scroll"><table id="E1"`, `<div class="ltx_eqn_scroll"><table id="EG1"`, `<tbody id="E2"><tr class="ltx_equation ltx_eqn_row">`} {
		if !strings.Contains(d.HTML, good) {
			t.Errorf("lost %q:\n%s", good, d.HTML)
		}
	}
	if n := strings.Count(d.HTML, "ltx_eqn_scroll"); n != 2 {
		t.Errorf("%d boxes, want 2:\n%s", n, d.HTML)
	}
}

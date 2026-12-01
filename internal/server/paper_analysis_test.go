package server_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/paper"
)

// paperQuote is a selection of ReAct's section 2 that cites PaLM, as the
// reader's browser would send it.
func paperQuote(t *testing.T, c *client, id int) map[string]any {
	t.Helper()
	html := c.mustOK(c.do("GET", fmt.Sprintf("/api/papers/%d/text", id), nil)).json()["text"].(map[string]any)["html"].(string)
	text := paper.TextOf(html)
	at := strings.Index(text, "a frozen large language model, PaLM-540B")
	return map[string]any{"quote": text[at : at+120], "prefix": text[at-30 : at], "suffix": text[at+120 : at+150]}
}

func TestAnalysisOfAPaperReadsItsSectionThenPinsAndConverses(t *testing.T) {
	t.Parallel()
	// the analysis reads the section on the experiments, then answers; the
	// follow-up searches the paper
	m := newScriptedModel(
		toolStep([]assistant.ToolCall{call("read_section", map[string]any{"section": "S3.SS1"})}),
		texts(goodAnswer),
		toolStep([]assistant.ToolCall{call("search_paper", map[string]any{"query": "ALFWorld"})}),
		texts("ALFWorld 是一个文本游戏环境。"),
	)
	a := aiApp(t, m)
	bob := a.user("bob")
	id := int(addPaper(t, bob, "2210.03629")["id"].(float64))
	waitText(t, bob, float64(id), "ready")
	q := paperQuote(t, bob, id)

	events, r := postEvents(t, bob, fmt.Sprintf("/api/papers/%d/analysis", id), q)
	expectStatus(t, r, http.StatusOK)
	done := lastEvent(t, events)
	if done.name != "done" {
		t.Fatalf("analysis ended with %+v", done)
	}
	calls := m.calls()
	ctx := calls[0].Messages[1].Content
	order := []string{"## 论文信息", "论文：ReAct: Synergizing Reasoning and Acting in Language Models", "作者：Shunyu Yao", "分类：cs.CL cs.AI cs.LG",
		"## 节目录", "[S1] 1 Introduction", "  [S3.SS1] 3.1 Setup",
		"## 选中的原文", "位置：2 ReAct: Synergizing Reasoning + Acting（[S2]）",
		"## 选中处所在的节", "<selected>a frozen large language model", "选中处引用的参考文献：", "Chowdhery"}
	at := 0
	for _, want := range order {
		i := strings.Index(ctx[at:], want)
		if i < 0 {
			t.Fatalf("context lacks %q after %d:\n%s", want, at, ctx[:min(len(ctx), 2000)])
		}
		at += i + len(want)
	}
	if strings.Contains(ctx, "## 课程信息") || !strings.Contains(calls[0].Messages[0].Content, "read_section") {
		t.Error("a paper's analysis is read as a course's")
	}
	if got := calls[1].Messages[len(calls[1].Messages)-1].Content; !strings.Contains(got, "# 3.1 Setup") {
		t.Errorf("read_section gave %.120q", got)
	}

	pinned := bob.do("POST", fmt.Sprintf("/api/papers/%d/explorations", id), map[string]any{"analysisId": done.data["analysisId"]})
	expectStatus(t, pinned, http.StatusCreated)
	exp := int(pinned.json()["id"].(float64))
	list := bob.mustOK(bob.do("GET", fmt.Sprintf("/api/papers/%d/explorations", id), nil)).list("explorations")
	if len(list) != 1 || list[0].(map[string]any)["range"] == nil {
		t.Fatalf("explorations: %v", list)
	}
	d := detail(t, bob, exp)
	if d["paperId"].(float64) != float64(id) || d["paperTitle"] != "ReAct: Synergizing Reasoning and Acting in Language Models" || d["courseId"].(float64) != 0 {
		t.Errorf("detail: %v", d)
	}
	// the same selection cannot be analysed again: it is an exploration's
	_, r = postEvents(t, bob, fmt.Sprintf("/api/papers/%d/analysis", id), q)
	expectError(t, r, http.StatusConflict, "overlap")

	kept, _ := ask(t, bob, exp, firstTurn(t, bob, exp), "ALFWorld 是什么？")
	if kept["reply"] != "ALFWorld 是一个文本游戏环境。" {
		t.Errorf("reply: %v", kept)
	}
	follow := m.calls()[2].Messages
	if !strings.Contains(follow[0].Content, "read_section") || strings.Contains(follow[0].Content, "read_lesson") {
		t.Error("the follow-up is not told of the paper tools")
	}
	if bg := follow[1].Content; !strings.Contains(bg, "## 论文信息") || !strings.Contains(bg, "## 选中的原文") || strings.Contains(bg, "## 选中处所在的节") {
		t.Errorf("background: %.300q", bg)
	}
	if got := m.calls()[3].Messages[len(m.calls()[3].Messages)-1].Content; !strings.Contains(got, "[S4]") {
		t.Errorf("search_paper gave %.200q", got)
	}
}

func TestAnalysisOfAPaperNeedsItsText(t *testing.T) {
	t.Parallel()
	a := aiApp(t, newScriptedModel(texts(goodAnswer)))
	bob := a.user("bob")
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	_, r := postEvents(t, bob, fmt.Sprintf("/api/papers/%d/analysis", id), map[string]any{"quote": "large N"})
	expectError(t, r, http.StatusNotFound, "no_paper_text")
}

func TestAForkAnswerOnAPaperIsLinkedToItsOtherSections(t *testing.T) {
	t.Parallel()
	const answer = "ReAct 在 ALFWorld 和 WebShop 这两个交互式决策任务上，比只做动作的 Act 基线成功率高得多。"
	m := newScriptedModel(texts(goodAnswer), texts(answer), linkCall(link("s1", "这一节给出了两个决策任务上的结果。")), texts("接着讲。"))
	a := aiApp(t, m)
	bob := a.user("bob")
	id := int(addPaper(t, bob, "2210.03629")["id"].(float64))
	waitText(t, bob, float64(id), "ready")
	events, _ := postEvents(t, bob, fmt.Sprintf("/api/papers/%d/analysis", id), paperQuote(t, bob, id))
	pinned := bob.do("POST", fmt.Sprintf("/api/papers/%d/explorations", id), map[string]any{"analysisId": lastEvent(t, events).data["analysisId"]})
	expectStatus(t, pinned, http.StatusCreated)
	exp := int(pinned.json()["id"].(float64))

	n := openNode(t, bob, exp, firstTurn(t, bob, exp), "child", "往深处讲讲")

	linking := m.calls()[2]
	asked := lastQuestion(t, contents(linking))
	if !strings.Contains(asked, "此次作答提到了这篇论文其他节里的内容") || !strings.Contains(asked, "位置：本文 › 节「4 Decision Making Tasks」") {
		t.Fatalf("the candidates' message: %.600s", asked)
	}
	if strings.Contains(asked, "2 ReAct: Synergizing Reasoning + Acting") || strings.Contains(asked, "讲「") {
		t.Fatalf("the selection's own section, or a lesson, offered: %.600s", asked)
	}
	if names := toolNames(linking); len(names) != 1 || names[0] != "link_course" {
		t.Fatalf("linking offers %v", names)
	}
	want := []map[string]any{{"label": "4 Decision Making Tasks", "note": "这一节给出了两个决策任务上的结果。",
		"section": map[string]any{"id": "S4", "title": "4 Decision Making Tasks"}}}
	for where, turn := range map[string]map[string]any{
		"done":   turnsOf(n)[0],
		"detail": turnsOf(nodeOf(t, detail(t, bob, exp), idOf(n)))[0],
	} {
		if got := fmt.Sprint(turn["paperLinks"]); got != fmt.Sprint(want) {
			t.Fatalf("%s: links\nwant %v\ngot  %v", where, want, got)
		}
		if len(turn["courseLinks"].([]any)) != 0 {
			t.Fatalf("%s: course links on a paper: %v", where, turn["courseLinks"])
		}
	}

	// the next turn in the node reads the answer with what it linked
	ask(t, bob, exp, idOf(turnsOf(n)[0]), "再讲讲")
	msgs := contents(m.calls()[3])
	if got := msgs[len(msgs)-2]; !strings.Contains(got, "本文里的相关内容：\n- 节「4 Decision Making Tasks」：这一节给出了两个决策任务上的结果。") {
		t.Fatalf("history: %q", got)
	}
}

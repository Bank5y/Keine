package server_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/Bank5y/keine/internal/assistant"
)

// The analysis names the selection kind (#233) first, in its own tag: it
// never reaches the reader, and the pinned turn records it.
func TestTheSelectionKindIsRecordedButNeverStreamed(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ name, tag, want string }{
		{"standalone", "<exp_kind>standalone</exp_kind>\n", "standalone"},
		{"contextual", "<exp_kind>contextual</exp_kind>\n", "contextual"},
		{"hybrid", "<exp_kind>hybrid</exp_kind>\n", "hybrid"},
		{"unknown", "<exp_kind>unknown</exp_kind>\n", "unknown"},
		{"独立实体", "<exp_kind>独立实体</exp_kind>\n", "standalone"},
		{"上下文概念", "<exp_kind>上下文概念</exp_kind>\n", "contextual"},
		{"兼具", "<exp_kind>兼具</exp_kind>\n", "hybrid"},
		{"未知", "<exp_kind>未知</exp_kind>\n", "unknown"},
		{"padded", "<exp_kind> Hybrid </exp_kind>\n", "hybrid"},
		{"unreadable", "<exp_kind>名词</exp_kind>\n", "unknown"},
		{"missing", "", "unknown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := newScriptedModel(texts(cut(c.tag+goodAnswer, 5, 12, 30)...))
			a := aiApp(t, m)
			bob := a.user("bob")
			id, lesson := analysisColumn(t, bob)

			events, _ := analyze(t, bob, id, lesson, agentQuote)
			done := lastEvent(t, events)
			if done.name != "done" {
				t.Fatalf("last event %+v", done)
			}
			for _, e := range events {
				if e.name == "delta" && (e.data["section"] == "kind" || strings.Contains(e.data["text"].(string), "standalone")) {
					t.Fatalf("the kind was streamed: %+v", e)
				}
			}
			if _, ok := done.data["kind"]; ok {
				t.Fatalf("done carries the kind: %v", done.data)
			}
			if got := streamed(events)["title"]; got != "Agent（智能体）" {
				t.Fatalf("title %q", got)
			}

			r := pin(bob, id, lesson, done.data["analysisId"].(string))
			expectStatus(t, r, http.StatusCreated)
			meta := turnMetas(t, a, int(r.json()["id"].(float64)))[0]
			if meta["kind"] != c.want {
				t.Fatalf("recorded kind %v, want %s", meta["kind"], c.want)
			}
		})
	}
}

// An analysis that left its concept open still comes apart (#233), as two
// answers in the prototype did: the concept ends at the next part's tag,
// or at a blank line, after which the explanation runs to the end; a
// stray closing tag of the concept is dropped. How the answer is cut into
// chunks changes nothing.
func TestAConceptLeftOpenEndsAtTheNextTagOrABlankLine(t *testing.T) {
	t.Parallel()
	const head = "<exp_kind>hybrid</exp_kind>\n<exp_title>VLAN（虚拟局域网）</exp_title>\n<exp_concept>在二层上按逻辑划分广播域的技术。"
	const body = "交换机按 VLAN ID 转发。\n\n只送到同一 VLAN 的端口。"
	answers := map[string]string{
		"next tag":         head + "\n\n<exp_explanation>\n" + body + "\n</exp_explanation>",
		"blank line":       head + "\n\n" + body + "\n",
		"spaced blank":     head + "\n \n" + body,
		"stray close":      head + "\n\n" + body + "\n</exp_concept>\n",
		"blank, then tags": head + "\n\n<exp_explanation>" + body + "</exp_explanation>\n</exp_concept>",
	}
	// whole, cut inside the blank line, and a few characters at a time
	at := len([]rune(head)) + 1
	chunkings := map[string]func(string) []string{
		"whole": func(s string) []string { return []string{s} },
		"blank": func(s string) []string { return cut(s, at) },
		"small": func(s string) []string {
			var out []string
			for r := []rune(s); len(r) > 0; {
				n := min(len(r), 3)
				out, r = append(out, string(r[:n])), r[n:]
			}
			return out
		},
	}
	for name, answer := range answers {
		for how, chunks := range chunkings {
			t.Run(name+"/"+how, func(t *testing.T) {
				t.Parallel()
				m := newScriptedModel(texts(chunks(answer)...))
				a := aiApp(t, m)
				bob := a.user("bob")
				id, lesson := analysisColumn(t, bob)

				events, _ := analyze(t, bob, id, lesson, agentQuote)
				done := lastEvent(t, events)
				if done.name != "done" {
					t.Fatalf("last event %+v", done)
				}
				want := map[string]string{"concept": "在二层上按逻辑划分广播域的技术。", "explanation": body}
				got := streamed(events)
				for k, v := range want {
					if got[k] != v || done.data[k] != v {
						t.Fatalf("%s: streamed %q, done %q, want %q", k, got[k], done.data[k], v)
					}
				}
			})
		}
	}
}

// The analysis prompt has the model name the kind before it answers, and
// tells it to search a standalone entity first only when the model can
// search the web (#233).
func TestTheAnalysisPromptAsksForTheKindAndTheSearchOnlyWithTheWeb(t *testing.T) {
	t.Parallel()
	const searchFirst = "standalone：作答前必须先调用至少一次 web_search"
	for _, c := range []struct {
		name string
		web  bool
	}{{"no web", false}, {"web", true}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := newScriptedModel(texts("<exp_kind>hybrid</exp_kind>\n" + goodAnswer))
			var a *app
			if c.web {
				a = deepseekApp(t, m, newFakeSearch())
			} else {
				a = aiApp(t, m)
			}
			bob := a.user("bob")
			id, lesson := analysisColumn(t, bob)

			events, _ := analyze(t, bob, id, lesson, agentQuote)
			done := lastEvent(t, events)
			if done.name != "done" {
				t.Fatalf("last event %+v", done)
			}
			system := contents(m.calls()[0])[0]
			for _, want := range []string{"<exp_kind>", "standalone（独立实体）", "contextual（上下文概念）", "hybrid（兼具）"} {
				if !strings.Contains(system, want) {
					t.Fatalf("system prompt has no %q", want)
				}
			}
			if got := strings.Contains(system, searchFirst); got != c.web {
				t.Fatalf("search-first rule in the prompt: %v, want %v", got, c.web)
			}
			r := pin(bob, id, lesson, done.data["analysisId"].(string))
			expectStatus(t, r, http.StatusCreated)
			if p := turnMetas(t, a, int(r.json()["id"].(float64)))[0]["prompt"]; p != "analysis-5" {
				t.Fatalf("prompt version %v", p)
			}
		})
	}
}

// standaloneAnswer is an analysis that names a standalone entity.
const standaloneAnswer = "<exp_kind>standalone</exp_kind>\n<exp_title>EMC</exp_title>\n<exp_concept>美国的企业级存储公司。</exp_concept>\n<exp_explanation>\nEMC 做存储阵列。\n</exp_explanation>"

// A standalone entity answered before any search, on a model that can
// search, is cut off before the reader sees a word of it and asked again
// with a search first (#233); once only.
func TestAStandaloneEntityAnsweredWithoutASearchIsAskedToSearchFirst(t *testing.T) {
	t.Parallel()
	search := call("web_search", map[string]any{"query": "EMC 公司"})
	f := newFakeSearch()
	m := newScriptedModel(texts(cut(standaloneAnswer, 10, 40)...), toolStep([]assistant.ToolCall{search}), texts(standaloneAnswer))
	a := deepseekApp(t, m, f)
	bob := a.user("bob")
	id, lesson := analysisColumn(t, bob)

	events, _ := analyze(t, bob, id, lesson, agentQuote)
	done := lastEvent(t, events)
	if done.name != "done" {
		t.Fatalf("last event %+v", done)
	}
	for _, e := range events {
		if e.name == "delta" && e.data["reset"] == true {
			t.Fatalf("the reader saw a draft thrown away: %+v", e)
		}
	}
	if got := streamed(events)["title"]; got != "EMC" {
		t.Fatalf("streamed title %q: the cut-off call reached the reader", got)
	}
	calls := m.calls()
	if len(calls) != 3 {
		t.Fatalf("%d model calls, want 3", len(calls))
	}
	asked := contents(calls[1])
	if last := asked[len(asked)-1]; !strings.Contains(last, "web_search") {
		t.Fatalf("the second call was not told to search: %q", last)
	}
	if q, _ := f.requests(); len(q) != 1 {
		t.Fatalf("searches %v", q)
	}
}

func TestAStandaloneEntityIsAskedToSearchOnlyOnce(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(texts(standaloneAnswer), texts(standaloneAnswer))
	a := deepseekApp(t, m, newFakeSearch())
	bob := a.user("bob")
	id, lesson := analysisColumn(t, bob)

	events, _ := analyze(t, bob, id, lesson, agentQuote)
	if done := lastEvent(t, events); done.name != "done" || done.data["title"] != "EMC" {
		t.Fatalf("last event %+v", done)
	}
	if n := len(m.calls()); n != 2 {
		t.Fatalf("%d model calls, want 2", n)
	}
}

func TestOnlyAStandaloneEntityOnAModelThatSearchesIsAskedToSearch(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, answer string
		web          bool
	}{
		{"no web", standaloneAnswer, false},
		{"hybrid", strings.Replace(standaloneAnswer, "standalone", "hybrid", 1), true},
		{"contextual", strings.Replace(standaloneAnswer, "standalone", "contextual", 1), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			m := newScriptedModel(texts(c.answer))
			var a *app
			if c.web {
				a = deepseekApp(t, m, newFakeSearch())
			} else {
				a = aiApp(t, m)
			}
			bob := a.user("bob")
			id, lesson := analysisColumn(t, bob)

			events, _ := analyze(t, bob, id, lesson, agentQuote)
			if done := lastEvent(t, events); done.name != "done" {
				t.Fatalf("last event %+v", done)
			}
			if n := len(m.calls()); n != 1 {
				t.Fatalf("%d model calls, want 1", n)
			}
		})
	}
}

// The kind and its strategies are the analysis's alone (#233): the
// dialogue after it reads neither.
func TestTheDialogueReadsNoSelectionKind(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(texts("<exp_kind>standalone</exp_kind>\n"+goodAnswer), texts("回复。"))
	a := aiApp(t, m)
	bob := a.user("bob")
	_, _, exp := pinnedExploration(t, bob)

	ask(t, bob, exp, firstTurn(t, bob, exp), "再说说？")

	calls := m.calls()
	if len(calls) != 2 {
		t.Fatalf("%d model calls, want 2", len(calls))
	}
	for _, c := range contents(calls[1]) {
		for _, leak := range []string{"exp_kind", "standalone", "独立实体", "上下文概念"} {
			if strings.Contains(c, leak) {
				t.Fatalf("the follow-up request carries %q: %q", leak, c)
			}
		}
	}
	if metas := turnMetas(t, a, exp); metas[1]["kind"] != nil {
		t.Fatalf("the follow-up turn records a kind: %v", metas[1])
	}
}

// A kind written after what the reader already saw cuts nothing off: the
// answer stands as it streamed (#233).
func TestAStandaloneEntityNamedAfterTheTitleIsNotCutOff(t *testing.T) {
	t.Parallel()
	late := "<exp_title>EMC</exp_title>\n<exp_kind>standalone</exp_kind>\n<exp_concept>美国的企业级存储公司。</exp_concept>\n<exp_explanation>\nEMC 做存储阵列。\n</exp_explanation>"
	m := newScriptedModel(texts(late))
	a := deepseekApp(t, m, newFakeSearch())
	bob := a.user("bob")
	id, lesson := analysisColumn(t, bob)

	events, _ := analyze(t, bob, id, lesson, agentQuote)
	if done := lastEvent(t, events); done.name != "done" {
		t.Fatalf("last event %+v", done)
	}
	if n := len(m.calls()); n != 1 {
		t.Fatalf("%d model calls, want 1", n)
	}
	if got := streamed(events)["title"]; got != "EMC" {
		t.Fatalf("streamed title %q", got)
	}
}

// On the provider's own search, the search comes in the very call that
// answers: a standalone entity searched there is not sent back (#233).
func TestAStandaloneEntityTheProviderSearchedIsNotSentBack(t *testing.T) {
	t.Parallel()
	answer := texts(standaloneAnswer)
	answer.events = append([]assistant.Event{
		webStep("srv_1", "web_search", "EMC", assistant.ActivityRunning, ""),
		webStep("srv_1", "web_search", "EMC", assistant.ActivityDone, "", raftPaper),
	}, answer.events...)
	m := newScriptedModel(answer)
	a := anthropicApp(t, m, newFakeSearch())
	bob := a.user("bob")
	id, lesson := analysisColumn(t, bob)

	events, _ := analyze(t, bob, id, lesson, agentQuote)
	if done := lastEvent(t, events); done.name != "done" {
		t.Fatalf("last event %+v", done)
	}
	if n := len(m.calls()); n != 1 {
		t.Fatalf("%d model calls, want 1", n)
	}
}

package responses_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/assistant/responses"
)

type replay struct {
	srv     *httptest.Server
	mu      sync.Mutex
	bodies  []map[string]any
	auths   []string
	paths   []string
	streams []string
}

func newReplay(t *testing.T, streams ...string) *replay {
	t.Helper()
	rp := &replay{streams: streams}
	rp.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		rp.mu.Lock()
		n := len(rp.bodies)
		rp.bodies = append(rp.bodies, body)
		rp.auths = append(rp.auths, r.Header.Get("Authorization"))
		rp.paths = append(rp.paths, r.URL.Path)
		rp.mu.Unlock()
		if !strings.HasSuffix(r.URL.Path, "/responses") {
			http.NotFound(w, r)
			return
		}
		if n >= len(rp.streams) {
			http.Error(w, `{"error":{"type":"server_error","message":"no more streams"}}`, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, rp.streams[n])
	}))
	t.Cleanup(rp.srv.Close)
	return rp
}

func (rp *replay) adapter() *responses.Adapter {
	return responses.New(assistant.Endpoint{
		Format:  assistant.FormatOpenAIResponses,
		BaseURL: rp.srv.URL + "/v1",
		Key:     "sk-resp-test",
	})
}

func (rp *replay) requests() []map[string]any {
	rp.mu.Lock()
	defer rp.mu.Unlock()
	return append([]map[string]any(nil), rp.bodies...)
}

func collect(t *testing.T, a assistant.Adapter, req assistant.Request) ([]assistant.Event, assistant.Result, error) {
	t.Helper()
	var events []assistant.Event
	res, err := a.Stream(context.Background(), req, func(e assistant.Event) error {
		events = append(events, e)
		return nil
	})
	return events, res, err
}

func text(events []assistant.Event, kind assistant.EventKind) string {
	var b strings.Builder
	for _, e := range events {
		if e.Kind == kind {
			b.WriteString(e.Text)
		}
	}
	return b.String()
}

func n(v int64) *int64 { return &v }

func eqUsage(t *testing.T, got, want assistant.Usage) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("usage = %s, want %s", g, w)
	}
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func sseEvent(kind string, payload string) string {
	return "event: " + kind + "\ndata: " + payload + "\n\n"
}

func TestTextStreamAndUsage(t *testing.T) {
	stream := strings.Join([]string{
		sseEvent("response.created", `{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`),
		sseEvent("response.in_progress", `{"type":"response.in_progress","response":{"id":"resp_1","status":"in_progress"}}`),
		sseEvent("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}`),
		sseEvent("response.output_text.delta", `{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"你好，"}`),
		sseEvent("response.output_text.delta", `{"type":"response.output_text.delta","item_id":"msg_1","output_index":0,"content_index":0,"delta":"世界。"}`),
		sseEvent("response.output_item.done", `{"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"你好，世界。"}]}}`),
		sseEvent("response.completed", `{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":40,"cache_creation_tokens":10},"output_tokens":25,"output_tokens_details":{"reasoning_tokens":5},"total_tokens":125}}}`),
	}, "")
	rp := newReplay(t, stream)
	req := assistant.Request{
		Model:     "gpt-4.1",
		MaxTokens: 256,
		Messages: []assistant.Message{
			{Role: assistant.RoleSystem, Content: "你是学习助手。"},
			{Role: assistant.RoleUser, Content: "打个招呼"},
		},
	}
	events, res, err := collect(t, rp.adapter(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := text(events, assistant.EventText); got != "你好，世界。" {
		t.Errorf("text = %q, want %q", got, "你好，世界。")
	}
	if res.Finish != assistant.FinishStop {
		t.Errorf("finish = %q, want stop", res.Finish)
	}
	eqUsage(t, res.Usage, assistant.Usage{
		Input:      n(60),
		Output:     n(25),
		CacheRead:  n(40),
		CacheWrite: n(10),
		Reasoning:  n(5),
	})
	if rp.paths[0] != "/v1/responses" || rp.auths[0] != "Bearer sk-resp-test" {
		t.Errorf("path=%q auth=%q", rp.paths[0], rp.auths[0])
	}
	body := rp.requests()[0]
	if body["model"] != "gpt-4.1" || body["stream"] != true || body["store"] != false {
		t.Errorf("request flags = %s", jsonOf(body))
	}
	if body["instructions"] != "你是学习助手。" || body["max_output_tokens"] != float64(256) {
		t.Errorf("instructions/max_output_tokens = %s", jsonOf(body))
	}
	wantInput := `[{"content":"打个招呼","role":"user","type":"message"}]`
	if got := jsonOf(body["input"]); got != wantInput {
		t.Errorf("input = %s, want %s", got, wantInput)
	}
}

func calls(events []assistant.Event) []assistant.ToolCall {
	var out []assistant.ToolCall
	for _, e := range events {
		if e.Kind == assistant.EventToolCall {
			out = append(out, *e.ToolCall)
		}
	}
	return out
}

func TestToolCallsAndMultiStepPassback(t *testing.T) {
	stream1 := strings.Join([]string{
		sseEvent("response.created", `{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`),
		sseEvent("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_a","name":"read_lesson","arguments":""}}`),
		sseEvent("response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"lesson\":"}`),
		sseEvent("response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"\"l-12\"}"}`),
		sseEvent("response.function_call_arguments.done", `{"type":"response.function_call_arguments.done","item_id":"fc_1","output_index":0,"arguments":"{\"lesson\":\"l-12\"}"}`),
		sseEvent("response.output_item.done", `{"type":"response.output_item.done","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_a","name":"read_lesson","arguments":"{\"lesson\":\"l-12\"}","status":"completed"}}`),
		sseEvent("response.output_item.added", `{"type":"response.output_item.added","output_index":1,"item":{"id":"fc_2","type":"function_call","call_id":"call_b","name":"list_sections","arguments":""}}`),
		sseEvent("response.output_item.done", `{"type":"response.output_item.done","output_index":1,"item":{"id":"fc_2","type":"function_call","call_id":"call_b","name":"list_sections","arguments":"","status":"completed"}}`),
		sseEvent("response.completed", `{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":50,"output_tokens":15}}}`),
	}, "")
	stream2 := strings.Join([]string{
		sseEvent("response.created", `{"type":"response.created","response":{"id":"resp_2","status":"in_progress"}}`),
		sseEvent("response.output_text.delta", `{"type":"response.output_text.delta","delta":"好了。"}`),
		sseEvent("response.completed", `{"type":"response.completed","response":{"id":"resp_2","status":"completed","usage":{"input_tokens":80,"output_tokens":5}}}`),
	}, "")
	rp := newReplay(t, stream1, stream2)
	a := responses.New(assistant.Endpoint{
		Format:       assistant.FormatOpenAIResponses,
		BaseURL:      rp.srv.URL + "/v1",
		Key:          "sk-resp-test",
		Conservative: true,
	})
	tools := []assistant.ToolSpec{
		{Name: "read_lesson", Description: "读一讲", Parameters: json.RawMessage(`{"type":"object","properties":{"lesson":{"type":"string"}}}`)},
		{Name: "list_sections", Description: "列目录", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)},
	}
	req := assistant.Request{
		Model:      "gpt-4.1",
		Tools:      tools,
		ToolChoice: "auto",
		Messages:   []assistant.Message{{Role: assistant.RoleUser, Content: "查一下第 12 讲"}},
	}
	events, res, err := collect(t, a, req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Finish != assistant.FinishToolCalls {
		t.Fatalf("finish = %q, want tool_calls", res.Finish)
	}
	gotCalls := calls(events)
	wantCalls := []assistant.ToolCall{
		{ID: "call_a", Name: "read_lesson", Arguments: `{"lesson":"l-12"}`},
		{ID: "call_b", Name: "list_sections", Arguments: `{}`},
	}
	if jsonOf(gotCalls) != jsonOf(wantCalls) {
		t.Fatalf("calls = %s, want %s", jsonOf(gotCalls), jsonOf(wantCalls))
	}
	body1 := rp.requests()[0]
	if body1["parallel_tool_calls"] != false || body1["tool_choice"] != "auto" {
		t.Fatalf("tool params = %s", jsonOf(body1))
	}
	wantTools := `[{"description":"读一讲","name":"read_lesson","parameters":{"properties":{"lesson":{"type":"string"}},"type":"object"},"type":"function"},{"description":"列目录","name":"list_sections","parameters":{"properties":{},"type":"object"},"type":"function"}]`
	if got := jsonOf(body1["tools"]); got != wantTools {
		t.Fatalf("tools = %s, want %s", got, wantTools)
	}

	// Next step passes back assistant Native items and tool outputs; also test non-Native fallback
	req2 := assistant.Request{
		Model:      "gpt-4.1",
		Tools:      tools,
		ToolChoice: "none",
		Messages: []assistant.Message{
			{Role: assistant.RoleUser, Content: "查一下第 12 讲"},
			{Role: assistant.RoleAssistant, ToolCalls: gotCalls, Native: res.Native},
			{Role: assistant.RoleTool, ToolCallID: "call_a", Content: "第 12 讲正文"},
			{Role: assistant.RoleTool, ToolCallID: "call_b", Content: "小节列表"},
		},
	}
	if _, res2, err := collect(t, a, req2); err != nil || res2.Finish != assistant.FinishStop {
		t.Fatalf("step 2: err=%v res=%+v", err, res2)
	}
	body2 := rp.requests()[1]
	if body2["tool_choice"] != "none" {
		t.Fatalf("tool_choice = %v", body2["tool_choice"])
	}
	input2 := body2["input"].([]any)
	if len(input2) != 5 {
		t.Fatalf("expected 5 input items (user + 2 function_call + 2 function_call_output), got %s", jsonOf(input2))
	}
	if input2[1].(map[string]any)["call_id"] != "call_a" || input2[3].(map[string]any)["type"] != "function_call_output" {
		t.Fatalf("input2 = %s", jsonOf(input2))
	}
}

func TestTruncatedToolCallReportsLength(t *testing.T) {
	stream := strings.Join([]string{
		sseEvent("response.created", `{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`),
		sseEvent("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_cut","name":"write_file","arguments":""}}`),
		sseEvent("response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"path\":\"a.html\""}`),
		sseEvent("response.output_item.done", `{"type":"response.output_item.done","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_cut","name":"write_file","arguments":"{\"path\":\"a.html\"","status":"incomplete"}}`),
		sseEvent("response.incomplete", `{"type":"response.incomplete","response":{"id":"resp_1","status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},"usage":{"input_tokens":10,"output_tokens":64}}}`),
	}, "")
	rp := newReplay(t, stream)
	_, res, err := collect(t, rp.adapter(), assistant.Request{Model: "gpt-4.1", Messages: []assistant.Message{{Role: assistant.RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Finish != assistant.FinishLength {
		t.Fatalf("finish = %q, want length", res.Finish)
	}
}

func TestThinkingOnPassesEncryptedContentWithinRun(t *testing.T) {
	stream1 := strings.Join([]string{
		sseEvent("response.created", `{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`),
		sseEvent("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"id":"rs_1","type":"reasoning","summary":[]}}`),
		sseEvent("response.reasoning_summary_text.delta", `{"type":"response.reasoning_summary_text.delta","item_id":"rs_1","output_index":0,"summary_index":0,"delta":"先查一查资料。"}`),
		sseEvent("response.output_item.done", `{"type":"response.output_item.done","output_index":0,"item":{"id":"rs_1","type":"reasoning","encrypted_content":"gAAAAAB_opaque_sig","summary":[{"type":"summary_text","text":"先查一查资料。"}]}}`),
		sseEvent("response.output_item.added", `{"type":"response.output_item.added","output_index":1,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"search_course","arguments":""}}`),
		sseEvent("response.output_item.done", `{"type":"response.output_item.done","output_index":1,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"search_course","arguments":"{\"keyword\":\"任期\"}","status":"completed"}}`),
		sseEvent("response.completed", `{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":50,"output_tokens":30,"output_tokens_details":{"reasoning_tokens":20}}}}`),
	}, "")
	stream2 := strings.Join([]string{
		sseEvent("response.created", `{"type":"response.created","response":{"id":"resp_2","status":"in_progress"}}`),
		sseEvent("response.output_text.delta", `{"type":"response.output_text.delta","delta":"答复完成。"}`),
		sseEvent("response.completed", `{"type":"response.completed","response":{"id":"resp_2","status":"completed","usage":{"input_tokens":80,"output_tokens":10}}}`),
	}, "")
	rp := newReplay(t, stream1, stream2)
	req := assistant.Request{
		Model:    "gpt-5.4",
		Thinking: true,
		Tools:    []assistant.ToolSpec{{Name: "search_course", Parameters: json.RawMessage(`{"type":"object"}`)}},
		Messages: []assistant.Message{{Role: assistant.RoleUser, Content: "任期是什么？"}},
	}
	events, res, err := collect(t, rp.adapter(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := text(events, assistant.EventReasoning); got != "先查一查资料。" {
		t.Fatalf("reasoning = %q", got)
	}
	// At least one EventReasoning emitted before delta (from output_item.added)
	var reasoningCount int
	for _, e := range events {
		if e.Kind == assistant.EventReasoning {
			reasoningCount++
		}
	}
	if reasoningCount < 2 {
		t.Fatalf("expected EventReasoning on reasoning item start as well as delta, got %d", reasoningCount)
	}
	body1 := rp.requests()[0]
	if r, _ := body1["reasoning"].(map[string]any); r["effort"] != "medium" || r["summary"] != "auto" {
		t.Fatalf("thinking on reasoning = %s", jsonOf(body1["reasoning"]))
	}
	if inc := jsonOf(body1["include"]); inc != `["reasoning.encrypted_content"]` {
		t.Fatalf("include = %s", inc)
	}

	// Second call within the same run passes Native back with encrypted_content
	req2 := req
	req2.Messages = []assistant.Message{
		{Role: assistant.RoleUser, Content: "任期是什么？"},
		{Role: assistant.RoleAssistant, Reasoning: "先查一查资料。", ToolCalls: calls(events), Native: res.Native},
		{Role: assistant.RoleTool, ToolCallID: "call_1", Content: "第 5 讲"},
	}
	if _, _, err := collect(t, rp.adapter(), req2); err != nil {
		t.Fatal(err)
	}
	input2 := jsonOf(rp.requests()[1]["input"])
	if !strings.Contains(input2, `"encrypted_content":"gAAAAAB_opaque_sig"`) {
		t.Fatalf("encrypted_content not passed back within run: %s", input2)
	}

	// Next user turn (without Native) never includes encrypted_content
	rpPlain := newReplay(t, stream2)
	reqPlain := assistant.Request{
		Model:    "gpt-5.4",
		Thinking: true,
		Messages: []assistant.Message{
			{Role: assistant.RoleUser, Content: "任期是什么？"},
			{Role: assistant.RoleAssistant, Content: "答复完成。"},
			{Role: assistant.RoleUser, Content: "继续"},
		},
	}
	if _, _, err := collect(t, rpPlain.adapter(), reqPlain); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(jsonOf(rpPlain.requests()[0]["input"]), "encrypted_content") {
		t.Fatalf("persisted history leaked encrypted_content: %s", jsonOf(rpPlain.requests()[0]["input"]))
	}
}

func TestThinkingOffEffortByModel(t *testing.T) {
	cases := []struct {
		model      string
		wantEffort string // "" means reasoning omitted
	}{
		{"gpt-5.4", "none"},
		{"gpt-5.1-codex", "none"},
		{"gpt-5", "minimal"},
		{"gpt-5-mini", "minimal"},
		{"o3", "low"},
		{"o4-mini", "low"},
		{"gpt-4.1", ""},
		{"gpt-4o", ""},
	}
	stream := sseEvent("response.completed", `{"type":"response.completed","response":{"id":"r","status":"completed"}}`)
	for _, tc := range cases {
		rp := newReplay(t, stream)
		req := assistant.Request{
			Model:    tc.model,
			Thinking: false,
			Messages: []assistant.Message{{Role: assistant.RoleUser, Content: "hi"}},
		}
		if _, _, err := collect(t, rp.adapter(), req); err != nil {
			t.Fatalf("%s: %v", tc.model, err)
		}
		body := rp.requests()[0]
		if _, hasInc := body["include"]; hasInc {
			t.Fatalf("%s: unexpected include when thinking off: %v", tc.model, body["include"])
		}
		r, hasR := body["reasoning"].(map[string]any)
		if tc.wantEffort == "" {
			if hasR {
				t.Errorf("%s: expected reasoning omitted, got %v", tc.model, r)
			}
		} else if !hasR || r["effort"] != tc.wantEffort {
			t.Errorf("%s: reasoning = %v, want effort=%q", tc.model, r, tc.wantEffort)
		}
	}
}

func webEvents(events []assistant.Event) (steps []string, sources []assistant.WebSource) {
	for _, e := range events {
		if e.Kind == assistant.EventWeb && e.Web != nil {
			w := e.Web
			steps = append(steps, strings.TrimSpace(w.ID+" "+w.Kind+" "+w.Target+" "+string(w.Status)+" "+string(w.Reason)))
		}
		if e.Kind == assistant.EventWeb || e.Kind == assistant.EventSources {
			sources = append(sources, e.Sources...)
		}
	}
	return steps, sources
}

func TestNativeWebSearchCoexistsWithTools(t *testing.T) {
	stream := strings.Join([]string{
		sseEvent("response.created", `{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`),
		sseEvent("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"in_progress","action":{"type":"search","query":"Raft 任期"}}}`),
		sseEvent("response.web_search_call.searching", `{"type":"response.web_search_call.searching","item_id":"ws_1","output_index":0}`),
		sseEvent("response.web_search_call.completed", `{"type":"response.web_search_call.completed","item_id":"ws_1","output_index":0}`),
		sseEvent("response.output_item.done", `{"type":"response.output_item.done","output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"completed","action":{"type":"search","query":"Raft 任期","sources":[{"type":"url","url":"https://raft.github.io/raft.pdf","title":"Raft 论文"},{"type":"url","url":"https://example.com/term","title":"任期"}]}}}`),
		sseEvent("response.output_item.added", `{"type":"response.output_item.added","output_index":1,"item":{"id":"ws_2","type":"web_search_call","status":"in_progress","action":{"type":"open_page","url":"https://www.raft.github.io/raft.pdf"}}}`),
		sseEvent("response.output_item.done", `{"type":"response.output_item.done","output_index":1,"item":{"id":"ws_2","type":"web_search_call","status":"completed","action":{"type":"open_page","url":"https://www.raft.github.io/raft.pdf"}}}`),
		sseEvent("response.output_item.added", `{"type":"response.output_item.added","output_index":2,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}`),
		sseEvent("response.output_text.delta", `{"type":"response.output_text.delta","item_id":"msg_1","output_index":2,"content_index":0,"delta":"任期是逻辑时钟。"}`),
		sseEvent("response.output_text.annotation.added", `{"type":"response.output_text.annotation.added","item_id":"msg_1","output_index":2,"content_index":0,"annotation":{"type":"url_citation","url":"https://raft.github.io/","title":"Raft 主页"}}`),
		sseEvent("response.output_item.done", `{"type":"response.output_item.done","output_index":2,"item":{"id":"msg_1","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"任期是逻辑时钟。","annotations":[{"type":"url_citation","url":"https://raft.github.io/","title":"Raft 主页"}]}]}}`),
		sseEvent("response.completed", `{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":300,"output_tokens":40}}}`),
	}, "")
	rp := newReplay(t, stream)
	req := assistant.Request{
		Model:       "gpt-5.4",
		ProviderWeb: true,
		ToolChoice:  "auto",
		Tools:       []assistant.ToolSpec{{Name: "read_lesson", Description: "读一讲", Parameters: json.RawMessage(`{"type":"object"}`)}},
		Messages:    []assistant.Message{{Role: assistant.RoleUser, Content: "解释 Raft 任期"}},
	}
	events, res, err := collect(t, rp.adapter(), req)
	if err != nil {
		t.Fatal(err)
	}
	body := rp.requests()[0]
	tools, _ := body["tools"].([]any)
	if len(tools) != 2 || tools[0].(map[string]any)["type"] != "function" || tools[1].(map[string]any)["type"] != "web_search" {
		t.Fatalf("tools = %s", jsonOf(body["tools"]))
	}
	if inc := jsonOf(body["include"]); inc != `["web_search_call.action.sources"]` {
		t.Fatalf("include = %s", inc)
	}
	steps, sources := webEvents(events)
	wantSteps := []string{
		"ws_1 web_search Raft 任期 running",
		"ws_1 web_search Raft 任期 done",
		"ws_2 web_fetch raft.github.io running",
		"ws_2 web_fetch raft.github.io done",
	}
	if jsonOf(steps) != jsonOf(wantSteps) {
		t.Fatalf("steps = %s, want %s", jsonOf(steps), jsonOf(wantSteps))
	}
	wantSources := []assistant.WebSource{
		{Title: "Raft 论文", URL: "https://raft.github.io/raft.pdf", Kind: assistant.WebSourceSearch},
		{Title: "任期", URL: "https://example.com/term", Kind: assistant.WebSourceSearch},
		{Title: "raft.github.io", URL: "https://www.raft.github.io/raft.pdf", Kind: assistant.WebSourceFetch},
		{Title: "Raft 主页", URL: "https://raft.github.io/", Kind: assistant.WebSourceSearch},
	}
	if jsonOf(sources) != jsonOf(wantSources) {
		t.Fatalf("sources = %s, want %s", jsonOf(sources), jsonOf(wantSources))
	}
	// ws_1 (search) + ws_2 (open_page) completed -> 2 billed web_search_call steps
	if res.Usage.Searches == nil || *res.Usage.Searches != 2 {
		t.Fatalf("searches = %v, want 2", res.Usage.Searches)
	}
}

func TestNativeWebSearchFailureNotBilled(t *testing.T) {
	stream := strings.Join([]string{
		sseEvent("response.created", `{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`),
		sseEvent("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"in_progress","action":{"type":"search","queries":["Raft"]}}}`),
		sseEvent("response.output_item.done", `{"type":"response.output_item.done","output_index":0,"item":{"id":"ws_1","type":"web_search_call","status":"failed","action":{"type":"search","queries":["Raft"]}}}`),
		sseEvent("response.output_text.delta", `{"type":"response.output_text.delta","delta":"未能搜索到结果。"}`),
		sseEvent("response.completed", `{"type":"response.completed","response":{"id":"resp_1","status":"completed","usage":{"input_tokens":50,"output_tokens":10}}}`),
	}, "")
	rp := newReplay(t, stream)
	req := assistant.Request{
		Model:       "gpt-5.4",
		ProviderWeb: true,
		Messages:    []assistant.Message{{Role: assistant.RoleUser, Content: "搜一下"}},
	}
	events, res, err := collect(t, rp.adapter(), req)
	if err != nil {
		t.Fatal(err)
	}
	steps, sources := webEvents(events)
	wantSteps := []string{
		"ws_1 web_search Raft running",
		"ws_1 web_search Raft failed unavailable",
	}
	if jsonOf(steps) != jsonOf(wantSteps) {
		t.Fatalf("steps = %s, want %s", jsonOf(steps), jsonOf(wantSteps))
	}
	if len(sources) != 0 || res.Usage.Searches != nil {
		t.Fatalf("expected no sources and nil searches, got sources=%v searches=%v", sources, res.Usage.Searches)
	}
}

func TestContinuationUsesAskToContinue(t *testing.T) {
	stream := strings.Join([]string{
		sseEvent("response.created", `{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`),
		sseEvent("response.output_text.delta", `{"type":"response.output_text.delta","delta":"前缀已经很长并且重复了，"}`),
		sseEvent("response.output_text.delta", `{"type":"response.output_text.delta","delta":"这是新内容。"}`),
		sseEvent("response.completed", `{"type":"response.completed","response":{"id":"resp_1","status":"completed"}}`),
	}, "")
	rp := newReplay(t, stream)
	req := assistant.Request{
		Model: "gpt-4.1",
		Messages: []assistant.Message{
			{Role: assistant.RoleUser, Content: "写一篇长报告"},
			{Role: assistant.RoleAssistant, Content: "前缀已经很长并且重复了，", Prefix: true},
		},
	}
	events, res, err := collect(t, rp.adapter(), req)
	if err != nil {
		t.Fatal(err)
	}
	if res.Finish != assistant.FinishStop {
		t.Fatalf("finish = %q", res.Finish)
	}
	if got := text(events, assistant.EventText); got != "这是新内容。" {
		t.Fatalf("continued text = %q, want overlap stripped", got)
	}
	input := rp.requests()[0]["input"].([]any)
	if len(input) != 3 || input[1].(map[string]any)["role"] != "assistant" || !strings.Contains(input[2].(map[string]any)["content"].(string), "接着写") {
		t.Fatalf("AskToContinue input = %s", jsonOf(input))
	}
}

func TestFailuresAndStreamErrorsAndCancellation(t *testing.T) {
	for _, tc := range []struct {
		status int
		ctype  string
		body   string
		want   assistant.Category
	}{
		{401, "application/json", `{"error":{"message":"Incorrect API key"}}`, assistant.ErrAuth},
		{403, "application/json", `{}`, assistant.ErrAuth},
		{404, "application/json", `{"error":{"message":"model not found"}}`, assistant.ErrNotFound},
		{429, "application/json", `{"error":{"type":"rate_limit_error"}}`, assistant.ErrRateLimited},
		{429, "application/json", `{"error":{"code":"insufficient_quota"}}`, assistant.ErrQuotaExhausted},
		{402, "application/json", `{"error":{"message":"Insufficient Balance"}}`, assistant.ErrQuotaExhausted},
		{400, "application/json", `{"error":{"message":"invalid parameter"}}`, assistant.ErrInvalidRequest},
		{503, "text/html", `<html>down</html>`, assistant.ErrUnavailable},
		{200, "application/json", `{"id":"resp_1"}`, assistant.ErrBadResponse},
		{200, "text/event-stream", "data: [DONE]\n\n", assistant.ErrBadResponse},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", tc.ctype)
			w.WriteHeader(tc.status)
			_, _ = io.WriteString(w, tc.body)
		}))
		a := responses.New(assistant.Endpoint{Format: assistant.FormatOpenAIResponses, BaseURL: srv.URL, Key: "k"})
		_, _, err := collect(t, a, assistant.Request{Model: "gpt-4.1", Messages: []assistant.Message{{Role: assistant.RoleUser, Content: "hi"}}})
		srv.Close()
		if got := assistant.CategoryOf(err); got != tc.want {
			t.Errorf("%d %s: category = %q (%v), want %q", tc.status, tc.body, got, err, tc.want)
		}
	}

	// response.failed in stream
	failedStream := strings.Join([]string{
		sseEvent("response.created", `{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`),
		sseEvent("response.output_text.delta", `{"type":"response.output_text.delta","delta":"半"}`),
		sseEvent("response.failed", `{"type":"response.failed","response":{"id":"resp_1","status":"failed","error":{"code":"rate_limit_exceeded","message":"Rate limit reached"}}}`),
	}, "")
	rp := newReplay(t, failedStream)
	events, _, err := collect(t, rp.adapter(), assistant.Request{Model: "gpt-4.1", Messages: []assistant.Message{{Role: assistant.RoleUser, Content: "hi"}}})
	if got := assistant.CategoryOf(err); got != assistant.ErrRateLimited {
		t.Fatalf("response.failed category = %q (%v)", got, err)
	}
	if text(events, assistant.EventText) != "半" {
		t.Fatalf("expected streamed prefix before error")
	}

	// error event in stream
	errStream := sseEvent("error", `{"type":"error","code":"invalid_request_error","message":"bad tool"}`)
	rp2 := newReplay(t, errStream)
	_, _, err = collect(t, rp2.adapter(), assistant.Request{Model: "gpt-4.1", Messages: []assistant.Message{{Role: assistant.RoleUser, Content: "hi"}}})
	if got := assistant.CategoryOf(err); got != assistant.ErrInvalidRequest {
		t.Fatalf("error event category = %q (%v)", got, err)
	}

	// context cancellation returns context.Canceled as-is
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sseEvent("response.created", `{"type":"response.created","response":{"id":"r","status":"in_progress"}}`))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	a := responses.New(assistant.Endpoint{Format: assistant.FormatOpenAIResponses, BaseURL: srv.URL, Key: "k"})
	_, err = a.Stream(ctx, assistant.Request{Model: "gpt-4.1", Messages: []assistant.Message{{Role: assistant.RoleUser, Content: "hi"}}}, func(e assistant.Event) error {
		cancel()
		return nil
	})
	if err != context.Canceled {
		t.Fatalf("cancel err = %v, want context.Canceled", err)
	}
}

func TestFunctionCallStreamsIncrementalDeltasBeforeCompleteCall(t *testing.T) {
	stream := strings.Join([]string{
		sseEvent("response.created", `{"type":"response.created","response":{"id":"r1","status":"in_progress"}}`),
		sseEvent("response.output_item.added", `{"type":"response.output_item.added","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"write_file","arguments":""}}`),
		sseEvent("response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"{\"path\":\"a.html\","}`),
		sseEvent("response.function_call_arguments.delta", `{"type":"response.function_call_arguments.delta","item_id":"fc_1","output_index":0,"delta":"\"content\":\"<h1>hi</h1>\"}"}`),
		sseEvent("response.function_call_arguments.done", `{"type":"response.function_call_arguments.done","item_id":"fc_1","output_index":0,"arguments":"{\"path\":\"a.html\",\"content\":\"<h1>hi</h1>\"}"}`),
		sseEvent("response.output_item.done", `{"type":"response.output_item.done","output_index":0,"item":{"id":"fc_1","type":"function_call","call_id":"call_1","name":"write_file","arguments":"{\"path\":\"a.html\",\"content\":\"<h1>hi</h1>\"}"}}`),
		sseEvent("response.completed", `{"type":"response.completed","response":{"id":"r1","status":"completed"}}`),
	}, "")
	rp := newReplay(t, stream)
	events, res, err := collect(t, rp.adapter(), assistant.Request{Model: "gpt-4.1", Messages: []assistant.Message{{Role: assistant.RoleUser, Content: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Finish != assistant.FinishToolCalls {
		t.Fatalf("finish = %q, want tool_calls", res.Finish)
	}
	var deltas []*assistant.ToolCallDelta
	var calls []*assistant.ToolCall
	seenFinal := false
	for _, e := range events {
		switch e.Kind {
		case assistant.EventToolDelta:
			if seenFinal {
				t.Fatalf("EventToolDelta arrived after EventToolCall")
			}
			deltas = append(deltas, e.ToolDelta)
		case assistant.EventToolCall:
			seenFinal = true
			calls = append(calls, e.ToolCall)
		}
	}
	if len(calls) != 1 || len(deltas) != 3 {
		t.Fatalf("got calls=%d deltas=%d (%+v)", len(calls), len(deltas), deltas)
	}
	var gotArgs string
	for _, d := range deltas {
		if d.Key != deltas[0].Key || d.ID != "call_1" || d.Name != "write_file" {
			t.Fatalf("unexpected delta: %+v", d)
		}
		gotArgs += d.ArgsDelta
	}
	if gotArgs != calls[0].Arguments {
		t.Fatalf("streamed %q != final %q", gotArgs, calls[0].Arguments)
	}
}

// Package responses is the native model adapter for the OpenAI Responses
// API (ADR 0020). It speaks /responses over net/http, keeps reasoning items
// and encrypted_content within one run's memory only (ADR 0008), and maps
// native web_search calls to unified WebStep activities and sources.
package responses

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/Bank5y/keine/internal/assistant"
)

type Adapter struct {
	baseURL, key string
	client       *http.Client
	serial       bool
}

// New returns an adapter for an OpenAI Responses API endpoint: BaseURL is
// the part before /responses (e.g. https://api.openai.com/v1).
func New(e assistant.Endpoint) *Adapter {
	client := e.Client
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{
		baseURL: strings.TrimRight(e.BaseURL, "/"),
		key:     e.Key,
		client:  client,
		serial:  e.Conservative,
	}
}

func (a *Adapter) Stream(ctx context.Context, req assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
	req, emit, held := assistant.AskToContinue(req, emit)
	body, err := json.Marshal(a.wireRequest(req))
	if err != nil {
		return assistant.Result{}, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/responses", bytes.NewReader(body))
	if err != nil {
		return assistant.Result{}, &assistant.Error{Category: assistant.ErrInvalidRequest, Detail: err.Error()}
	}
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("Accept", "text/event-stream")
	if a.key != "" {
		hr.Header.Set("Authorization", "Bearer "+a.key)
	}
	resp, err := a.client.Do(hr)
	if err != nil {
		return assistant.Result{}, assistant.TransportError(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return assistant.Result{}, assistant.StatusError(resp)
	}
	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		return assistant.Result{}, &assistant.Error{Category: assistant.ErrBadResponse, Detail: "not a stream: " + ct}
	}
	res, err := readStream(ctx, resp.Body, emit)
	if err != nil {
		return assistant.Result{}, err
	}
	if err := held(); err != nil {
		return assistant.Result{}, err
	}
	return res, nil
}

// native holds the finalized Responses API output items for in-run pass-back
// (ADR 0008): reasoning items with encrypted_content, web_search_call items,
// function_call items, and message items. Never persisted.
type native []json.RawMessage

func (a *Adapter) wireRequest(req assistant.Request) map[string]any {
	var instructions []string
	input := make([]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		switch m.Role {
		case assistant.RoleSystem:
			if m.Content != "" {
				instructions = append(instructions, m.Content)
			}
		case assistant.RoleUser:
			input = append(input, map[string]any{
				"type":    "message",
				"role":    "user",
				"content": m.Content,
			})
		case assistant.RoleAssistant:
			if n, ok := m.Native.(native); ok && len(n) > 0 {
				for _, item := range n {
					input = append(input, item)
				}
				continue
			}
			if m.Content != "" {
				input = append(input, map[string]any{
					"type":    "message",
					"role":    "assistant",
					"content": m.Content,
				})
			}
			for _, c := range m.ToolCalls {
				args := c.Arguments
				if args == "" {
					args = "{}"
				}
				input = append(input, map[string]any{
					"type":      "function_call",
					"call_id":   c.ID,
					"name":      c.Name,
					"arguments": args,
				})
			}
		case assistant.RoleTool:
			input = append(input, map[string]any{
				"type":    "function_call_output",
				"call_id": m.ToolCallID,
				"output":  m.Content,
			})
		}
	}
	body := map[string]any{
		"model":  req.Model,
		"input":  input,
		"stream": true,
		"store":  false,
	}
	if len(instructions) > 0 {
		body["instructions"] = strings.Join(instructions, "\n\n")
	}
	var tools []any
	for _, t := range req.Tools {
		tool := map[string]any{
			"type": "function",
			"name": t.Name,
		}
		if t.Description != "" {
			tool["description"] = t.Description
		}
		if len(t.Parameters) > 0 {
			tool["parameters"] = t.Parameters
		}
		tools = append(tools, tool)
	}
	if req.ProviderWeb {
		tools = append(tools, map[string]any{"type": "web_search"})
	}
	if len(tools) > 0 {
		body["tools"] = tools
		if a.serial {
			body["parallel_tool_calls"] = false
		}
		if req.ToolChoice != "" {
			body["tool_choice"] = req.ToolChoice
		}
	}
	if req.MaxTokens > 0 {
		body["max_output_tokens"] = req.MaxTokens
	}
	var include []string
	if req.Thinking {
		body["reasoning"] = map[string]any{"effort": "medium", "summary": "auto"}
		include = append(include, "reasoning.encrypted_content")
	} else if effort := assistant.OffReasoningEffort(assistant.ProviderOpenAI, req.Model); effort != "" {
		body["reasoning"] = map[string]any{"effort": effort}
	}
	if req.ProviderWeb {
		include = append(include, "web_search_call.action.sources")
	}
	if len(include) > 0 {
		body["include"] = include
	}
	return body
}

type streamEvent struct {
	Type        string          `json:"type"`
	ItemID      string          `json:"item_id"`
	OutputIndex *int            `json:"output_index"`
	Delta       string          `json:"delta"`
	Arguments   string          `json:"arguments"`
	Code        any             `json:"code"`
	Message     string          `json:"message"`
	Error       *wireError      `json:"error"`
	Item        json.RawMessage `json:"item"`
	Annotation  *wireAnnotation `json:"annotation"`
	Response    *wireResponse   `json:"response"`
}

type wireError struct {
	Type    string `json:"type"`
	Code    any    `json:"code"`
	Message string `json:"message"`
}

type wireItem struct {
	ID        string               `json:"id"`
	Type      string               `json:"type"`
	Status    string               `json:"status"`
	CallID    string               `json:"call_id"`
	Name      string               `json:"name"`
	Arguments string               `json:"arguments"`
	Action    *wireWebAction       `json:"action"`
	Content   []wireMessageContent `json:"content"`
}

type wireWebAction struct {
	Type    string          `json:"type"`
	Query   string          `json:"query"`
	Queries []string        `json:"queries"`
	URL     string          `json:"url"`
	Sources []wireWebSource `json:"sources"`
}

type wireWebSource struct {
	Type  string `json:"type"`
	URL   string `json:"url"`
	Title string `json:"title"`
}

type wireMessageContent struct {
	Type        string           `json:"type"`
	Annotations []wireAnnotation `json:"annotations"`
}

type wireAnnotation struct {
	Type  string `json:"type"`
	URL   string `json:"url"`
	Title string `json:"title"`
}

type wireResponse struct {
	Status            string `json:"status"`
	IncompleteDetails *struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Error  *wireError        `json:"error"`
	Output []json.RawMessage `json:"output"`
	Usage  *wireUsage        `json:"usage"`
}

type wireUsage struct {
	InputTokens        *int64 `json:"input_tokens"`
	OutputTokens       *int64 `json:"output_tokens"`
	InputTokensDetails *struct {
		CachedTokens        *int64 `json:"cached_tokens"`
		CacheCreationTokens *int64 `json:"cache_creation_tokens"`
	} `json:"input_tokens_details"`
	OutputTokensDetails *struct {
		ReasoningTokens *int64 `json:"reasoning_tokens"`
	} `json:"output_tokens_details"`
}

func readStream(ctx context.Context, r io.Reader, emit func(assistant.Event) error) (assistant.Result, error) {
	var (
		res              assistant.Result
		status           string
		incompleteReason string
		usage            *wireUsage
		gotEvent         bool
		sawRefusal       bool
		billedSearches   int64
		asm              callAssembler
		items            itemList
		respOutput       []json.RawMessage
	)
	webStarted := map[string]struct{ kind, target string }{}
	cited := map[string]bool{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	var data strings.Builder
	flush := func() error {
		payload := strings.TrimSpace(data.String())
		data.Reset()
		if payload == "" || payload == "[DONE]" {
			return nil
		}
		var ev streamEvent
		if err := json.Unmarshal([]byte(payload), &ev); err != nil {
			return &assistant.Error{Category: assistant.ErrBadResponse, Detail: "event: " + err.Error()}
		}
		gotEvent = true
		switch ev.Type {
		case "response.output_item.added":
			var it wireItem
			if len(ev.Item) > 0 && json.Unmarshal(ev.Item, &it) == nil {
				switch it.Type {
				case "reasoning":
					return emit(assistant.Event{Kind: assistant.EventReasoning})
				case "function_call":
					c, key := asm.start(it.ID, ev.OutputIndex, it.CallID, it.Name, it.Arguments)
					return emit(assistant.Event{
						Kind: assistant.EventToolDelta,
						ToolDelta: &assistant.ToolCallDelta{
							Key:       key,
							ID:        c.ID,
							Name:      c.Name,
							ArgsDelta: it.Arguments,
						},
					})
				case "web_search_call":
					kind, target := webMeta(it.Action)
					webStarted[it.ID] = struct{ kind, target string }{kind, target}
					return emit(assistant.Event{
						Kind: assistant.EventWeb,
						Web:  &assistant.WebStep{ID: it.ID, Kind: kind, Target: target, Status: assistant.ActivityRunning},
					})
				}
			}
			return emit(assistant.Event{Kind: assistant.EventPing})
		case "response.reasoning_summary_text.delta", "response.reasoning_text.delta":
			if ev.Delta != "" {
				return emit(assistant.Event{Kind: assistant.EventReasoning, Text: ev.Delta})
			}
		case "response.output_text.annotation.added":
			if ev.Annotation != nil && ev.Annotation.Type == "url_citation" && ev.Annotation.URL != "" {
				if !cited[ev.Annotation.URL] {
					cited[ev.Annotation.URL] = true
					return emit(assistant.Event{
						Kind:    assistant.EventSources,
						Sources: []assistant.WebSource{citationSource(*ev.Annotation)},
					})
				}
			}
		case "response.function_call_arguments.delta":
			if ev.Delta != "" {
				c, key := asm.appendArgs(ev.ItemID, ev.OutputIndex, ev.Delta)
				return emit(assistant.Event{
					Kind: assistant.EventToolDelta,
					ToolDelta: &assistant.ToolCallDelta{
						Key:       key,
						ID:        c.ID,
						Name:      c.Name,
						ArgsDelta: ev.Delta,
					},
				})
			}
			return emit(assistant.Event{Kind: assistant.EventPing})
		case "response.function_call_arguments.done":
			c, key, missing := asm.setArgs(ev.ItemID, ev.OutputIndex, ev.Arguments)
			if missing != "" {
				return emit(assistant.Event{
					Kind: assistant.EventToolDelta,
					ToolDelta: &assistant.ToolCallDelta{
						Key:       key,
						ID:        c.ID,
						Name:      c.Name,
						ArgsDelta: missing,
					},
				})
			}
			return emit(assistant.Event{Kind: assistant.EventPing})
		case "response.output_item.done":
			if len(ev.Item) > 0 {
				items.set(ev.OutputIndex, ev.Item)
				var it wireItem
				if json.Unmarshal(ev.Item, &it) == nil {
					switch it.Type {
					case "function_call":
						c, key, missing := asm.finish(it.ID, ev.OutputIndex, it.CallID, it.Name, it.Arguments)
						if missing != "" {
							return emit(assistant.Event{
								Kind: assistant.EventToolDelta,
								ToolDelta: &assistant.ToolCallDelta{
									Key:       key,
									ID:        c.ID,
									Name:      c.Name,
									ArgsDelta: missing,
								},
							})
						}
					case "web_search_call":
						kind, target := webMeta(it.Action)
						if prev, ok := webStarted[it.ID]; ok {
							if kind == "" {
								kind = prev.kind
							}
							if target == "" {
								target = prev.target
							}
						}
						step := &assistant.WebStep{ID: it.ID, Kind: kind, Target: target, Status: assistant.ActivityDone}
						outEv := assistant.Event{Kind: assistant.EventWeb, Web: step}
						if it.Status == "failed" {
							step.Status = assistant.ActivityFailed
							step.Reason = assistant.ErrUnavailable
						} else {
							billedSearches++
							outEv.Sources = webSources(it.Action)
						}
						return emit(outEv)
					case "message":
						var more []assistant.WebSource
						for _, c := range it.Content {
							if c.Type == "refusal" {
								sawRefusal = true
							}
							for _, ann := range c.Annotations {
								if ann.Type == "url_citation" && ann.URL != "" && !cited[ann.URL] {
									cited[ann.URL] = true
									more = append(more, citationSource(ann))
								}
							}
						}
						if len(more) > 0 {
							return emit(assistant.Event{Kind: assistant.EventSources, Sources: more})
						}
					}
				}
			}
			return emit(assistant.Event{Kind: assistant.EventPing})
		case "response.output_text.delta":
			if ev.Delta != "" {
				return emit(assistant.Event{Kind: assistant.EventText, Text: ev.Delta})
			}
		case "response.completed", "response.incomplete":
			if ev.Response != nil {
				status = ev.Response.Status
				if ev.Response.IncompleteDetails != nil {
					incompleteReason = ev.Response.IncompleteDetails.Reason
				}
				if len(ev.Response.Output) > 0 {
					respOutput = ev.Response.Output
				}
				if ev.Response.Usage != nil {
					usage = ev.Response.Usage
				}
			}
		case "response.failed":
			if ev.Response != nil && ev.Response.Error != nil {
				return assistant.StreamError(ev.Response.Error.Type, ev.Response.Error.Code, ev.Response.Error.Message)
			}
			return &assistant.Error{Category: assistant.ErrUnavailable, Detail: "response.failed"}
		case "error":
			if ev.Error != nil {
				return assistant.StreamError(ev.Error.Type, ev.Error.Code, ev.Error.Message)
			}
			return assistant.StreamError(ev.Type, ev.Code, ev.Message)
		}
		return emit(assistant.Event{Kind: assistant.EventPing})
	}
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			if err := flush(); err != nil {
				return res, err
			}
		case strings.HasPrefix(line, "data:"):
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
			data.WriteByte('\n')
		case strings.HasPrefix(line, ":"):
			if err := emit(assistant.Event{Kind: assistant.EventPing}); err != nil {
				return res, err
			}
		}
	}
	if err := sc.Err(); err != nil {
		return res, assistant.TransportError(ctx, err)
	}
	if err := flush(); err != nil {
		return res, err
	}
	if !gotEvent {
		return res, &assistant.Error{Category: assistant.ErrBadResponse, Detail: "empty stream"}
	}
	for _, c := range asm.calls {
		if c.Arguments == "" {
			c.Arguments = "{}"
		}
		if err := emit(assistant.Event{Kind: assistant.EventToolCall, ToolCall: c}); err != nil {
			return res, err
		}
	}
	res.Finish = finishReason(status, incompleteReason, len(asm.calls) > 0, sawRefusal)
	res.Usage = unify(usage)
	if billedSearches > 0 {
		res.Usage.Searches = &billedSearches
	}
	if n := items.ordered(); len(n) > 0 {
		res.Native = native(n)
	} else if len(respOutput) > 0 {
		res.Native = native(respOutput)
	}
	return res, nil
}

func webMeta(a *wireWebAction) (kind, target string) {
	if a == nil {
		return assistant.ToolWebSearch, ""
	}
	if a.Type == "open_page" {
		return assistant.ToolWebFetch, assistant.HostOf(a.URL)
	}
	target = strings.TrimSpace(a.Query)
	if target == "" && len(a.Queries) > 0 {
		target = strings.TrimSpace(strings.Join(a.Queries, " "))
	}
	if target == "" && a.URL != "" {
		target = assistant.HostOf(a.URL)
	}
	return assistant.ToolWebSearch, target
}

func webSources(a *wireWebAction) []assistant.WebSource {
	if a == nil {
		return nil
	}
	var out []assistant.WebSource
	for _, s := range a.Sources {
		u := strings.TrimSpace(s.URL)
		if u == "" {
			continue
		}
		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = assistant.HostOf(u)
		}
		kind := assistant.WebSourceSearch
		if a.Type == "open_page" {
			kind = assistant.WebSourceFetch
		}
		out = append(out, assistant.WebSource{Title: title, URL: u, Kind: kind})
	}
	if len(out) == 0 && a.Type == "open_page" && strings.TrimSpace(a.URL) != "" {
		u := strings.TrimSpace(a.URL)
		out = append(out, assistant.WebSource{Title: assistant.HostOf(u), URL: u, Kind: assistant.WebSourceFetch})
	}
	return out
}

func citationSource(ann wireAnnotation) assistant.WebSource {
	title := strings.TrimSpace(ann.Title)
	if title == "" {
		title = assistant.HostOf(ann.URL)
	}
	return assistant.WebSource{Title: title, URL: strings.TrimSpace(ann.URL), Kind: assistant.WebSourceSearch}
}

func finishReason(status, incompleteReason string, called, sawRefusal bool) assistant.FinishReason {
	if status == "incomplete" {
		if incompleteReason == "content_filter" {
			return assistant.FinishFiltered
		}
		return assistant.FinishLength
	}
	if called {
		return assistant.FinishToolCalls
	}
	if sawRefusal {
		return assistant.FinishFiltered
	}
	if status == "completed" {
		return assistant.FinishStop
	}
	return assistant.FinishOther
}

type itemList struct {
	indexed map[int]json.RawMessage
	extra   []json.RawMessage
}

func (l *itemList) set(index *int, raw json.RawMessage) {
	cp := append(json.RawMessage(nil), raw...)
	if index == nil {
		l.extra = append(l.extra, cp)
		return
	}
	if l.indexed == nil {
		l.indexed = map[int]json.RawMessage{}
	}
	l.indexed[*index] = cp
}

func (l *itemList) ordered() []json.RawMessage {
	if len(l.indexed) == 0 && len(l.extra) == 0 {
		return nil
	}
	maxIdx := -1
	for idx := range l.indexed {
		if idx > maxIdx {
			maxIdx = idx
		}
	}
	out := make([]json.RawMessage, 0, len(l.indexed)+len(l.extra))
	for i := 0; i <= maxIdx; i++ {
		if item, ok := l.indexed[i]; ok {
			out = append(out, item)
		}
	}
	return append(out, l.extra...)
}

type callAssembler struct {
	calls   []*assistant.ToolCall
	keys    map[*assistant.ToolCall]string
	byItem  map[string]*assistant.ToolCall
	byIndex map[int]*assistant.ToolCall
}

func (a *callAssembler) ensureMaps() {
	if a.keys == nil {
		a.keys = map[*assistant.ToolCall]string{}
	}
	if a.byItem == nil {
		a.byItem = map[string]*assistant.ToolCall{}
	}
	if a.byIndex == nil {
		a.byIndex = map[int]*assistant.ToolCall{}
	}
}

func (a *callAssembler) start(itemID string, index *int, callID, name, args string) (*assistant.ToolCall, string) {
	a.ensureMaps()
	c := a.lookup(itemID, index)
	if c == nil {
		c = &assistant.ToolCall{}
		a.keys[c] = "call-" + strconv.Itoa(len(a.calls))
		a.calls = append(a.calls, c)
	}
	if itemID != "" {
		a.byItem[itemID] = c
	}
	if index != nil {
		a.byIndex[*index] = c
	}
	if callID != "" {
		c.ID = callID
	} else if c.ID == "" && itemID != "" {
		c.ID = itemID
	}
	if name != "" {
		c.Name = name
	}
	if args != "" && c.Arguments == "" {
		c.Arguments = args
	}
	return c, a.keys[c]
}

func (a *callAssembler) lookup(itemID string, index *int) *assistant.ToolCall {
	if itemID != "" {
		if c, ok := a.byItem[itemID]; ok {
			return c
		}
	}
	if index != nil {
		if c, ok := a.byIndex[*index]; ok {
			return c
		}
	}
	return nil
}

func (a *callAssembler) appendArgs(itemID string, index *int, delta string) (*assistant.ToolCall, string) {
	c, key := a.start(itemID, index, "", "", "")
	c.Arguments += delta
	return c, key
}

func (a *callAssembler) setArgs(itemID string, index *int, args string) (*assistant.ToolCall, string, string) {
	c, key := a.start(itemID, index, "", "", "")
	if args == "" {
		return c, key, ""
	}
	var missing string
	if c.Arguments == "" {
		missing = args
	}
	c.Arguments = args
	return c, key, missing
}

func (a *callAssembler) finish(itemID string, index *int, callID, name, args string) (*assistant.ToolCall, string, string) {
	c, key := a.start(itemID, index, callID, name, "")
	if args == "" {
		return c, key, ""
	}
	var missing string
	if c.Arguments == "" {
		missing = args
	}
	c.Arguments = args
	return c, key, missing
}

func unify(u *wireUsage) assistant.Usage {
	var out assistant.Usage
	if u == nil {
		return out
	}
	out.Output = u.OutputTokens
	if u.OutputTokensDetails != nil {
		out.Reasoning = u.OutputTokensDetails.ReasoningTokens
	}
	if u.InputTokens != nil {
		in := *u.InputTokens
		if u.InputTokensDetails != nil {
			if u.InputTokensDetails.CachedTokens != nil {
				cached := *u.InputTokensDetails.CachedTokens
				out.CacheRead = &cached
				in = max(in-cached, 0)
			}
			out.CacheWrite = u.InputTokensDetails.CacheCreationTokens
		}
		out.Input = &in
	}
	return out
}

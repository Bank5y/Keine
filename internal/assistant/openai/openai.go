// Package openai is the model adapter for OpenAI-compatible Chat
// Completions endpoints (ADR 0008). It speaks the wire format with
// net/http and absorbs the quirks of compatible endpoints here, so the
// assistant loop only ever sees complete tool calls and one usage figure.
package openai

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
	rules        rules
	client       *http.Client
	// serial asks for no parallel tool calls
	serial bool
}

type thinkingMode int

const (
	thinkingNone thinkingMode = iota
	thinkingEnabledDisabled
	thinkingEnableBool
	thinkingReasoningEffort
	thinkingMiniMax
)

// rules are what a provider configuration (ADR 0008, ADR 0020) changes on the wire.
type rules struct {
	provider             assistant.Provider
	thinking             thinkingMode
	passReasoning        bool
	passThoughtSignature bool
	cacheHitMiss         bool
	// keepAutoOnNone keeps tool_choice as "auto" on wrap-up turns instead of
	// "none": DeepSeek V4/V4.1 disables its server-side DSML parser on
	// tool_choice="none" when tool history is present, leaking raw DSML into
	// content; keeping "auto" lets the parser intercept rogue tool calls so
	// Keine's loop can cleanly reject them.
	keepAutoOnNone bool
	// toolStream sends tool_stream: true when declaring tools on supported
	// GLM models (GLM-4.6/4.7 and GLM-5+). Without it, BigModel buffers an
	// entire tool_calls JSON server-side before emitting a single chunk,
	// starving the 30s stream idle timeout on large write_file calls and
	// disabling live file progress streaming.
	toolStream bool
	// prefixAt is the address whose beta continues an assistant message
	// as written (prefix completion), with thinking off: its docs say
	// nothing of thinking. Elsewhere the model is asked to go on.
	prefixAt string
}

// providerRules are the rules of each provider configuration; a plain
// endpoint has none.
var providerRules = map[assistant.Provider]rules{
	assistant.ProviderDeepSeek: {
		provider: assistant.ProviderDeepSeek, thinking: thinkingEnabledDisabled,
		passReasoning: true, cacheHitMiss: true, keepAutoOnNone: true,
		prefixAt: assistant.DefaultBaseURL(assistant.FormatOpenAI, assistant.ProviderDeepSeek),
	},
	assistant.ProviderOpenAI: {
		provider: assistant.ProviderOpenAI, thinking: thinkingReasoningEffort,
	},
	assistant.ProviderGemini: {
		provider: assistant.ProviderGemini, thinking: thinkingReasoningEffort,
		passReasoning: true, passThoughtSignature: true,
	},
	assistant.ProviderGLM: {
		provider: assistant.ProviderGLM, thinking: thinkingEnabledDisabled,
		passReasoning: true, toolStream: true,
	},
	assistant.ProviderKimi: {
		provider: assistant.ProviderKimi, thinking: thinkingEnabledDisabled,
		passReasoning: true,
	},
	assistant.ProviderMiniMax: {
		provider: assistant.ProviderMiniMax, thinking: thinkingMiniMax,
		passReasoning: true,
	},
	assistant.ProviderQwen: {
		provider: assistant.ProviderQwen, thinking: thinkingEnableBool,
		passReasoning: true,
	},
}

// New returns an adapter for the endpoint: BaseURL is the part before
// /chat/completions, Key may be empty for endpoints without auth, and the
// provider configuration (ADR 0008) adds that provider's rules.
func New(e assistant.Endpoint) *Adapter {
	client := e.Client
	if client == nil {
		client = http.DefaultClient
	}
	return &Adapter{baseURL: strings.TrimRight(e.BaseURL, "/"), key: e.Key, rules: providerRules[e.Provider], client: client, serial: e.Conservative}
}

func (a *Adapter) Stream(ctx context.Context, req assistant.Request, emit func(assistant.Event) error) (assistant.Result, error) {
	endpoint := a.baseURL + "/chat/completions"
	held := func() error { return nil }
	if req.Continues() {
		if a.rules.prefixAt != "" && a.baseURL == a.rules.prefixAt && !req.Thinking {
			endpoint = a.baseURL + "/beta/chat/completions"
		} else {
			req, emit, held = assistant.AskToContinue(req, emit)
		}
	}
	body, err := json.Marshal(a.wireRequest(req))
	if err != nil {
		return assistant.Result{}, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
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
	res, err := readStream(ctx, resp.Body, emit, a.rules)
	if err == nil {
		err = held()
	}
	return res, err
}

// --- request

type wireMessage struct {
	Role             string         `json:"role"`
	Content          *string        `json:"content"`
	ReasoningContent string         `json:"reasoning_content,omitempty"`
	ToolCalls        []wireToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string         `json:"tool_call_id,omitempty"`
	// Prefix: the reply goes on from this message as written
	Prefix bool `json:"prefix,omitempty"`
}

type wireToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
	ExtraContent json.RawMessage `json:"extra_content,omitempty"`
}

// native holds provider-specific per-call metadata (such as Gemini
// thought_signature on tool calls) for in-run pass-back only (ADR 0008).
type native struct {
	toolExtras map[string]json.RawMessage
}

type wireTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description,omitempty"`
		Parameters  json.RawMessage `json:"parameters,omitempty"`
	} `json:"function"`
}

func (a *Adapter) wireRequest(req assistant.Request) map[string]any {
	msgs := make([]wireMessage, 0, len(req.Messages))
	for _, m := range req.Messages {
		content := m.Content
		wm := wireMessage{Role: string(m.Role), Content: &content, ToolCallID: m.ToolCallID, Prefix: m.Prefix}
		if a.rules.passReasoning {
			// within a run, as it was (#115); a run's history never has any
			wm.ReasoningContent = m.Reasoning
		}
		if m.Role == assistant.RoleAssistant && content == "" && len(m.ToolCalls) > 0 {
			wm.Content = nil
		}
		var toolExtras map[string]json.RawMessage
		if a.rules.passThoughtSignature {
			if n, ok := m.Native.(native); ok {
				toolExtras = n.toolExtras
			}
		}
		for _, c := range m.ToolCalls {
			wc := wireToolCall{ID: c.ID, Type: "function"}
			wc.Function.Name, wc.Function.Arguments = c.Name, c.Arguments
			if len(toolExtras) > 0 {
				wc.ExtraContent = toolExtras[c.ID]
			}
			wm.ToolCalls = append(wm.ToolCalls, wc)
		}
		msgs = append(msgs, wm)
	}
	body := map[string]any{
		"model":          req.Model,
		"messages":       msgs,
		"stream":         true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if len(req.Tools) > 0 {
		tools := make([]wireTool, len(req.Tools))
		for i, t := range req.Tools {
			tools[i].Type = "function"
			tools[i].Function.Name, tools[i].Function.Description, tools[i].Function.Parameters = t.Name, t.Description, t.Parameters
		}
		body["tools"] = tools
		if a.rules.toolStream && supportsGLMToolStream(req.Model) {
			body["tool_stream"] = true
		}
		if a.serial {
			body["parallel_tool_calls"] = false
		}
		if req.ToolChoice != "" {
			tc := req.ToolChoice
			if tc == "none" && a.rules.keepAutoOnNone {
				tc = "auto"
			}
			body["tool_choice"] = tc
		}
	}
	if req.MaxTokens > 0 {
		body["max_tokens"] = req.MaxTokens
	}
	switch a.rules.thinking {
	case thinkingEnabledDisabled:
		body["thinking"] = map[string]string{"type": map[bool]string{true: "enabled", false: "disabled"}[req.Thinking]}
	case thinkingEnableBool:
		body["enable_thinking"] = req.Thinking
	case thinkingMiniMax:
		body["reasoning_split"] = true
		body["thinking"] = map[string]string{"type": map[bool]string{true: "adaptive", false: "disabled"}[req.Thinking]}
	case thinkingReasoningEffort:
		if req.Thinking {
			body["reasoning_effort"] = "medium"
		} else if effort := assistant.OffReasoningEffort(a.rules.provider, req.Model); effort != "" {
			body["reasoning_effort"] = effort
		}
	}
	return body
}

// supportsGLMToolStream reports whether a GLM model supports BigModel's
// tool_stream parameter (GLM-4.6, GLM-4.7, and GLM-5+ series). Older models
// such as glm-4-plus and glm-4.5-air may reject the parameter.
func supportsGLMToolStream(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	rest, ok := strings.CutPrefix(m, "glm-")
	if !ok || rest == "" {
		return false
	}
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == 0 {
		return false
	}
	major, err := strconv.Atoi(rest[:i])
	if err != nil {
		return false
	}
	if major >= 5 {
		return true
	}
	if major != 4 || i >= len(rest) || rest[i] != '.' {
		return false
	}
	rest = rest[i+1:]
	j := 0
	for j < len(rest) && rest[j] >= '0' && rest[j] <= '9' {
		j++
	}
	if j == 0 {
		return false
	}
	minor, err := strconv.Atoi(rest[:j])
	return err == nil && minor >= 6
}

// --- response

type chunk struct {
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			// Reasoning is the field name some gateways use instead.
			Reasoning        string            `json:"reasoning"`
			ReasoningDetails []reasoningDetail `json:"reasoning_details"`
			ToolCalls        []toolCallDelta   `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *wireUsage `json:"usage"`
	Error *wireError `json:"error"`
}

type reasoningDetail struct {
	Text string `json:"text"`
}

type toolCallDelta struct {
	// Index is missing on some endpoints.
	Index    *int   `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
	ExtraContent json.RawMessage `json:"extra_content"`
}

type wireUsage struct {
	PromptTokens        *int64 `json:"prompt_tokens"`
	CompletionTokens    *int64 `json:"completion_tokens"`
	PromptTokensDetails *struct {
		CachedTokens *int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
	CompletionTokensDetails *struct {
		ReasoningTokens *int64 `json:"reasoning_tokens"`
	} `json:"completion_tokens_details"`
	// DeepSeek's own counts of the prompt
	PromptCacheHitTokens  *int64 `json:"prompt_cache_hit_tokens"`
	PromptCacheMissTokens *int64 `json:"prompt_cache_miss_tokens"`
}

type wireError struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    any    `json:"code"`
}

func readStream(ctx context.Context, r io.Reader, emit func(assistant.Event) error, rules rules) (assistant.Result, error) {
	var (
		res      assistant.Result
		finish   string
		usage    *wireUsage
		asm      callAssembler
		gotChunk bool
	)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 8<<20)
	var data strings.Builder
	flush := func() error {
		payload := strings.TrimSpace(data.String())
		data.Reset()
		if payload == "" || payload == "[DONE]" {
			return nil
		}
		var c chunk
		if err := json.Unmarshal([]byte(payload), &c); err != nil {
			return &assistant.Error{Category: assistant.ErrBadResponse, Detail: "chunk: " + err.Error()}
		}
		if c.Error != nil {
			return assistant.StreamError(c.Error.Type, c.Error.Code, c.Error.Message)
		}
		gotChunk = true
		// a later usage replaces an earlier one: some endpoints repeat the
		// running total in every chunk, so adding them up would overcount
		if c.Usage != nil {
			usage = c.Usage
		}
		emitted := false
		for _, ch := range c.Choices {
			reasoningText := ch.Delta.ReasoningContent
			if reasoningText == "" {
				reasoningText = ch.Delta.Reasoning
			}
			if reasoningText == "" {
				for _, rd := range ch.Delta.ReasoningDetails {
					reasoningText += rd.Text
				}
			}
			if reasoningText != "" {
				emitted = true
				if err := emit(assistant.Event{Kind: assistant.EventReasoning, Text: reasoningText}); err != nil {
					return err
				}
			}
			if ch.Delta.Content != "" {
				emitted = true
				if err := emit(assistant.Event{Kind: assistant.EventText, Text: ch.Delta.Content}); err != nil {
					return err
				}
			}
			for _, d := range ch.Delta.ToolCalls {
				c, key := asm.add(d)
				emitted = true
				if err := emit(assistant.Event{
					Kind: assistant.EventToolDelta,
					ToolDelta: &assistant.ToolCallDelta{
						Key:       key,
						ID:        c.ID,
						Name:      c.Name,
						ArgsDelta: d.Function.Arguments,
					},
				}); err != nil {
					return err
				}
			}
			if ch.FinishReason != nil && *ch.FinishReason != "" {
				finish = *ch.FinishReason
			}
		}
		if !emitted {
			// empty thinking chunks, tool-call argument fragments, or usage-only
			// chunks still prove the upstream stream is alive (#294)
			if err := emit(assistant.Event{Kind: assistant.EventPing}); err != nil {
				return err
			}
		}
		return nil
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
	if !gotChunk {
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
	res.Finish = finishReason(finish, len(asm.calls) > 0)
	res.Usage = unify(usage)
	if rules.cacheHitMiss && usage != nil && usage.PromptCacheHitTokens != nil && usage.PromptCacheMissTokens != nil {
		hit, miss := *usage.PromptCacheHitTokens, *usage.PromptCacheMissTokens
		res.Usage.CacheRead, res.Usage.Input = &hit, &miss
	}
	if rules.passThoughtSignature && len(asm.extras) > 0 {
		extras := make(map[string]json.RawMessage, len(asm.extras))
		for c, raw := range asm.extras {
			if c.ID != "" && len(raw) > 0 {
				extras[c.ID] = raw
			}
		}
		if len(extras) > 0 {
			res.Native = native{toolExtras: extras}
		}
	}
	return res, nil
}

// finishReason trusts a call made over the endpoint's word, except that a
// cut-off output stays "length": its last call may be incomplete.
func finishReason(s string, called bool) assistant.FinishReason {
	if called && s != "length" {
		return assistant.FinishToolCalls
	}
	switch s {
	case "stop":
		return assistant.FinishStop
	case "length":
		return assistant.FinishLength
	case "tool_calls", "function_call":
		return assistant.FinishToolCalls
	case "content_filter":
		return assistant.FinishFiltered
	}
	return assistant.FinishOther
}

func unify(u *wireUsage) assistant.Usage {
	var out assistant.Usage
	if u == nil {
		return out
	}
	out.Output = u.CompletionTokens
	if u.CompletionTokensDetails != nil {
		out.Reasoning = u.CompletionTokensDetails.ReasoningTokens
	}
	if u.PromptTokens != nil {
		in := *u.PromptTokens
		if u.PromptTokensDetails != nil && u.PromptTokensDetails.CachedTokens != nil {
			cached := *u.PromptTokensDetails.CachedTokens
			out.CacheRead = &cached
			in -= cached
		}
		out.Input = &in
	}
	return out
}

// callAssembler puts streamed tool call fragments back together.
type callAssembler struct {
	calls   []*assistant.ToolCall
	keys    map[*assistant.ToolCall]string
	byIndex map[int]*assistant.ToolCall
	extras  map[*assistant.ToolCall]json.RawMessage
}

func (a *callAssembler) add(d toolCallDelta) (*assistant.ToolCall, string) {
	c := a.find(d)
	if c.ID == "" {
		c.ID = d.ID
	}
	// some endpoints repeat the whole name in every fragment
	if name := d.Function.Name; name != "" && name != c.Name {
		c.Name += name
	}
	c.Arguments += d.Function.Arguments
	if raw := bytes.TrimSpace(d.ExtraContent); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if a.extras == nil {
			a.extras = map[*assistant.ToolCall]json.RawMessage{}
		}
		a.extras[c] = append(json.RawMessage(nil), raw...)
	}
	return c, a.keys[c]
}

// find returns the call a fragment belongs to: by id when it has one (an
// unseen id starts a new call), else by index, else the latest call (some
// endpoints send neither on continuation fragments).
func (a *callAssembler) find(d toolCallDelta) *assistant.ToolCall {
	if a.byIndex == nil {
		a.byIndex = map[int]*assistant.ToolCall{}
	}
	if d.ID != "" {
		for _, c := range a.calls {
			if c.ID == d.ID {
				return c
			}
		}
		if d.Index != nil {
			if c, ok := a.byIndex[*d.Index]; ok && c.ID == "" {
				return c
			}
		}
		return a.start(d.Index)
	}
	if d.Index != nil {
		if c, ok := a.byIndex[*d.Index]; ok {
			return c
		}
		return a.start(d.Index)
	}
	if len(a.calls) == 0 {
		return a.start(nil)
	}
	return a.calls[len(a.calls)-1]
}

func (a *callAssembler) start(index *int) *assistant.ToolCall {
	if a.keys == nil {
		a.keys = map[*assistant.ToolCall]string{}
	}
	c := &assistant.ToolCall{}
	a.keys[c] = "call-" + strconv.Itoa(len(a.calls))
	a.calls = append(a.calls, c)
	if index != nil {
		a.byIndex[*index] = c
	}
	return c
}

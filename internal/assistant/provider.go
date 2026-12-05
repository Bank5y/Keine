package assistant

import (
	"net/http"
	"slices"
	"strings"
)

// Provider is a provider configuration (ADR 0008, ADR 0020): defaults and
// rules applied for an official provider (protocol, address, thinking
// toggle, in-run reasoning pass-back, usage mapping, and default model
// metadata).
type Provider string

const (
	// ProviderNone is a plain/custom endpoint of the interface format.
	ProviderNone      Provider = ""
	ProviderDeepSeek  Provider = "deepseek"
	ProviderOpenAI    Provider = "openai"
	ProviderAnthropic Provider = "anthropic"
	ProviderGemini    Provider = "gemini"
	ProviderGLM       Provider = "glm"
	ProviderKimi      Provider = "kimi"
	ProviderMiniMax   Provider = "minimax"
	ProviderQwen      Provider = "qwen"
)

// ProviderPreset is what choosing a provider fills in for the admin and
// reader own-model UI.
type ProviderPreset struct {
	ID                 Provider       `json:"id"`
	Name               string         `json:"name"`
	Format             string         `json:"format"`
	AllowedFormats     []string       `json:"allowedFormats,omitempty"`
	BaseURL            string         `json:"baseUrl"`
	DisplayName        string         `json:"displayName"`
	DefaultSearchRoute SearchRoute    `json:"defaultSearchRoute"`
	Models             []ModelDefault `json:"models"`
}

func (p ProviderPreset) allowsFormat(format string) bool {
	return format == p.Format || slices.Contains(p.AllowedFormats, format)
}

// ProviderPresets are the 8 official provider configurations (ADR 0020).
var ProviderPresets = []ProviderPreset{
	{
		ID: ProviderDeepSeek, Name: "DeepSeek", Format: FormatOpenAI,
		BaseURL: "https://api.deepseek.com", DisplayName: "DeepSeek",
		DefaultSearchRoute: RouteDeepSeek, Models: deepseekModels,
	},
	{
		ID: ProviderOpenAI, Name: "OpenAI", Format: FormatOpenAIResponses,
		AllowedFormats: []string{FormatOpenAIResponses, FormatOpenAI},
		BaseURL:        "https://api.openai.com/v1", DisplayName: "OpenAI",
		DefaultSearchRoute: RouteProvider, Models: openaiModels,
	},
	{
		ID: ProviderAnthropic, Name: "Anthropic", Format: FormatAnthropic,
		BaseURL: "https://api.anthropic.com", DisplayName: "Anthropic",
		DefaultSearchRoute: RouteProvider, Models: anthropicModels,
	},
	{
		ID: ProviderGemini, Name: "Gemini", Format: FormatOpenAI,
		BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai", DisplayName: "Gemini",
		DefaultSearchRoute: RouteAuto, Models: geminiModels,
	},
	{
		ID: ProviderGLM, Name: "GLM", Format: FormatOpenAI,
		BaseURL: "https://open.bigmodel.cn/api/paas/v4", DisplayName: "GLM",
		DefaultSearchRoute: RouteAuto, Models: glmModels,
	},
	{
		ID: ProviderKimi, Name: "Kimi", Format: FormatOpenAI,
		BaseURL: "https://api.moonshot.cn/v1", DisplayName: "Kimi",
		DefaultSearchRoute: RouteAuto, Models: kimiModels,
	},
	{
		ID: ProviderMiniMax, Name: "MiniMax", Format: FormatOpenAI,
		BaseURL: "https://api.minimaxi.com/v1", DisplayName: "MiniMax",
		DefaultSearchRoute: RouteAuto, Models: minimaxModels,
	},
	{
		ID: ProviderQwen, Name: "Qwen", Format: FormatOpenAI,
		BaseURL: "https://dashscope.aliyuncs.com/compatible-mode/v1", DisplayName: "Qwen",
		DefaultSearchRoute: RouteAuto, Models: qwenModels,
	},
}

// preset returns the preset of a provider; ok is false for none or an
// unknown one.
func preset(p Provider) (ProviderPreset, bool) {
	for _, pp := range ProviderPresets {
		if pp.ID == p {
			return pp, true
		}
	}
	return ProviderPreset{}, false
}

// Endpoint is how to reach a model: what an adapter is built for.
type Endpoint struct {
	Format   string
	Provider Provider
	BaseURL  string
	Key      string
	// Client is what the adapter calls through; nil is the default
	// client. A reader's own model gets the SSRF guard's (ADR 0010).
	Client *http.Client
	// Conservative takes the capabilities an endpoint of unknown make is
	// sure to have (ADR 0010): an OpenAI-compatible one is asked for no
	// parallel tool calls.
	Conservative bool
}

// FormatSpec is an interface format as its adapter declares it (ADR
// 0008): the default address, and whether the provider runs web_search and
// web_fetch itself.
type FormatSpec struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	BaseURL string `json:"baseUrl"`
	// ProviderWeb is what the provider's own search is like; the provider
	// route needs both.
	ProviderWeb ProviderWeb `json:"-"`
}

// ProviderWeb is a provider's own search as the provider route needs it:
// the model decides whether to search (tool_choice auto, never forced),
// and the search is declared alongside Keine's tools.
type ProviderWeb struct {
	ModelDecides bool
	WithTools    bool
}

// Usable tells whether the provider route can take it.
func (w ProviderWeb) Usable() bool { return w.ModelDecides && w.WithTools }

// Formats are the interface formats there are. Anthropic Messages and
// OpenAI Responses API offer provider-native search and fetch; OpenAI
// Chat Completions endpoints have none that qualify (#99).
var Formats = []FormatSpec{
	{ID: FormatOpenAI, Name: "OpenAI Chat Completions"},
	{ID: FormatOpenAIResponses, Name: "OpenAI Responses API", BaseURL: "https://api.openai.com/v1", ProviderWeb: ProviderWeb{ModelDecides: true, WithTools: true}},
	{ID: FormatAnthropic, Name: "Anthropic Messages", BaseURL: "https://api.anthropic.com", ProviderWeb: ProviderWeb{ModelDecides: true, WithTools: true}},
}

// formatOf returns a format; ok is false for an unknown one.
func formatOf(id string) (FormatSpec, bool) {
	for _, f := range Formats {
		if f.ID == id {
			return f, true
		}
	}
	return FormatSpec{}, false
}

// DefaultBaseURL is the address a model of the format and provider is at
// when none is given: the provider's, else the format's ("" for a plain
// OpenAI-compatible endpoint, which has none).
func DefaultBaseURL(format string, provider Provider) string {
	if p, ok := preset(provider); ok {
		return p.BaseURL
	}
	f, _ := formatOf(format)
	return f.BaseURL
}

// providerWeb tells whether models of the format can take the provider
// route.
func providerWeb(format string) bool {
	f, _ := formatOf(format)
	return f.ProviderWeb.Usable()
}

// OffReasoningEffort returns the lowest supported reasoning effort when
// thinking is switched off for provider/model, or "" when no reasoning
// parameter should be sent.
func OffReasoningEffort(provider Provider, model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	switch provider {
	case ProviderOpenAI:
		if strings.Contains(m, "-chat") {
			return ""
		}
		switch {
		case strings.HasPrefix(m, "gpt-5.1"), strings.HasPrefix(m, "gpt-5.2"), strings.HasPrefix(m, "gpt-5.4"):
			if strings.Contains(m, "-pro") {
				return "medium"
			}
			return "none"
		case m == "gpt-5", strings.HasPrefix(m, "gpt-5-"):
			if strings.Contains(m, "-pro") {
				return "high"
			}
			return "minimal"
		case strings.HasPrefix(m, "o1"), strings.HasPrefix(m, "o3"), strings.HasPrefix(m, "o4"):
			if strings.Contains(m, "-pro") {
				return "medium"
			}
			return "low"
		}
	case ProviderGemini:
		switch {
		case strings.HasPrefix(m, "gemini-2.5-flash"):
			return "none"
		case strings.HasPrefix(m, "gemini-2.5-pro"), strings.HasPrefix(m, "gemini-3"):
			return "low"
		}
	}
	return ""
}

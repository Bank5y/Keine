package assistant

import "strings"

// ModelDefault is the official default metadata for a known model (ADR 0020):
// context window, max output, default search route, thinking capability, and
// reference rates (credits per million tokens / per search).
type ModelDefault struct {
	Model            string      `json:"model"`
	ContextWindow    int         `json:"contextWindow"`
	MaxOutput        int         `json:"maxOutput"`
	SearchRoute      SearchRoute `json:"searchRoute"`
	SupportsThinking bool        `json:"supportsThinking"`
	Rates            Rates       `json:"rates"`
}

var deepseekModels = []ModelDefault{
	{
		Model: "deepseek-chat", ContextWindow: 128_000, MaxOutput: 8_192,
		SearchRoute: RouteDeepSeek, SupportsThinking: true,
		Rates: Rates{Input: 2, CacheRead: 0.2, CacheWrite: 2, Output: 8, Search: 0},
	},
	{
		Model: "deepseek-reasoner", ContextWindow: 128_000, MaxOutput: 65_536,
		SearchRoute: RouteDeepSeek, SupportsThinking: true,
		Rates: Rates{Input: 2, CacheRead: 0.2, CacheWrite: 2, Output: 8, Search: 0},
	},
	{
		Model: "deepseek-flash", ContextWindow: 1_000_000, MaxOutput: 65_536,
		SearchRoute: RouteDeepSeek, SupportsThinking: true,
		Rates: Rates{Input: 2, CacheRead: 0.2, CacheWrite: 2, Output: 8, Search: 0},
	},
}

var openaiModels = []ModelDefault{
	{
		Model: "gpt-5.4", ContextWindow: 1_050_000, MaxOutput: 128_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 2.5, CacheRead: 0.25, CacheWrite: 0, Output: 15, Search: 10},
	},
	{
		Model: "gpt-5.2", ContextWindow: 400_000, MaxOutput: 128_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 1.75, CacheRead: 0.175, CacheWrite: 0, Output: 14, Search: 10},
	},
	{
		Model: "gpt-5.1", ContextWindow: 400_000, MaxOutput: 128_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 1.25, CacheRead: 0.125, CacheWrite: 0, Output: 10, Search: 10},
	},
	{
		Model: "gpt-5", ContextWindow: 400_000, MaxOutput: 128_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 1.25, CacheRead: 0.125, CacheWrite: 0, Output: 10, Search: 10},
	},
	{
		Model: "gpt-5-mini", ContextWindow: 400_000, MaxOutput: 128_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 0.25, CacheRead: 0.025, CacheWrite: 0, Output: 2, Search: 10},
	},
	{
		Model: "gpt-5-nano", ContextWindow: 400_000, MaxOutput: 128_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 0.05, CacheRead: 0.005, CacheWrite: 0, Output: 0.4, Search: 10},
	},
	{
		Model: "gpt-4.1", ContextWindow: 1_047_576, MaxOutput: 32_768,
		SearchRoute: RouteProvider, SupportsThinking: false,
		Rates: Rates{Input: 2, CacheRead: 0.5, CacheWrite: 0, Output: 8, Search: 10},
	},
	{
		Model: "gpt-4.1-mini", ContextWindow: 1_047_576, MaxOutput: 32_768,
		SearchRoute: RouteProvider, SupportsThinking: false,
		Rates: Rates{Input: 0.4, CacheRead: 0.1, CacheWrite: 0, Output: 1.6, Search: 10},
	},
	{
		Model: "o3", ContextWindow: 200_000, MaxOutput: 100_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 2, CacheRead: 0.5, CacheWrite: 0, Output: 8, Search: 10},
	},
	{
		Model: "o4-mini", ContextWindow: 200_000, MaxOutput: 100_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 1.1, CacheRead: 0.275, CacheWrite: 0, Output: 4.4, Search: 10},
	},
}

var anthropicModels = []ModelDefault{
	{
		Model: "claude-opus-4-6", ContextWindow: 1_000_000, MaxOutput: 128_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 5, CacheRead: 0.5, CacheWrite: 6.25, Output: 25, Search: 10},
	},
	{
		Model: "claude-sonnet-4-6", ContextWindow: 1_000_000, MaxOutput: 64_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 3, CacheRead: 0.3, CacheWrite: 3.75, Output: 15, Search: 10},
	},
	{
		Model: "claude-haiku-4-5", ContextWindow: 200_000, MaxOutput: 64_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 1, CacheRead: 0.1, CacheWrite: 1.25, Output: 5, Search: 10},
	},
	{
		Model: "claude-sonnet-4-5", ContextWindow: 200_000, MaxOutput: 64_000,
		SearchRoute: RouteProvider, SupportsThinking: true,
		Rates: Rates{Input: 3, CacheRead: 0.3, CacheWrite: 3.75, Output: 15, Search: 10},
	},
}

var geminiModels = []ModelDefault{
	{
		Model: "gemini-2.5-pro", ContextWindow: 1_048_576, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 1.25, CacheRead: 0.125, CacheWrite: 0, Output: 10, Search: 0},
	},
	{
		Model: "gemini-2.5-flash", ContextWindow: 1_048_576, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.3, CacheRead: 0.03, CacheWrite: 0, Output: 2.5, Search: 0},
	},
	{
		Model: "gemini-2.5-flash-lite", ContextWindow: 1_048_576, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.1, CacheRead: 0.01, CacheWrite: 0, Output: 0.4, Search: 0},
	},
	{
		Model: "gemini-3.1-pro-preview", ContextWindow: 1_048_576, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 2, CacheRead: 0.2, CacheWrite: 0, Output: 12, Search: 0},
	},
	{
		Model: "gemini-3-flash-preview", ContextWindow: 1_048_576, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.5, CacheRead: 0.05, CacheWrite: 0, Output: 3, Search: 0},
	},
}

var glmModels = []ModelDefault{
	{
		Model: "glm-5", ContextWindow: 200_000, MaxOutput: 128_000,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 1, CacheRead: 0.2, CacheWrite: 0, Output: 4, Search: 0},
	},
	{
		Model: "glm-4.7", ContextWindow: 200_000, MaxOutput: 128_000,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.6, CacheRead: 0.12, CacheWrite: 0, Output: 2.2, Search: 0},
	},
	{
		Model: "glm-4.5-air", ContextWindow: 128_000, MaxOutput: 96_000,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.2, CacheRead: 0.04, CacheWrite: 0, Output: 1.1, Search: 0},
	},
	{
		Model: "glm-4-plus", ContextWindow: 128_000, MaxOutput: 16_384,
		SearchRoute: RouteAuto, SupportsThinking: false,
		Rates: Rates{Input: 0.7, CacheRead: 0, CacheWrite: 0, Output: 0.7, Search: 0},
	},
}

var kimiModels = []ModelDefault{
	{
		Model: "kimi-k2.5", ContextWindow: 262_144, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.6, CacheRead: 0.1, CacheWrite: 0, Output: 3, Search: 0},
	},
	{
		Model: "kimi-k2-thinking", ContextWindow: 262_144, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.6, CacheRead: 0.15, CacheWrite: 0, Output: 2.5, Search: 0},
	},
	{
		Model: "kimi-k2-0905-preview", ContextWindow: 262_144, MaxOutput: 32_768,
		SearchRoute: RouteAuto, SupportsThinking: false,
		Rates: Rates{Input: 0.6, CacheRead: 0.15, CacheWrite: 0, Output: 2.5, Search: 0},
	},
}

var minimaxModels = []ModelDefault{
	{
		Model: "MiniMax-M2.7", ContextWindow: 204_800, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.3, CacheRead: 0.03, CacheWrite: 0.375, Output: 1.2, Search: 0},
	},
	{
		Model: "MiniMax-M2.5", ContextWindow: 204_800, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.3, CacheRead: 0.03, CacheWrite: 0.375, Output: 1.2, Search: 0},
	},
	{
		Model: "MiniMax-M2.5-highspeed", ContextWindow: 204_800, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.6, CacheRead: 0.06, CacheWrite: 0.75, Output: 2.4, Search: 0},
	},
}

var qwenModels = []ModelDefault{
	{
		Model: "qwen3-max", ContextWindow: 262_144, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 1.2, CacheRead: 0.24, CacheWrite: 0, Output: 6, Search: 0},
	},
	{
		Model: "qwen-plus", ContextWindow: 1_000_000, MaxOutput: 32_768,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.4, CacheRead: 0.08, CacheWrite: 0, Output: 1.2, Search: 0},
	},
	{
		Model: "qwen-turbo", ContextWindow: 1_000_000, MaxOutput: 16_384,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.05, CacheRead: 0.01, CacheWrite: 0, Output: 0.2, Search: 0},
	},
	{
		Model: "qwen3.5-plus", ContextWindow: 1_000_000, MaxOutput: 65_536,
		SearchRoute: RouteAuto, SupportsThinking: true,
		Rates: Rates{Input: 0.4, CacheRead: 0.08, CacheWrite: 0, Output: 2, Search: 0},
	},
}

// LookupModelDefault finds official default metadata for modelID within
// provider (or across all 8 providers when provider is ProviderNone).
// It prefers an exact case-insensitive match and falls back to the longest
// dated/variant prefix match separated by '-' or ':'.
func LookupModelDefault(provider Provider, modelID string) (ModelDefault, bool) {
	id := strings.ToLower(strings.TrimSpace(modelID))
	if id == "" {
		return ModelDefault{}, false
	}
	var candidates []ModelDefault
	if provider != ProviderNone {
		p, ok := preset(provider)
		if !ok {
			return ModelDefault{}, false
		}
		candidates = p.Models
	} else {
		for _, p := range ProviderPresets {
			candidates = append(candidates, p.Models...)
		}
	}
	for _, c := range candidates {
		if strings.ToLower(c.Model) == id {
			return c, true
		}
	}
	var best ModelDefault
	bestLen := 0
	for _, c := range candidates {
		base := strings.ToLower(c.Model)
		if (strings.HasPrefix(id, base+"-") || strings.HasPrefix(id, base+":")) && len(base) > bestLen {
			best = c
			bestLen = len(base)
		}
	}
	if bestLen > 0 {
		return best, true
	}
	return ModelDefault{}, false
}

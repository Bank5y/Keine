package assistant

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// AnalysisSettings stores a reader's personal defaults for selection analysis
// and initial inquiry state (#308).
type AnalysisSettings struct {
	WebSearch bool `json:"webSearch"`
	Thinking  bool `json:"thinking"`
}

// DefaultAnalysisSettings returns the default personal preferences: web search
// on and thinking off.
func DefaultAnalysisSettings() AnalysisSettings {
	return AnalysisSettings{WebSearch: true, Thinking: false}
}

// ModelCapability describes whether the effective model for a turn kind
// supports web search and thinking, and why not when disabled.
type ModelCapability struct {
	WebSearch       bool   `json:"webSearch"`
	WebSearchReason string `json:"webSearchReason,omitempty"`
	Thinking        bool   `json:"thinking"`
	ThinkingReason  string `json:"thinkingReason,omitempty"`
	ModelName       string `json:"modelName,omitempty"`
	Source          string `json:"source,omitempty"`
}

// AICapabilities reports capabilities for the reader-controlled run kinds.
type AICapabilities struct {
	Analysis ModelCapability `json:"analysis"`
	Followup ModelCapability `json:"followup"`
}

// AnalysisSettings returns the reader's saved preferences, or defaults if unset.
func (s *Models) AnalysisSettings(ctx context.Context, userID int64) (AnalysisSettings, error) {
	var out AnalysisSettings
	err := s.db.QueryRow(ctx, "SELECT web_search, thinking FROM analysis_settings WHERE user_id = $1", userID).
		Scan(&out.WebSearch, &out.Thinking)
	if errors.Is(err, pgx.ErrNoRows) {
		return DefaultAnalysisSettings(), nil
	}
	return out, err
}

// SetAnalysisSettings persists the reader's personal analysis preferences.
func (s *Models) SetAnalysisSettings(ctx context.Context, userID int64, st AnalysisSettings) error {
	_, err := s.db.Exec(ctx, `
		INSERT INTO analysis_settings (user_id, web_search, thinking) VALUES ($1, $2, $3)
		ON CONFLICT (user_id) DO UPDATE SET web_search = EXCLUDED.web_search, thinking = EXCLUDED.thinking, updated_at = now()`,
		userID, st.WebSearch, st.Thinking)
	return err
}

// TurnCapability resolves the effective site model's capabilities for kind.
func (s *Models) TurnCapability(ctx context.Context, kind TurnKind) (ModelCapability, error) {
	var (
		name             string
		route            SearchRoute
		format           string
		provider         Provider
		supportsThinking bool
	)
	err := s.db.QueryRow(ctx, `
		SELECT m.display_name, m.search_route, m.format, m.provider, m.supports_thinking
		FROM turn_models t JOIN site_models m ON m.id = t.model_id
		WHERE t.kind = $1`, kind).
		Scan(&name, &route, &format, &provider, &supportsThinking)
	if errors.Is(err, pgx.ErrNoRows) {
		return ModelCapability{
			WebSearch:       false,
			WebSearchReason: "管理员尚未为该功能配置模型",
			Thinking:        false,
			ThinkingReason:  "管理员尚未为该功能配置模型",
			Source:          "site",
		}, nil
	}
	if err != nil {
		return ModelCapability{}, err
	}
	tv, err := s.Tavily(ctx)
	if err != nil {
		return ModelCapability{}, err
	}
	resolved, ok := Resolve(route, format, provider, tv.Set)
	cap := ModelCapability{
		WebSearch: ok && resolved != RouteOff,
		Thinking:  supportsThinking,
		ModelName: name,
		Source:    "site",
	}
	if !cap.WebSearch {
		if route == RouteOff {
			cap.WebSearchReason = "当前生效模型 " + name + " 已设置为不联网"
		} else {
			cap.WebSearchReason = "当前生效模型 " + name + " 没有可用的联网搜索路线"
		}
	}
	if !cap.Thinking {
		cap.ThinkingReason = "当前生效模型 " + name + " 不支持思考"
	}
	return cap, nil
}

// Capability returns what the reader's own model supports.
func (m OwnModel) Capability() ModelCapability {
	cap := ModelCapability{
		WebSearch: m.Search != RouteOff,
		Thinking:  m.SupportsThinking,
		ModelName: m.Label(),
		Source:    "own",
	}
	if !cap.WebSearch {
		cap.WebSearchReason = "当前自带模型已设为「不联网」，请先在「自带模型」中开启联网路线"
	}
	if !cap.Thinking {
		cap.ThinkingReason = "当前自带模型未启用「支持思考」"
	}
	return cap
}

// ApplyRunToggles applies user-requested web/thinking toggles to a resolved
// turn, clamped strictly by the model's declared capabilities.
func ApplyRunToggles(t Turn, toggles AnalysisSettings) Turn {
	if !(t.Searches() && toggles.WebSearch) {
		t.Web = nil
		t.ProviderWeb = false
	}
	t.Thinking = t.SupportsThinking && toggles.Thinking
	return t
}

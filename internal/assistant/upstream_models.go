package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

const (
	anthropicAPIVersion   = "2023-06-01"
	maxAnthropicModelPage = 10
)

// FetchFailedError is an upstream model listing failure. Only Category
// goes back to the caller; Cause is for the server log.
type FetchFailedError struct {
	Category Category
	Cause    error
}

func (e *FetchFailedError) Error() string {
	return fmt.Sprintf("model fetch failed: %v", e.Cause)
}

// UpstreamModel is one normalized entry returned when querying an
// endpoint's available models list, optionally enriched with official
// default metadata from the built-in catalog.
type UpstreamModel struct {
	ID          string        `json:"id"`
	DisplayName string        `json:"displayName,omitempty"`
	Defaults    *ModelDefault `json:"defaults,omitempty"`
}

// FetchModelsInput is the request to query available models from an
// upstream endpoint. An empty Key reuses the stored key when ModelID is set
// (admin) or when the reader has a saved own model.
type FetchModelsInput struct {
	Format   string   `json:"format"`
	Provider Provider `json:"provider"`
	BaseURL  string   `json:"baseUrl"`
	Key      string   `json:"key"`
	ModelID  *int64   `json:"modelId,omitempty"`
}

func validateEndpoint(format string, provider Provider, baseURL string) (resolvedFormat, resolvedURL, defaultDisplay string, problems []string) {
	resolvedFormat = strings.TrimSpace(format)
	resolvedURL = strings.TrimSpace(baseURL)
	if provider != ProviderNone {
		p, ok := preset(provider)
		switch {
		case !ok:
			problems = append(problems, "没有这个服务商配置")
		default:
			if resolvedFormat == "" {
				resolvedFormat = p.Format
			}
			if !p.allowsFormat(resolvedFormat) {
				problems = append(problems, p.Name+" 不支持该接口格式")
			} else {
				if resolvedURL == "" {
					resolvedURL = p.BaseURL
				}
				defaultDisplay = p.DisplayName
			}
		}
	}
	if f, ok := formatOf(resolvedFormat); !ok {
		problems = append(problems, "没有这种接口格式")
	} else if resolvedURL == "" {
		resolvedURL = f.BaseURL
	}
	if u, err := url.Parse(resolvedURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		problems = append(problems, "地址要以 http:// 或 https:// 开头")
	}
	return resolvedFormat, resolvedURL, defaultDisplay, problems
}

func fetchFailure(err error, key string) error {
	cause := err
	if key != "" {
		cause = errors.New(strings.ReplaceAll(err.Error(), key, "[key]"))
	}
	if c := CategoryOf(err); c != "" {
		return &FetchFailedError{Category: c, Cause: cause}
	}
	return &FetchFailedError{Category: ErrUnavailable, Cause: cause}
}

type upstreamModelEntry struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
	Name        string `json:"name"`
}

type upstreamModelsPage struct {
	Data    []upstreamModelEntry `json:"data"`
	Models  []upstreamModelEntry `json:"models"`
	HasMore bool                 `json:"has_more"`
	LastID  string               `json:"last_id"`
}

func fetchModelsPage(ctx context.Context, client *http.Client, targetURL string, e Endpoint) (upstreamModelsPage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return upstreamModelsPage{}, &FetchFailedError{Category: ErrInvalidRequest, Cause: err}
	}
	req.Header.Set("Accept", "application/json")
	if e.Format == FormatAnthropic {
		req.Header.Set("anthropic-version", anthropicAPIVersion)
		if e.Key != "" {
			req.Header.Set("x-api-key", e.Key)
		}
	} else if e.Key != "" {
		req.Header.Set("Authorization", "Bearer "+e.Key)
	}

	resp, err := client.Do(req)
	if err != nil {
		return upstreamModelsPage{}, fetchFailure(TransportError(ctx, err), e.Key)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return upstreamModelsPage{}, fetchFailure(StatusError(resp), e.Key)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return upstreamModelsPage{}, fetchFailure(TransportError(ctx, err), e.Key)
	}
	var payload upstreamModelsPage
	if err := json.Unmarshal(raw, &payload); err != nil {
		return upstreamModelsPage{}, &FetchFailedError{Category: ErrBadResponse, Cause: err}
	}
	return payload, nil
}

// FetchUpstreamModels queries the upstream provider's model listing
// endpoint and returns a sorted, deduplicated slice of normalized models.
func FetchUpstreamModels(ctx context.Context, e Endpoint) ([]UpstreamModel, error) {
	ctx, cancel := context.WithTimeout(ctx, testTimeout)
	defer cancel()

	client := e.Client
	if client == nil {
		client = http.DefaultClient
	}
	base := strings.TrimRight(strings.TrimSpace(e.BaseURL), "/")

	var allEntries []upstreamModelEntry
	if e.Format == FormatAnthropic {
		endpoint := base + "/v1/models?limit=100"
		if strings.HasSuffix(base, "/v1") {
			endpoint = base + "/models?limit=100"
		}
		afterID := ""
		for page := 0; page < maxAnthropicModelPage; page++ {
			targetURL := endpoint
			if afterID != "" {
				targetURL += "&after_id=" + url.QueryEscape(afterID)
			}
			p, err := fetchModelsPage(ctx, client, targetURL, e)
			if err != nil {
				return nil, err
			}
			allEntries = append(allEntries, p.Data...)
			if !p.HasMore || p.LastID == "" || p.LastID == afterID {
				break
			}
			afterID = p.LastID
		}
	} else {
		p, err := fetchModelsPage(ctx, client, base+"/models", e)
		if err != nil {
			return nil, err
		}
		allEntries = p.Data
		if len(allEntries) == 0 {
			allEntries = p.Models
		}
	}

	seen := map[string]bool{}
	out := make([]UpstreamModel, 0, len(allEntries))
	for _, entry := range allEntries {
		id := strings.TrimSpace(entry.ID)
		if id == "" {
			id = strings.TrimSpace(entry.Name)
		}
		if e.Provider == ProviderGemini {
			id = strings.TrimPrefix(id, "models/")
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		m := UpstreamModel{
			ID:          id,
			DisplayName: strings.TrimSpace(entry.DisplayName),
		}
		if d, ok := LookupModelDefault(e.Provider, id); ok {
			cp := d
			m.Defaults = &cp
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func fetchModelsWithKey(ctx context.Context, in FetchModelsInput, buildEndpoint func(format string, provider Provider, baseURL, key string) Endpoint, loadSavedKey func() (string, error)) ([]UpstreamModel, error) {
	format, baseURL, _, problems := validateEndpoint(in.Format, in.Provider, in.BaseURL)
	if len(problems) > 0 {
		return nil, &InvalidModelError{Problems: problems}
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		var err error
		if key, err = loadSavedKey(); err != nil {
			return nil, err
		}
	}
	return FetchUpstreamModels(ctx, buildEndpoint(format, in.Provider, baseURL, key))
}

// FetchModels queries available models for an admin-configured endpoint.
// When in.Key is empty and in.ModelID is provided, it decrypts and reuses
// the stored site model key.
func (s *Models) FetchModels(ctx context.Context, in FetchModelsInput) ([]UpstreamModel, error) {
	return fetchModelsWithKey(ctx, in, func(format string, provider Provider, baseURL, key string) Endpoint {
		return Endpoint{Format: format, Provider: provider, BaseURL: baseURL, Key: key}
	}, func() (string, error) {
		if in.ModelID == nil {
			return "", nil
		}
		sealed, _, err := s.current(ctx, *in.ModelID)
		if err != nil || len(sealed) == 0 {
			return "", err
		}
		return s.open(*in.ModelID, sealed)
	})
}

// FetchModels queries available models for a reader's own-model endpoint
// through the SSRF-guarded HTTP client. When in.Key is empty, it reuses
// the reader's stored own-model key if one exists.
func (s *OwnModels) FetchModels(ctx context.Context, user int64, in FetchModelsInput) ([]UpstreamModel, error) {
	if !s.open {
		return nil, ErrOwnModelsClosed
	}
	return fetchModelsWithKey(ctx, in, s.endpoint, func() (string, error) {
		before, ok, err := s.sealed(ctx, s.db, user, false)
		if err != nil || !ok || len(before.model) == 0 {
			return "", err
		}
		return s.openKey(before.model, ownKeyPurpose(user))
	})
}

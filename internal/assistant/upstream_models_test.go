package assistant_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Bank5y/keine/internal/assistant"
)

func TestFetchUpstreamModelsOpenAIAndResponses(t *testing.T) {
	for _, format := range []string{assistant.FormatOpenAI, assistant.FormatOpenAIResponses} {
		t.Run(format, func(t *testing.T) {
			var gotPath, gotAuth string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotAuth = r.Header.Get("Authorization")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"object":"list","data":[{"id":"gpt-5.4-2026-03-01"},{"id":"gpt-4.1"},{"id":"gpt-5.4-2026-03-01"},{"id":""}]}`))
			}))
			defer srv.Close()

			models, err := assistant.FetchUpstreamModels(context.Background(), assistant.Endpoint{
				Format:   format,
				Provider: assistant.ProviderOpenAI,
				BaseURL:  srv.URL + "/v1/",
				Key:      "sk-test-key",
			})
			if err != nil {
				t.Fatal(err)
			}
			if gotPath != "/v1/models" || gotAuth != "Bearer sk-test-key" {
				t.Fatalf("path=%q auth=%q", gotPath, gotAuth)
			}
			if len(models) != 2 || models[0].ID != "gpt-4.1" || models[1].ID != "gpt-5.4-2026-03-01" {
				t.Fatalf("models = %+v", models)
			}
			if models[0].Defaults == nil || models[0].Defaults.SupportsThinking != false || models[0].Defaults.SearchRoute != assistant.RouteProvider {
				t.Fatalf("gpt-4.1 defaults = %+v", models[0].Defaults)
			}
			if models[1].Defaults == nil || !models[1].Defaults.SupportsThinking || models[1].Defaults.ContextWindow != 1_050_000 {
				t.Fatalf("gpt-5.4 dated snapshot defaults = %+v", models[1].Defaults)
			}
		})
	}
}

func TestFetchUpstreamModelsAnthropicWithAndWithoutV1(t *testing.T) {
	for _, suffix := range []string{"", "/v1"} {
		t.Run("suffix_"+suffix, func(t *testing.T) {
			var gotPath, gotKey, gotVersion string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.RequestURI()
				gotKey = r.Header.Get("x-api-key")
				gotVersion = r.Header.Get("anthropic-version")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"data":[{"id":"claude-sonnet-4-6-20260217","display_name":"Claude Sonnet 4.6"}]}`))
			}))
			defer srv.Close()

			models, err := assistant.FetchUpstreamModels(context.Background(), assistant.Endpoint{
				Format:   assistant.FormatAnthropic,
				Provider: assistant.ProviderAnthropic,
				BaseURL:  srv.URL + suffix,
				Key:      "sk-ant-123",
			})
			if err != nil {
				t.Fatal(err)
			}
			if gotPath != "/v1/models?limit=100" || gotKey != "sk-ant-123" || gotVersion != "2023-06-01" {
				t.Fatalf("path=%q key=%q version=%q", gotPath, gotKey, gotVersion)
			}
			if len(models) != 1 || models[0].ID != "claude-sonnet-4-6-20260217" || models[0].DisplayName != "Claude Sonnet 4.6" {
				t.Fatalf("models = %+v", models)
			}
			if models[0].Defaults == nil || !models[0].Defaults.SupportsThinking || models[0].Defaults.SearchRoute != assistant.RouteProvider {
				t.Fatalf("defaults = %+v", models[0].Defaults)
			}
		})
	}

	t.Run("pagination", func(t *testing.T) {
		var uris []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			uris = append(uris, r.URL.RequestURI())
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Query().Get("after_id") == "" {
				_, _ = w.Write([]byte(`{"data":[{"id":"claude-opus-4-6"}],"has_more":true,"last_id":"claude-opus-4-6"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-haiku-4-5"}],"has_more":false,"last_id":"claude-haiku-4-5"}`))
		}))
		defer srv.Close()

		models, err := assistant.FetchUpstreamModels(context.Background(), assistant.Endpoint{
			Format:   assistant.FormatAnthropic,
			Provider: assistant.ProviderAnthropic,
			BaseURL:  srv.URL,
			Key:      "sk-ant-123",
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(uris) != 2 || uris[0] != "/v1/models?limit=100" || uris[1] != "/v1/models?limit=100&after_id=claude-opus-4-6" {
			t.Fatalf("uris = %v", uris)
		}
		if len(models) != 2 || models[0].ID != "claude-haiku-4-5" || models[1].ID != "claude-opus-4-6" {
			t.Fatalf("models = %+v", models)
		}
	})
}

func TestFetchUpstreamModelsGeminiNormalizationAndCatalog(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"models/gemini-2.5-flash"},{"id":"gemini-2.5-pro"}]}`))
	}))
	defer srv.Close()

	models, err := assistant.FetchUpstreamModels(context.Background(), assistant.Endpoint{
		Format:   assistant.FormatOpenAI,
		Provider: assistant.ProviderGemini,
		BaseURL:  srv.URL,
		Key:      "gem-key",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "gemini-2.5-flash" || models[1].ID != "gemini-2.5-pro" {
		t.Fatalf("models = %+v", models)
	}
	if models[0].Defaults == nil || !models[0].Defaults.SupportsThinking || models[0].Defaults.ContextWindow != 1_048_576 {
		t.Fatalf("gemini defaults = %+v", models[0].Defaults)
	}
}

func TestFetchUpstreamModelsErrorsAndKeyScrubbing(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		want   assistant.Category
	}{
		{401, `{"error":{"message":"invalid key sk-super-secret"}}`, assistant.ErrAuth},
		{404, `not found`, assistant.ErrNotFound},
		{429, `rate limited`, assistant.ErrRateLimited},
		{500, `upstream error`, assistant.ErrUnavailable},
		{200, `not-json`, assistant.ErrBadResponse},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		_, err := assistant.FetchUpstreamModels(context.Background(), assistant.Endpoint{
			Format:  assistant.FormatOpenAI,
			BaseURL: srv.URL,
			Key:     "sk-super-secret",
		})
		srv.Close()
		tf, ok := err.(*assistant.FetchFailedError)
		if !ok || tf.Category != tc.want {
			t.Fatalf("%d %q: got %T %+v, want FetchFailedError category %q", tc.status, tc.body, err, err, tc.want)
		}
		if strings.Contains(tf.Cause.Error(), "sk-super-secret") {
			t.Fatalf("key leaked in FetchFailedError.Cause: %v", tf.Cause)
		}
	}
}

func TestResolveSearchRoutesAcrossAllEightProviders(t *testing.T) {
	cases := []struct {
		provider assistant.Provider
		format   string
		tavily   bool
		want     assistant.SearchRoute
		wantOK   bool
	}{
		{assistant.ProviderDeepSeek, assistant.FormatOpenAI, false, assistant.RouteDeepSeek, true},
		{assistant.ProviderOpenAI, assistant.FormatOpenAIResponses, false, assistant.RouteProvider, true},
		{assistant.ProviderOpenAI, assistant.FormatOpenAI, true, assistant.RouteTavily, true},
		{assistant.ProviderOpenAI, assistant.FormatOpenAI, false, assistant.RouteAuto, false},
		{assistant.ProviderAnthropic, assistant.FormatAnthropic, false, assistant.RouteProvider, true},
		{assistant.ProviderGemini, assistant.FormatOpenAI, true, assistant.RouteTavily, true},
		{assistant.ProviderGemini, assistant.FormatOpenAI, false, assistant.RouteAuto, false},
		{assistant.ProviderGLM, assistant.FormatOpenAI, true, assistant.RouteTavily, true},
		{assistant.ProviderKimi, assistant.FormatOpenAI, true, assistant.RouteTavily, true},
		{assistant.ProviderMiniMax, assistant.FormatOpenAI, true, assistant.RouteTavily, true},
		{assistant.ProviderQwen, assistant.FormatOpenAI, true, assistant.RouteTavily, true},
	}
	for _, tc := range cases {
		got, ok := assistant.Resolve(assistant.RouteAuto, tc.format, tc.provider, tc.tavily)
		if got != tc.want || ok != tc.wantOK {
			t.Errorf("%s/%s (tavily=%v): got (%q, %v), want (%q, %v)",
				tc.provider, tc.format, tc.tavily, got, ok, tc.want, tc.wantOK)
		}
	}
}

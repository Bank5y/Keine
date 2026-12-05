package lookup

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

const (
	defaultGoogleURL = "https://translation.googleapis.com/language/translate/v2"
	googleMaxItems   = 128
)

type googleTranslator struct {
	endpoint string
	key      string
	client   *http.Client
}

func newGoogleTranslator(cfg APIConfig, endpoints APIEndpoints, client *http.Client) *googleTranslator {
	ep := endpoints.Google
	if ep == "" {
		ep = defaultGoogleURL
	}
	return &googleTranslator{endpoint: ep, key: cfg.Key, client: client}
}

func (g *googleTranslator) Provider() Provider { return ProviderGoogle }

func (g *googleTranslator) Translate(ctx context.Context, text string) (string, error) {
	return translateSingle(ctx, g, text)
}

func (g *googleTranslator) TranslateBatch(ctx context.Context, texts []string) ([]string, error) {
	return chunkBatch(ctx, texts, googleMaxItems, func(ctx context.Context, batch []string) ([]string, error) {
		return g.send(ctx, batch, "text")
	})
}

func (g *googleTranslator) TranslateBatchProtected(ctx context.Context, texts []string) ([]string, error) {
	return translateBatchProtected(ctx, texts, googleMaxItems,
		encodeHTMLNotranslate,
		func(ctx context.Context, batch []string) ([]string, error) {
			return g.send(ctx, batch, "html")
		},
		decodeHTMLNotranslate,
	)
}

func (g *googleTranslator) requestURL() (string, error) {
	u, err := url.Parse(g.endpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	q.Set("key", g.key)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (g *googleTranslator) send(ctx context.Context, texts []string, format string) ([]string, error) {
	reqURL, err := g.requestURL()
	if err != nil {
		return nil, wrapTranslateErr(ReasonError, err, g.key)
	}
	escaped := url.QueryEscape(g.key)
	status, raw, err := postJSON(ctx, g.client, reqURL, nil,
		struct {
			Q      []string `json:"q"`
			Target string   `json:"target"`
			Format string   `json:"format"`
		}{Q: texts, Target: "zh-CN", Format: format},
		g.key, escaped,
	)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, classifyGoogleError(status, raw, g.key, escaped)
	}
	var resp struct {
		Data struct {
			Translations []struct {
				TranslatedText string `json:"translatedText"`
			} `json:"translations"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, wrapTranslateErr(ReasonError, err, g.key, escaped)
	}
	if len(resp.Data.Translations) != len(texts) {
		return nil, newTranslateErr(ReasonError, fmt.Sprintf("google returned %d translations for %d texts", len(resp.Data.Translations), len(texts)), g.key, escaped)
	}
	out := make([]string, len(resp.Data.Translations))
	for i, tr := range resp.Data.Translations {
		out[i] = tr.TranslatedText
	}
	return out, nil
}

func classifyGoogleError(status int, raw []byte, secrets ...string) error {
	var body struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
			Errors  []struct {
				Reason string `json:"reason"`
			} `json:"errors"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &body)

	reasons := make([]string, 0, len(body.Error.Errors))
	for _, e := range body.Error.Errors {
		reasons = append(reasons, strings.ToLower(e.Reason))
	}
	msg := strings.ToLower(body.Error.Message)
	st := strings.ToUpper(body.Error.Status)

	reason := ReasonError
	switch {
	case status == http.StatusUnauthorized:
		reason = ReasonInvalidKey
	case hasAny(reasons, "keyinvalid") || strings.Contains(msg, "api key") || strings.Contains(msg, "api_key_invalid"):
		reason = ReasonInvalidKey
	case hasAny(reasons, "dailylimitexceeded", "userratelimitexceeded", "quotaexceeded") ||
		(status == http.StatusForbidden || status == http.StatusTooManyRequests) && (st == "RESOURCE_EXHAUSTED" || strings.Contains(msg, "quota") || strings.Contains(msg, "limit exceeded")):
		reason = ReasonQuota
	case status == http.StatusForbidden:
		reason = ReasonInvalidKey
	}
	return newTranslateErr(reason, fmt.Sprintf("google status %d: %s", status, raw), secrets...)
}

func hasAny(haystack []string, needles ...string) bool {
	for _, h := range haystack {
		for _, n := range needles {
			if h == n {
				return true
			}
		}
	}
	return false
}

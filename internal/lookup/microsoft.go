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
	defaultMicrosoftURL = "https://api.cognitive.microsofttranslator.com/translate"
	microsoftMaxItems   = 100
)

type microsoftTranslator struct {
	endpoint string
	key      string
	region   string
	client   *http.Client
}

func newMicrosoftTranslator(cfg APIConfig, endpoints APIEndpoints, client *http.Client) *microsoftTranslator {
	ep := endpoints.Microsoft
	if ep == "" {
		ep = defaultMicrosoftURL
	}
	return &microsoftTranslator{endpoint: ep, key: cfg.Key, region: strings.TrimSpace(cfg.Region), client: client}
}

func (m *microsoftTranslator) Provider() Provider { return ProviderMicrosoft }

func (m *microsoftTranslator) Translate(ctx context.Context, text string) (string, error) {
	return translateSingle(ctx, m, text)
}

func (m *microsoftTranslator) TranslateBatch(ctx context.Context, texts []string) ([]string, error) {
	return chunkBatch(ctx, texts, microsoftMaxItems, func(ctx context.Context, batch []string) ([]string, error) {
		return m.send(ctx, batch, "")
	})
}

func (m *microsoftTranslator) TranslateBatchProtected(ctx context.Context, texts []string) ([]string, error) {
	return translateBatchProtected(ctx, texts, microsoftMaxItems,
		encodeHTMLNotranslate,
		func(ctx context.Context, batch []string) ([]string, error) {
			return m.send(ctx, batch, "html")
		},
		decodeHTMLNotranslate,
	)
}

func (m *microsoftTranslator) requestURL(textType string) (string, error) {
	u, err := url.Parse(m.endpoint)
	if err != nil {
		return "", err
	}
	q := u.Query()
	if q.Get("api-version") == "" {
		q.Set("api-version", "3.0")
	}
	if q.Get("to") == "" {
		q.Set("to", "zh-Hans")
	}
	if textType != "" {
		q.Set("textType", textType)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (m *microsoftTranslator) send(ctx context.Context, texts []string, textType string) ([]string, error) {
	reqURL, err := m.requestURL(textType)
	if err != nil {
		return nil, wrapTranslateErr(ReasonError, err, m.key)
	}
	type item struct {
		Text string `json:"Text"`
	}
	payload := make([]item, len(texts))
	for i, t := range texts {
		payload[i] = item{Text: t}
	}
	headers := map[string]string{"Ocp-Apim-Subscription-Key": m.key}
	if m.region != "" {
		headers["Ocp-Apim-Subscription-Region"] = m.region
	}
	status, raw, err := postJSON(ctx, m.client, reqURL, headers, payload, m.key)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, classifyMicrosoftError(status, raw, m.key)
	}
	var resp []struct {
		Translations []struct {
			Text string `json:"text"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, wrapTranslateErr(ReasonError, err, m.key)
	}
	if len(resp) != len(texts) {
		return nil, newTranslateErr(ReasonError, fmt.Sprintf("microsoft returned %d items for %d texts", len(resp), len(texts)), m.key)
	}
	out := make([]string, len(resp))
	for i, r := range resp {
		if len(r.Translations) == 0 {
			return nil, newTranslateErr(ReasonError, "microsoft returned item without translations", m.key)
		}
		out[i] = r.Translations[0].Text
	}
	return out, nil
}

func classifyMicrosoftError(status int, raw []byte, secrets ...string) error {
	var body struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &body)
	codePrefix := body.Error.Code / 1000
	msg := strings.ToLower(body.Error.Message)

	reason := ReasonError
	switch {
	case status == http.StatusUnauthorized || codePrefix == 401:
		reason = ReasonInvalidKey
	case status == http.StatusForbidden || codePrefix == 403 || (status == http.StatusTooManyRequests && strings.Contains(msg, "quota")):
		reason = ReasonQuota
	}
	return newTranslateErr(reason, fmt.Sprintf("microsoft status %d: %s", status, raw), secrets...)
}

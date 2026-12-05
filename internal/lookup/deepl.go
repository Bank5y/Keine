package lookup

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

const (
	defaultDeepLFreeURL = "https://api-free.deepl.com/v2/translate"
	defaultDeepLProURL  = "https://api.deepl.com/v2/translate"
	deeplMaxItems       = 50
)

type deeplTranslator struct {
	endpoint string
	key      string
	client   *http.Client
}

func newDeepLTranslator(cfg APIConfig, endpoints APIEndpoints, client *http.Client) *deeplTranslator {
	ep := endpoints.DeepLFree
	if cfg.DeepLTier == DeepLTierPro {
		ep = endpoints.DeepLPro
		if ep == "" {
			ep = defaultDeepLProURL
		}
	} else if ep == "" {
		ep = defaultDeepLFreeURL
	}
	return &deeplTranslator{endpoint: ep, key: cfg.Key, client: client}
}

func (d *deeplTranslator) Provider() Provider { return ProviderDeepL }

func (d *deeplTranslator) Translate(ctx context.Context, text string) (string, error) {
	return translateSingle(ctx, d, text)
}

func (d *deeplTranslator) TranslateBatch(ctx context.Context, texts []string) ([]string, error) {
	return chunkBatch(ctx, texts, deeplMaxItems, func(ctx context.Context, batch []string) ([]string, error) {
		return d.send(ctx, batch, false)
	})
}

func (d *deeplTranslator) TranslateBatchProtected(ctx context.Context, texts []string) ([]string, error) {
	return translateBatchProtected(ctx, texts, deeplMaxItems,
		func(s string) (string, []string) {
			return encodeTagged(s, func(i int) string { return fmt.Sprintf(`<x id="%d"/>`, i) })
		},
		func(ctx context.Context, batch []string) ([]string, error) {
			return d.send(ctx, batch, true)
		},
		func(s string, tokens []string) string {
			return decodeTagged(s, tokens, deeplTagPattern)
		},
	)
}

func (d *deeplTranslator) send(ctx context.Context, texts []string, xmlTags bool) ([]string, error) {
	type deeplRequest struct {
		Text        []string `json:"text"`
		TargetLang  string   `json:"target_lang"`
		TagHandling string   `json:"tag_handling,omitempty"`
		IgnoreTags  []string `json:"ignore_tags,omitempty"`
	}
	req := deeplRequest{Text: texts, TargetLang: "ZH-HANS"}
	if xmlTags {
		req.TagHandling = "xml"
		req.IgnoreTags = []string{"x"}
	}
	status, raw, err := postJSON(ctx, d.client, d.endpoint,
		map[string]string{"Authorization": "DeepL-Auth-Key " + d.key},
		req,
		d.key,
	)
	if err != nil {
		return nil, err
	}
	switch status {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, newTranslateErr(ReasonInvalidKey, fmt.Sprintf("deepl status %d: %s", status, raw), d.key)
	case 456:
		return nil, newTranslateErr(ReasonQuota, fmt.Sprintf("deepl quota exceeded: %s", raw), d.key)
	default:
		return nil, newTranslateErr(ReasonError, fmt.Sprintf("deepl status %d: %s", status, raw), d.key)
	}
	var resp struct {
		Translations []struct {
			Text string `json:"text"`
		} `json:"translations"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, wrapTranslateErr(ReasonError, err, d.key)
	}
	if len(resp.Translations) != len(texts) {
		return nil, newTranslateErr(ReasonError, fmt.Sprintf("deepl returned %d translations for %d texts", len(resp.Translations), len(texts)), d.key)
	}
	out := make([]string, len(resp.Translations))
	for i, tr := range resp.Translations {
		out[i] = tr.Text
	}
	return out, nil
}

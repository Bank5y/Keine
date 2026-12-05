package lookup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

var (
	ErrBadAPIProvider    = errors.New("unknown translation API provider")
	ErrBadDeepLTier      = errors.New("deepl tier must be free or pro")
	ErrNoAPIKey          = errors.New("no translation API key configured")
	ErrAPIKeyRequired    = errors.New("translation API key is required")
	ErrAPISecretRequired = errors.New("translation API secret is required")
	ErrAPINotConfigured  = errors.New("translation API provider not configured")
	ErrMasterKeyMissing  = errors.New("no master key to store translation API keys")
	ErrAPIKeyUnreadable  = errors.New("stored translation API key cannot be decrypted")
)

// Provider identifies an external translation API service (#278).
type Provider string

const (
	ProviderDeepL     Provider = "deepl"
	ProviderGoogle    Provider = "google"
	ProviderMicrosoft Provider = "microsoft"
	ProviderYoudao    Provider = "youdao"
)

// Providers lists all supported external translation API providers in display order.
var Providers = []Provider{ProviderDeepL, ProviderGoogle, ProviderMicrosoft, ProviderYoudao}

const (
	DeepLTierFree = "free"
	DeepLTierPro  = "pro"
)

// Valid reports whether p is a supported translation API provider.
func (p Provider) Valid() bool {
	switch p {
	case ProviderDeepL, ProviderGoogle, ProviderMicrosoft, ProviderYoudao:
		return true
	}
	return false
}

// DisplayName is the user-facing provider name shown in settings and card credits.
func (p Provider) DisplayName() string {
	switch p {
	case ProviderDeepL:
		return "DeepL"
	case ProviderGoogle:
		return "Google 翻译"
	case ProviderMicrosoft:
		return "微软 Translator"
	case ProviderYoudao:
		return "有道智云"
	default:
		return string(p)
	}
}

// Translator translates single selections or batches of sentences into Simplified Chinese.
// TranslateBatchProtected preserves ⟦...⟧ placeholders across providers for full-paper translation.
type Translator interface {
	Provider() Provider
	Translate(ctx context.Context, text string) (string, error)
	TranslateBatch(ctx context.Context, texts []string) ([]string, error)
	TranslateBatchProtected(ctx context.Context, texts []string) ([]string, error)
}

// APIConfig holds decrypted credentials and provider options for building a Translator.
type APIConfig struct {
	Provider  Provider
	Key       string
	Secret    string
	DeepLTier string
	Region    string
}

// APIEndpoints overrides default provider URLs for testing or proxying.
type APIEndpoints struct {
	DeepLFree   string
	DeepLPro    string
	Google      string
	Microsoft   string
	Youdao      string
	YoudaoBatch string
}

// TranslateError carries a classified failure reason from a translation API call.
type TranslateError struct {
	Reason Reason
	Cause  error
}

func (e *TranslateError) Error() string {
	if e.Cause != nil {
		return fmt.Sprintf("translation api (%s): %v", e.Reason, e.Cause)
	}
	return fmt.Sprintf("translation api (%s)", e.Reason)
}

func (e *TranslateError) Unwrap() error { return e.Cause }

// ErrorReason returns the classified Reason for err (defaulting to ReasonError).
func ErrorReason(err error) Reason {
	var te *TranslateError
	if errors.As(err, &te) && te.Reason != "" {
		return te.Reason
	}
	return ReasonError
}

func redactKey(msg string, secrets ...string) string {
	for _, s := range secrets {
		if s != "" {
			msg = strings.ReplaceAll(msg, s, "[key]")
		}
	}
	return msg
}

func newTranslateErr(reason Reason, msg string, secrets ...string) error {
	return &TranslateError{Reason: reason, Cause: errors.New(redactKey(msg, secrets...))}
}

func wrapTranslateErr(reason Reason, err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	redacted := redactKey(msg, secrets...)
	if redacted == msg {
		return &TranslateError{Reason: reason, Cause: err}
	}
	return &TranslateError{Reason: reason, Cause: errors.New(redacted)}
}

const (
	apiCallTimeout    = 30 * time.Second
	maxAPIResponseLen = 4 << 20
)

// NewTranslator builds a Translator for cfg using client (which should come from netguard.Policy.Client).
func NewTranslator(cfg APIConfig, endpoints APIEndpoints, client *http.Client) (Translator, error) {
	if !cfg.Provider.Valid() {
		return nil, ErrBadAPIProvider
	}
	if strings.TrimSpace(cfg.Key) == "" {
		return nil, &TranslateError{Reason: ReasonNoKey, Cause: ErrNoAPIKey}
	}
	if cfg.Provider == ProviderYoudao && strings.TrimSpace(cfg.Secret) == "" {
		return nil, &TranslateError{Reason: ReasonNoKey, Cause: ErrNoAPIKey}
	}
	if client == nil {
		client = http.DefaultClient
	}
	switch cfg.Provider {
	case ProviderDeepL:
		return newDeepLTranslator(cfg, endpoints, client), nil
	case ProviderGoogle:
		return newGoogleTranslator(cfg, endpoints, client), nil
	case ProviderMicrosoft:
		return newMicrosoftTranslator(cfg, endpoints, client), nil
	case ProviderYoudao:
		return newYoudaoTranslator(cfg, endpoints, client), nil
	default:
		return nil, ErrBadAPIProvider
	}
}

func doAPIRequest(ctx context.Context, client *http.Client, method, endpoint string, headers map[string]string, body []byte, secrets ...string) (int, []byte, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, apiCallTimeout)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, nil, wrapTranslateErr(ReasonError, err, secrets...)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, wrapTranslateErr(ReasonError, err, secrets...)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxAPIResponseLen))
	if err != nil {
		return resp.StatusCode, nil, wrapTranslateErr(ReasonError, err, secrets...)
	}
	return resp.StatusCode, raw, nil
}

func postJSON(ctx context.Context, client *http.Client, endpoint string, headers map[string]string, payload any, secrets ...string) (int, []byte, error) {
	b, err := json.Marshal(payload)
	if err != nil {
		return 0, nil, wrapTranslateErr(ReasonError, err, secrets...)
	}
	h := map[string]string{"Content-Type": "application/json"}
	for k, v := range headers {
		h[k] = v
	}
	return doAPIRequest(ctx, client, http.MethodPost, endpoint, h, b, secrets...)
}

func chunkBatch(ctx context.Context, texts []string, maxItems int, fn func(context.Context, []string) ([]string, error)) ([]string, error) {
	if len(texts) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(texts))
	for i := 0; i < len(texts); i += maxItems {
		end := min(i+maxItems, len(texts))
		part, err := fn(ctx, texts[i:end])
		if err != nil {
			return nil, err
		}
		if len(part) != end-i {
			return nil, newTranslateErr(ReasonError, fmt.Sprintf("translation count mismatch: got %d, want %d", len(part), end-i))
		}
		out = append(out, part...)
	}
	return out, nil
}

func translateSingle(ctx context.Context, t Translator, text string) (string, error) {
	out, err := t.TranslateBatch(ctx, []string{text})
	if err != nil {
		return "", err
	}
	if len(out) != 1 {
		return "", newTranslateErr(ReasonError, "empty translation response")
	}
	return out[0], nil
}

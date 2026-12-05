package lookup

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	defaultYoudaoURL      = "https://openapi.youdao.com/api"
	defaultYoudaoBatchURL = "https://openapi.youdao.com/v2/api"
	youdaoMaxItems        = 20
)

type youdaoTranslator struct {
	singleEndpoint string
	batchEndpoint  string
	appKey         string
	appSecret      string
	client         *http.Client
}

func newYoudaoTranslator(cfg APIConfig, endpoints APIEndpoints, client *http.Client) *youdaoTranslator {
	single := endpoints.Youdao
	if single == "" {
		single = defaultYoudaoURL
	}
	batch := endpoints.YoudaoBatch
	if batch == "" {
		batch = defaultYoudaoBatchURL
	}
	return &youdaoTranslator{
		singleEndpoint: single,
		batchEndpoint:  batch,
		appKey:         cfg.Key,
		appSecret:      cfg.Secret,
		client:         client,
	}
}

func (y *youdaoTranslator) Provider() Provider { return ProviderYoudao }

func (y *youdaoTranslator) Translate(ctx context.Context, text string) (string, error) {
	raw, err := y.post(ctx, y.singleEndpoint, []string{text})
	if err != nil {
		return "", err
	}
	var resp struct {
		ErrorCode   string   `json:"errorCode"`
		Translation []string `json:"translation"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", wrapTranslateErr(ReasonError, err, y.appKey, y.appSecret)
	}
	if resp.ErrorCode != "0" {
		return "", classifyYoudaoError(resp.ErrorCode, raw, y.appKey, y.appSecret)
	}
	if len(resp.Translation) == 0 {
		return "", newTranslateErr(ReasonError, "youdao returned empty translation", y.appKey, y.appSecret)
	}
	return resp.Translation[0], nil
}

func (y *youdaoTranslator) TranslateBatch(ctx context.Context, texts []string) ([]string, error) {
	return chunkBatch(ctx, texts, youdaoMaxItems, y.sendBatch)
}

func (y *youdaoTranslator) TranslateBatchProtected(ctx context.Context, texts []string) ([]string, error) {
	return translateBatchProtected(ctx, texts, youdaoMaxItems, encodeOpaque, y.sendBatch, decodeOpaque)
}

func (y *youdaoTranslator) sendBatch(ctx context.Context, texts []string) ([]string, error) {
	raw, err := y.post(ctx, y.batchEndpoint, texts)
	if err != nil {
		return nil, err
	}
	var resp struct {
		ErrorCode        string `json:"errorCode"`
		ErrorIndex       []int  `json:"errorIndex"`
		TranslateResults []struct {
			Translation string `json:"translation"`
		} `json:"translateResults"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, wrapTranslateErr(ReasonError, err, y.appKey, y.appSecret)
	}
	if resp.ErrorCode != "0" {
		return nil, classifyYoudaoError(resp.ErrorCode, raw, y.appKey, y.appSecret)
	}
	if len(resp.ErrorIndex) > 0 || len(resp.TranslateResults) != len(texts) {
		return nil, newTranslateErr(ReasonError, fmt.Sprintf("youdao batch mismatch: results=%d want=%d errors=%v", len(resp.TranslateResults), len(texts), resp.ErrorIndex), y.appKey, y.appSecret)
	}
	out := make([]string, len(resp.TranslateResults))
	for i, r := range resp.TranslateResults {
		out[i] = r.Translation
	}
	return out, nil
}

func (y *youdaoTranslator) post(ctx context.Context, endpoint string, texts []string) ([]byte, error) {
	salt, err := newUUIDv4()
	if err != nil {
		return nil, wrapTranslateErr(ReasonError, err, y.appKey, y.appSecret)
	}
	curtime := strconv.FormatInt(time.Now().Unix(), 10)
	input := youdaoInput(strings.Join(texts, ""))
	sum := sha256.Sum256([]byte(y.appKey + input + salt + curtime + y.appSecret))
	sign := hex.EncodeToString(sum[:])

	form := url.Values{}
	for _, t := range texts {
		form.Add("q", t)
	}
	form.Set("from", "auto")
	form.Set("to", "zh-CHS")
	form.Set("appKey", y.appKey)
	form.Set("salt", salt)
	form.Set("curtime", curtime)
	form.Set("signType", "v3")
	form.Set("sign", sign)

	status, raw, err := doAPIRequest(ctx, y.client, http.MethodPost, endpoint,
		map[string]string{"Content-Type": "application/x-www-form-urlencoded"},
		[]byte(form.Encode()), y.appKey, y.appSecret)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		reason := ReasonError
		if status == http.StatusUnauthorized || status == http.StatusForbidden {
			reason = ReasonInvalidKey
		}
		return nil, newTranslateErr(reason, fmt.Sprintf("youdao status %d: %s", status, raw), y.appKey, y.appSecret)
	}
	return raw, nil
}

func youdaoInput(raw string) string {
	u := utf16.Encode([]rune(raw))
	if len(u) <= 20 {
		return raw
	}
	return string(utf16.Decode(u[:10])) + strconv.Itoa(len(u)) + string(utf16.Decode(u[len(u)-10:]))
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func classifyYoudaoError(code string, raw []byte, secrets ...string) error {
	reason := ReasonError
	switch code {
	case "108", "110", "111", "202":
		reason = ReasonInvalidKey
	case "401":
		reason = ReasonQuota
	}
	return newTranslateErr(reason, fmt.Sprintf("youdao errorCode %s: %s", code, raw), secrets...)
}

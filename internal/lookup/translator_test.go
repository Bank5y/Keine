package lookup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/Bank5y/keine/internal/netguard"
)

// Seam: internal/lookup public provider/mode/error-classification types.
// Catches: provider display names, valid mode/provider checks, error reason extraction.
// Misses: outbound HTTP wire format and PostgreSQL storage (covered in later slices).
func TestProviderMetadataAndErrorReasons(t *testing.T) {
	if ModeAPI != "api" || SourceAPI != "api" {
		t.Fatalf("unexpected api constants: mode=%q source=%q", ModeAPI, SourceAPI)
	}
	wantNames := map[Provider]string{
		ProviderDeepL:     "DeepL",
		ProviderGoogle:    "Google 翻译",
		ProviderMicrosoft: "微软 Translator",
		ProviderYoudao:    "有道智云",
	}
	for p, want := range wantNames {
		if !p.Valid() {
			t.Errorf("provider %q should be valid", p)
		}
		if got := p.DisplayName(); got != want {
			t.Errorf("provider %q display name = %q, want %q", p, got, want)
		}
	}
	if Provider("bing").Valid() {
		t.Error("unknown provider should not be valid")
	}
	if err := fmt.Errorf("wrap: %w", &TranslateError{Reason: ReasonQuota, Cause: errors.New("limit")}); ErrorReason(err) != ReasonQuota {
		t.Errorf("ErrorReason = %q, want %q", ErrorReason(err), ReasonQuota)
	}
	if got := ErrorReason(errors.New("boom")); got != ReasonError {
		t.Errorf("plain error Reason = %q, want %q", got, ReasonError)
	}
}

func testLoopbackClient() *http.Client {
	return (netguard.Policy{Networks: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}}).Client()
}

// Seam: lookup.NewTranslator for DeepL (Free & Pro) over netguard.Policy.Client.
// Catches: Free vs Pro URL selection, DeepL-Auth-Key header, request/response JSON,
// error status classification (401/403 -> invalid_key, 456 -> quota, 429/5xx -> error),
// and netguard SSRF protection.
func TestDeepLTranslator(t *testing.T) {
	var gotAuth, gotPath string
	var gotBody struct {
		Text       []string `json:"text"`
		TargetLang string   `json:"target_lang"`
	}
	status := http.StatusOK
	replyBody := ""

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(replyBody))
			return
		}
		var tr []map[string]string
		for _, txt := range gotBody.Text {
			tr = append(tr, map[string]string{"detected_source_language": "EN", "text": "译:" + txt})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"translations": tr})
	}))
	defer srv.Close()

	ep := APIEndpoints{DeepLFree: srv.URL + "/free/v2/translate", DeepLPro: srv.URL + "/pro/v2/translate"}
	client := testLoopbackClient()

	// Free tier
	free, err := NewTranslator(APIConfig{Provider: ProviderDeepL, Key: "dl-free-key:fx", DeepLTier: DeepLTierFree}, ep, client)
	if err != nil {
		t.Fatal(err)
	}
	got, err := free.Translate(context.Background(), "hello")
	if err != nil {
		t.Fatal(err)
	}
	if got != "译:hello" || gotPath != "/free/v2/translate" || gotAuth != "DeepL-Auth-Key dl-free-key:fx" || gotBody.TargetLang != "ZH-HANS" {
		t.Fatalf("free mismatch: got=%q path=%q auth=%q body=%+v", got, gotPath, gotAuth, gotBody)
	}

	// Pro tier batch
	pro, err := NewTranslator(APIConfig{Provider: ProviderDeepL, Key: "dl-pro-key-1234", DeepLTier: DeepLTierPro}, ep, client)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := pro.TranslateBatch(context.Background(), []string{"one", "two"})
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/pro/v2/translate" || !reflect.DeepEqual(batch, []string{"译:one", "译:two"}) {
		t.Fatalf("pro batch mismatch: path=%q batch=%v", gotPath, batch)
	}

	// Error classification
	for _, tc := range []struct {
		code int
		want Reason
	}{
		{http.StatusUnauthorized, ReasonInvalidKey},
		{http.StatusForbidden, ReasonInvalidKey},
		{456, ReasonQuota},
		{http.StatusTooManyRequests, ReasonError},
		{http.StatusInternalServerError, ReasonError},
	} {
		status = tc.code
		replyBody = `{"message":"err dl-pro-key-1234"}`
		_, err := pro.Translate(context.Background(), "hello")
		if err == nil || ErrorReason(err) != tc.want {
			t.Errorf("status %d: err=%v reason=%q want=%q", tc.code, err, ErrorReason(err), tc.want)
		}
		if strings.Contains(err.Error(), "dl-pro-key-1234") {
			t.Errorf("error leaked secret key: %v", err)
		}
	}

	// Empty key -> ReasonNoKey
	if _, err := NewTranslator(APIConfig{Provider: ProviderDeepL, Key: ""}, ep, client); ErrorReason(err) != ReasonNoKey {
		t.Errorf("empty key reason=%q", ErrorReason(err))
	}

	// Default netguard policy blocks loopback http
	guarded, err := NewTranslator(APIConfig{Provider: ProviderDeepL, Key: "dl-free-key:fx"}, ep, (netguard.Policy{}).Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := guarded.Translate(context.Background(), "hello"); !netguard.Blocked(err) && !strings.Contains(err.Error(), netguard.ErrBlocked.Error()) {
		t.Errorf("expected netguard block, got %v", err)
	}
}

// Seam: lookup.NewTranslator for Google Cloud Translation v2.
// Catches: ?key=... query parameter, format="text" JSON request, >128 batch chunking,
// data.translations parsing, error classification (keyInvalid vs quotaExceeded vs 5xx), key scrubbing.
func TestGoogleTranslator(t *testing.T) {
	var calls int
	var gotKey string
	var gotBody struct {
		Q      []string `json:"q"`
		Target string   `json:"target"`
		Format string   `json:"format"`
	}
	status := http.StatusOK
	replyBody := ""

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		gotKey = r.URL.Query().Get("key")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(replyBody))
			return
		}
		var tr []map[string]string
		for _, q := range gotBody.Q {
			tr = append(tr, map[string]string{"translatedText": "谷:" + q})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"translations": tr}})
	}))
	defer srv.Close()

	ep := APIEndpoints{Google: srv.URL + "/language/translate/v2"}
	tr, err := NewTranslator(APIConfig{Provider: ProviderGoogle, Key: "goog-secret-key"}, ep, testLoopbackClient())
	if err != nil {
		t.Fatal(err)
	}
	got, err := tr.Translate(context.Background(), "attention <math>")
	if err != nil {
		t.Fatal(err)
	}
	if got != "谷:attention <math>" || gotKey != "goog-secret-key" || gotBody.Target != "zh-CN" || gotBody.Format != "text" {
		t.Fatalf("single mismatch: got=%q key=%q body=%+v", got, gotKey, gotBody)
	}

	// Chunking > 128 strings
	calls = 0
	many := make([]string, 130)
	for i := range many {
		many[i] = fmt.Sprintf("s%d", i)
	}
	batch, err := tr.TranslateBatch(context.Background(), many)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(batch) != 130 || batch[129] != "谷:s129" {
		t.Fatalf("chunk mismatch: calls=%d len=%d last=%q", calls, len(batch), batch[129])
	}

	// Error classification
	for _, tc := range []struct {
		code int
		body string
		want Reason
	}{
		{400, `{"error":{"code":400,"message":"API key not valid. goog-secret-key","errors":[{"reason":"keyInvalid"}]}}`, ReasonInvalidKey},
		{403, `{"error":{"code":403,"message":"Daily Limit Exceeded","errors":[{"reason":"dailyLimitExceeded"}]}}`, ReasonQuota},
		{429, `{"error":{"code":429,"status":"RESOURCE_EXHAUSTED","message":"Quota exceeded"}}`, ReasonQuota},
		{503, `{"error":{"code":503,"message":"unavailable"}}`, ReasonError},
	} {
		status = tc.code
		replyBody = tc.body
		_, err := tr.Translate(context.Background(), "hello")
		if err == nil || ErrorReason(err) != tc.want {
			t.Errorf("code %d (%s): err=%v reason=%q want=%q", tc.code, tc.body, err, ErrorReason(err), tc.want)
		}
		if strings.Contains(err.Error(), "goog-secret-key") {
			t.Errorf("error leaked key: %v", err)
		}
	}
}

// Seam: lookup.NewTranslator for Microsoft Translator v3.
// Catches: api-version=3.0 & to=zh-Hans query params, Subscription-Key header,
// optional Subscription-Region header (omitted when empty), [{"Text":...}] body,
// response parsing, and 401/403/429/5xx error classification.
func TestMicrosoftTranslator(t *testing.T) {
	var gotKey, gotRegion, gotAPIVersion, gotTo string
	var hasRegion bool
	var gotBody []struct {
		Text string `json:"Text"`
	}
	status := http.StatusOK
	replyBody := ""

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("Ocp-Apim-Subscription-Key")
		_, hasRegion = r.Header["Ocp-Apim-Subscription-Region"]
		gotRegion = r.Header.Get("Ocp-Apim-Subscription-Region")
		gotAPIVersion = r.URL.Query().Get("api-version")
		gotTo = r.URL.Query().Get("to")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if status != http.StatusOK {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(replyBody))
			return
		}
		var out []map[string]any
		for _, item := range gotBody {
			out = append(out, map[string]any{"translations": []map[string]string{{"text": "微:" + item.Text, "to": "zh-Hans"}}})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()

	ep := APIEndpoints{Microsoft: srv.URL + "/translate"}

	// Global resource (no region header)
	global, err := NewTranslator(APIConfig{Provider: ProviderMicrosoft, Key: "ms-key-1234"}, ep, testLoopbackClient())
	if err != nil {
		t.Fatal(err)
	}
	got, err := global.Translate(context.Background(), "hello")
	if err != nil {
		t.Fatal(err)
	}
	if got != "微:hello" || gotKey != "ms-key-1234" || hasRegion || gotAPIVersion != "3.0" || gotTo != "zh-Hans" {
		t.Fatalf("global mismatch: got=%q key=%q hasRegion=%v ver=%q to=%q", got, gotKey, hasRegion, gotAPIVersion, gotTo)
	}

	// Regional resource (sends Region header)
	regional, err := NewTranslator(APIConfig{Provider: ProviderMicrosoft, Key: "ms-key-1234", Region: "eastasia"}, ep, testLoopbackClient())
	if err != nil {
		t.Fatal(err)
	}
	batch, err := regional.TranslateBatch(context.Background(), []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if !hasRegion || gotRegion != "eastasia" || !reflect.DeepEqual(batch, []string{"微:a", "微:b"}) {
		t.Fatalf("regional mismatch: hasRegion=%v region=%q batch=%v", hasRegion, gotRegion, batch)
	}

	// Error classification
	for _, tc := range []struct {
		code int
		body string
		want Reason
	}{
		{401, `{"error":{"code":401000,"message":"The request is not authorized because credentials are missing or invalid. ms-key-1234"}}`, ReasonInvalidKey},
		{403, `{"error":{"code":403000,"message":"The operation is not allowed because the subscription has exceeded its free quota."}}`, ReasonQuota},
		{429, `{"error":{"code":429000,"message":"The server rejected the request because the client has exceeded request limits."}}`, ReasonError},
		{500, `internal error`, ReasonError},
	} {
		status = tc.code
		replyBody = tc.body
		_, err := regional.Translate(context.Background(), "hello")
		if err == nil || ErrorReason(err) != tc.want {
			t.Errorf("code %d: err=%v reason=%q want=%q", tc.code, err, ErrorReason(err), tc.want)
		}
		if strings.Contains(err.Error(), "ms-key-1234") {
			t.Errorf("error leaked key: %v", err)
		}
	}
}

// Seam: lookup.NewTranslator for Youdao Zhiyun (/api single & /v2/api batch).
// Catches: appKey+appSecret requirement, form-urlencoded single vs multi-q batch,
// v3 SHA-256 signature including >20 char input truncation, errorCode classification.
func TestYoudaoTranslator(t *testing.T) {
	const appKey = "yd-app-key-1234"
	const appSecret = "yd-app-secret-5678"

	verifySign := func(t *testing.T, qs []string, form map[string][]string) {
		t.Helper()
		get := func(k string) string {
			if vs := form[k]; len(vs) > 0 {
				return vs[0]
			}
			return ""
		}
		if get("appKey") != appKey || get("signType") != "v3" || get("from") != "auto" || get("to") != "zh-CHS" {
			t.Fatalf("unexpected form fields: %v", form)
		}
		raw := strings.Join(qs, "")
		u := utf16.Encode([]rune(raw))
		input := raw
		if len(u) > 20 {
			input = string(utf16.Decode(u[:10])) + strconv.Itoa(len(u)) + string(utf16.Decode(u[len(u)-10:]))
		}
		sum := sha256.Sum256([]byte(appKey + input + get("salt") + get("curtime") + appSecret))
		wantSign := hex.EncodeToString(sum[:])
		if get("sign") != wantSign {
			t.Fatalf("sign = %q, want %q (input=%q)", get("sign"), wantSign, input)
		}
	}

	errCode := "0"
	httpStatus := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		qs := r.PostForm["q"]
		verifySign(t, qs, r.PostForm)
		if httpStatus != http.StatusOK {
			w.WriteHeader(httpStatus)
			_, _ = w.Write([]byte("server error " + appSecret))
			return
		}
		if errCode != "0" {
			_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": errCode})
			return
		}
		switch r.URL.Path {
		case "/api":
			_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": "0", "translation": []string{"道:" + qs[0]}})
		case "/v2/api":
			var results []map[string]string
			for _, q := range qs {
				results = append(results, map[string]string{"query": q, "translation": "道:" + q})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": "0", "errorIndex": []int{}, "translateResults": results})
		default:
			t.Fatalf("unexpected path %q", r.URL.Path)
		}
	}))
	defer srv.Close()

	ep := APIEndpoints{Youdao: srv.URL + "/api", YoudaoBatch: srv.URL + "/v2/api"}
	if _, err := NewTranslator(APIConfig{Provider: ProviderYoudao, Key: appKey, Secret: ""}, ep, testLoopbackClient()); ErrorReason(err) != ReasonNoKey {
		t.Fatalf("missing secret reason = %q", ErrorReason(err))
	}

	tr, err := NewTranslator(APIConfig{Provider: ProviderYoudao, Key: appKey, Secret: appSecret}, ep, testLoopbackClient())
	if err != nil {
		t.Fatal(err)
	}

	// Short single (<= 20 chars)
	if got, err := tr.Translate(context.Background(), "hello"); err != nil || got != "道:hello" {
		t.Fatalf("short single: got=%q err=%v", got, err)
	}
	// Long single (> 20 chars, tests input truncation)
	long := "This sentence is definitely longer than twenty characters."
	if got, err := tr.Translate(context.Background(), long); err != nil || got != "道:"+long {
		t.Fatalf("long single: got=%q err=%v", got, err)
	}
	// Batch (> 20 combined chars, tests /v2/api multi-q)
	batch, err := tr.TranslateBatch(context.Background(), []string{"First long sentence.", "Second long sentence."})
	if err != nil || !reflect.DeepEqual(batch, []string{"道:First long sentence.", "道:Second long sentence."}) {
		t.Fatalf("batch: got=%v err=%v", batch, err)
	}

	// Error codes & status
	for _, tc := range []struct {
		http int
		code string
		want Reason
	}{
		{200, "108", ReasonInvalidKey},
		{200, "110", ReasonInvalidKey},
		{200, "111", ReasonInvalidKey},
		{200, "202", ReasonInvalidKey},
		{200, "401", ReasonQuota},
		{200, "411", ReasonError},
		{500, "0", ReasonError},
	} {
		httpStatus = tc.http
		errCode = tc.code
		_, err := tr.Translate(context.Background(), "hello")
		if err == nil || ErrorReason(err) != tc.want {
			t.Errorf("http=%d code=%s: err=%v reason=%q want=%q", tc.http, tc.code, err, ErrorReason(err), tc.want)
		}
		if strings.Contains(err.Error(), appKey) || strings.Contains(err.Error(), appSecret) {
			t.Errorf("error leaked credentials: %v", err)
		}
	}
}

// Seam: lookup.Translator.TranslateBatchProtected across DeepL, Google, Microsoft, Youdao.
// Catches: XML/HTML/opaque placeholder wrapping & unwrapping, XML/HTML escaping of < & > ",
// literal tag-like text safety, reordering/whitespace/fullwidth tolerance, and keeping plain
// Translate/TranslateBatch untouched.
func TestTranslatorProtectedPlaceholders(t *testing.T) {
	t.Run("deepl", func(t *testing.T) {
		var gotReq struct {
			Text        []string `json:"text"`
			TargetLang  string   `json:"target_lang"`
			TagHandling string   `json:"tag_handling"`
			IgnoreTags  []string `json:"ignore_tags"`
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotReq = struct {
				Text        []string `json:"text"`
				TargetLang  string   `json:"target_lang"`
				TagHandling string   `json:"tag_handling"`
				IgnoreTags  []string `json:"ignore_tags"`
			}{}
			if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
				t.Fatal(err)
			}
			out := make([]map[string]string, len(gotReq.Text))
			for i, s := range gotReq.Text {
				switch i {
				case 0:
					// Reorder tags and preserve XML-escaped chars + whitespace inside tag.
					out[i] = map[string]string{"text": `如果 x &lt; y &amp; z &gt; 0，关于 <x id="1" /> 参见 <x id="0"/>。`}
				case 1:
					out[i] = map[string]string{"text": "字面 &lt;x id=&#34;0&#34;/&gt; 和 <x id='0'></x>：" + s}
				default:
					out[i] = map[string]string{"text": "译:" + s}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"translations": out})
		}))
		defer srv.Close()

		ep := APIEndpoints{DeepLFree: srv.URL}
		tr, err := NewTranslator(APIConfig{Provider: ProviderDeepL, Key: "dl-key:fx", DeepLTier: DeepLTierFree}, ep, testLoopbackClient())
		if err != nil {
			t.Fatal(err)
		}
		// Plain TranslateBatch keeps no tag_handling.
		if _, err := tr.TranslateBatch(context.Background(), []string{"plain <x>"}); err != nil {
			t.Fatal(err)
		}
		if gotReq.TagHandling != "" || len(gotReq.IgnoreTags) != 0 || gotReq.Text[0] != "plain <x>" {
			t.Fatalf("plain TranslateBatch altered request: %+v", gotReq)
		}

		got, err := tr.TranslateBatchProtected(context.Background(), []string{
			"If x < y & z > 0, see ⟦c1⟧ and ⟦m1⟧.",
			`Literal <x id="0"/> and ⟦m2⟧`,
			"Only a < b & c > d.",
		})
		if err != nil {
			t.Fatal(err)
		}
		if gotReq.TagHandling != "xml" || !reflect.DeepEqual(gotReq.IgnoreTags, []string{"x"}) {
			t.Fatalf("protected deepl request flags: %+v", gotReq)
		}
		if !strings.Contains(gotReq.Text[0], "&lt;") || !strings.Contains(gotReq.Text[0], `<x id="0"/>`) || !strings.Contains(gotReq.Text[0], `<x id="1"/>`) {
			t.Fatalf("unexpected encoded deepl payload: %q", gotReq.Text[0])
		}
		want := []string{
			"如果 x < y & z > 0，关于 ⟦m1⟧ 参见 ⟦c1⟧。",
			`字面 <x id="0"/> 和 ⟦m2⟧：Literal <x id="0"/> and ⟦m2⟧`,
			"译:Only a < b & c > d.",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("deepl protected:\n got: %#v\nwant: %#v", got, want)
		}
	})

	t.Run("google", func(t *testing.T) {
		var gotReq struct {
			Q      []string `json:"q"`
			Target string   `json:"target"`
			Format string   `json:"format"`
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotReq = struct {
				Q      []string `json:"q"`
				Target string   `json:"target"`
				Format string   `json:"format"`
			}{}
			if err := json.NewDecoder(r.Body).Decode(&gotReq); err != nil {
				t.Fatal(err)
			}
			tr := make([]map[string]string, len(gotReq.Q))
			for i, q := range gotReq.Q {
				switch i {
				case 0:
					tr[i] = map[string]string{"translatedText": `若 a &lt; b &amp; c &gt; 0，见 <span class="notranslate"> K1 </span> 与 <span class='notranslate' dir="ltr">k0</span>。`}
				default:
					tr[i] = map[string]string{"translatedText": "谷:" + q}
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"translations": tr}})
		}))
		defer srv.Close()

		ep := APIEndpoints{Google: srv.URL}
		tr, err := NewTranslator(APIConfig{Provider: ProviderGoogle, Key: "goog-key"}, ep, testLoopbackClient())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tr.TranslateBatch(context.Background(), []string{"plain <span>"}); err != nil {
			t.Fatal(err)
		}
		if gotReq.Format != "text" || gotReq.Q[0] != "plain <span>" {
			t.Fatalf("plain google request altered: %+v", gotReq)
		}

		got, err := tr.TranslateBatchProtected(context.Background(), []string{
			"If a < b & c > 0, see ⟦r1⟧ and ⟦m1⟧.",
			`Literal <span class="notranslate">K0</span> & ⟦n1⟧`,
		})
		if err != nil {
			t.Fatal(err)
		}
		if gotReq.Format != "html" {
			t.Fatalf("google protected format = %q, want html", gotReq.Format)
		}
		if !strings.Contains(gotReq.Q[0], `<span class="notranslate">K0</span>`) || !strings.Contains(gotReq.Q[0], "&lt;") {
			t.Fatalf("unexpected encoded google payload: %q", gotReq.Q[0])
		}
		want := []string{
			"若 a < b & c > 0，见 ⟦m1⟧ 与 ⟦r1⟧。",
			`谷:Literal <span class="notranslate">K0</span> & ⟦n1⟧`,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("google protected:\n got: %#v\nwant: %#v", got, want)
		}
	})

	t.Run("microsoft", func(t *testing.T) {
		var gotTextType string
		var gotTexts []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotTextType = r.URL.Query().Get("textType")
			var body []struct {
				Text string `json:"Text"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			gotTexts = nil
			out := make([]map[string]any, len(body))
			for i, item := range body {
				gotTexts = append(gotTexts, item.Text)
				var reply string
				if i == 0 {
					reply = `对于 &quot;x &lt; y &amp; z &gt; 1&quot;，见 <span class="notranslate">K1</span> 和 <span class="notranslate"> K0 </span>。`
				} else {
					reply = "微:" + item.Text
				}
				out[i] = map[string]any{"translations": []map[string]string{{"text": reply, "to": "zh-Hans"}}}
			}
			_ = json.NewEncoder(w).Encode(out)
		}))
		defer srv.Close()

		ep := APIEndpoints{Microsoft: srv.URL}
		tr, err := NewTranslator(APIConfig{Provider: ProviderMicrosoft, Key: "ms-key"}, ep, testLoopbackClient())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tr.TranslateBatch(context.Background(), []string{"plain"}); err != nil {
			t.Fatal(err)
		}
		if gotTextType != "" {
			t.Fatalf("plain microsoft textType = %q, want empty", gotTextType)
		}

		got, err := tr.TranslateBatchProtected(context.Background(), []string{
			`For "x < y & z > 1", see ⟦c1⟧ and ⟦m1⟧.`,
			"Just <tags> & text",
		})
		if err != nil {
			t.Fatal(err)
		}
		if gotTextType != "html" {
			t.Fatalf("protected microsoft textType = %q, want html", gotTextType)
		}
		if !strings.Contains(gotTexts[0], `<span class="notranslate">K0</span>`) || !strings.Contains(gotTexts[0], "&amp;") {
			t.Fatalf("unexpected encoded microsoft payload: %q", gotTexts[0])
		}
		want := []string{
			`对于 "x < y & z > 1"，见 ⟦m1⟧ 和 ⟦c1⟧。`,
			"微:Just <tags> & text",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("microsoft protected:\n got: %#v\nwant: %#v", got, want)
		}
	})

	t.Run("youdao", func(t *testing.T) {
		var gotQs []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := r.ParseForm(); err != nil {
				t.Fatal(err)
			}
			gotQs = append([]string(nil), r.PostForm["q"]...)
			var res []map[string]string
			for i, q := range gotQs {
				var tr string
				switch i {
				case 0:
					tr = "道: 【【 K 1 】】 与 [[ k 0 ]] 满足 x < y & z > 0"
				case 1:
					tr = "道: 【K0】 以及 ⟦ m2 ⟧"
				default:
					tr = "道: x[k0] 见 " + q
				}
				res = append(res, map[string]string{"query": q, "translation": tr})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": "0", "errorIndex": []int{}, "translateResults": res})
		}))
		defer srv.Close()

		ep := APIEndpoints{Youdao: srv.URL + "/api", YoudaoBatch: srv.URL + "/v2/api"}
		tr, err := NewTranslator(APIConfig{Provider: ProviderYoudao, Key: "yd-key", Secret: "yd-sec"}, ep, testLoopbackClient())
		if err != nil {
			t.Fatal(err)
		}
		got, err := tr.TranslateBatchProtected(context.Background(), []string{
			"Both ⟦m1⟧ and ⟦c1⟧ satisfy x < y & z > 0",
			"See ⟦t1⟧ and ⟦m2⟧",
			"Compare x[k0] with ⟦m1⟧",
		})
		if err != nil {
			t.Fatal(err)
		}
		if gotQs[0] != "Both [[K0]] and [[K1]] satisfy x < y & z > 0" {
			t.Fatalf("unexpected encoded youdao q[0] = %q", gotQs[0])
		}
		want := []string{
			"道: ⟦c1⟧ 与 ⟦m1⟧ 满足 x < y & z > 0",
			"道: ⟦t1⟧ 以及 ⟦m2⟧",
			"道: x[k0] 见 Compare x[k0] with ⟦m1⟧",
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("youdao protected:\n got: %#v\nwant: %#v", got, want)
		}
	})
}

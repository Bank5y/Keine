package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/lookup"
	"github.com/Bank5y/keine/internal/server"
)

// Seam: HTTP API (/api/me, /api/me/lookup, /api/me/translation-api*) against PostgreSQL.
// Catches: migration 0052, lookupMode='api', encrypted storage, key masking, omit-keeps-key,
// ErrMasterKeyMissing, master-key rotation unreadability, and DELETE behavior.
// Misses: outbound provider translation calls (tested in Slice 7 and Slice 8).
func TestTranslationAPICredentialsLifecycle(t *testing.T) {
	t.Parallel()

	// Without master key, saving fails with master_key_missing while GET still works.
	noKeyApp := newApp(t)
	aliceNoKey := noKeyApp.user("alice")
	stNoKey := aliceNoKey.mustOK(aliceNoKey.do("GET", "/api/me/translation-api", nil)).json()
	if stNoKey["masterKey"] != false || stNoKey["activeProvider"] != "" {
		t.Fatalf("unexpected state without master key: %v", stNoKey)
	}
	expectError(t, aliceNoKey.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "deepl", "key": "dl-secret-12345678", "deeplTier": "free",
	}), http.StatusBadRequest, "master_key_missing")

	// With master key: full lifecycle.
	a := newApp(t, withMasterKey(masterKey))
	bob := a.user("bob")

	// Switch lookup mode to api.
	setLookupMode(t, bob, "api")
	m := me(t, bob)
	if m["lookupMode"] != "api" {
		t.Fatalf("lookupMode = %v, want api", m["lookupMode"])
	}
	if summary, _ := m["translationApi"].(map[string]any); summary == nil || summary["configured"] != false {
		t.Fatalf("initial /api/me translationApi = %v", m["translationApi"])
	}

	// Missing key rejected.
	expectError(t, bob.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "deepl", "key": "", "deeplTier": "free",
	}), http.StatusBadRequest, "translation_api_key_required")

	// Save DeepL Free key.
	saved := bob.mustOK(bob.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "deepl", "key": "dl-secret-key-w9x8:fx", "deeplTier": "free",
	}))
	if strings.Contains(string(saved.body), "dl-secret-key") {
		t.Fatalf("plaintext key leaked in PUT response: %s", saved.body)
	}
	st := saved.json()
	if st["activeProvider"] != "deepl" || st["masterKey"] != true {
		t.Fatalf("saved state: %v", st)
	}
	dl := st["providers"].(map[string]any)["deepl"].(map[string]any)
	if dl["configured"] != true || dl["keyLast4"] != "8:fx" || dl["deeplTier"] != "free" {
		t.Fatalf("deepl view: %v", dl)
	}

	// Verify /api/me reflects configured summary.
	if summary := me(t, bob)["translationApi"].(map[string]any); summary["configured"] != true || summary["provider"] != "deepl" {
		t.Fatalf("/api/me translationApi = %v", summary)
	}

	// Verify DB row stores ciphertext, never plaintext.
	conn, err := pgx.Connect(context.Background(), a.dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	var rawKey []byte
	if err := conn.QueryRow(context.Background(), "SELECT api_key FROM translation_api_configs WHERE provider = 'deepl'").Scan(&rawKey); err != nil {
		t.Fatal(err)
	}
	if len(rawKey) == 0 || strings.Contains(string(rawKey), "dl-secret-key") {
		t.Fatalf("key stored unencrypted: %q", rawKey)
	}

	// Omit key when updating deeplTier to pro keeps existing key.
	updated := bob.mustOK(bob.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "deepl", "key": "", "deeplTier": "pro",
	})).json()
	dlUpdated := updated["providers"].(map[string]any)["deepl"].(map[string]any)
	if dlUpdated["deeplTier"] != "pro" || dlUpdated["keyLast4"] != "8:fx" || dlUpdated["configured"] != true {
		t.Fatalf("updated deepl view: %v", dlUpdated)
	}

	// Save Youdao requiring both key and secret; short key masks last4 as "".
	expectError(t, bob.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "youdao", "key": "yd-app-123456", "secret": "",
	}), http.StatusBadRequest, "translation_api_secret_required")
	ydSaved := bob.mustOK(bob.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "youdao", "key": "short", "secret": "yd-secret-1234",
	})).json()
	if ydSaved["activeProvider"] != "youdao" {
		t.Fatalf("activeProvider = %v, want youdao", ydSaved["activeProvider"])
	}
	yd := ydSaved["providers"].(map[string]any)["youdao"].(map[string]any)
	if yd["configured"] != true || yd["keyLast4"] != "" || yd["secretLast4"] != "1234" {
		t.Fatalf("youdao view: %v", yd)
	}

	// Switch back to DeepL omitting key preserves DeepL key.
	back := bob.mustOK(bob.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "deepl", "deeplTier": "pro",
	})).json()
	if back["activeProvider"] != "deepl" {
		t.Fatalf("switched back: %v", back)
	}

	// Delete Youdao and DeepL.
	expectStatus(t, bob.do("DELETE", "/api/me/translation-api/youdao", nil), http.StatusNoContent)
	expectError(t, bob.do("DELETE", "/api/me/translation-api/youdao", nil), http.StatusNotFound, "translation_api_not_found")
	expectStatus(t, bob.do("DELETE", "/api/me/translation-api/deepl", nil), http.StatusNoContent)
	if summary := me(t, bob)["translationApi"].(map[string]any); summary["configured"] != false {
		t.Fatalf("after delete /api/me translationApi = %v", summary)
	}

	// Master key rotation makes stored key unreadable when updating without re-entering key.
	bob.mustOK(bob.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "microsoft", "key": "ms-key-0123456789", "region": "eastasia",
	}))
	a.server.Close()
	b := a.restart(withMasterKey("different-master-key-at-least-32-chars!!"))
	bob2 := b.as("bob", "bob-password")
	expectError(t, bob2.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "microsoft", "region": "westus",
	}), http.StatusConflict, "translation_api_key_unreadable")
}

type fakeTranslationServer struct {
	mu       sync.Mutex
	srv      *httptest.Server
	status   int
	calls    int
	lastPath string
}

func newFakeTranslationServer(t *testing.T) *fakeTranslationServer {
	t.Helper()
	f := &fakeTranslationServer{status: http.StatusOK}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls++
		f.lastPath = r.URL.Path
		st := f.status
		f.mu.Unlock()
		if st != http.StatusOK {
			w.WriteHeader(st)
			_, _ = w.Write([]byte(`{"message":"error"}`))
			return
		}
		switch r.URL.Path {
		case "/deepl/free", "/deepl/pro":
			var req struct {
				Text []string `json:"text"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			var tr []map[string]string
			for _, s := range req.Text {
				tr = append(tr, map[string]string{"text": "译:" + s})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"translations": tr})
		case "/youdao/api":
			_ = r.ParseForm()
			_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": "0", "translation": []string{"道:" + r.PostForm.Get("q")}})
		case "/youdao/v2":
			_ = r.ParseForm()
			var res []map[string]string
			for _, q := range r.PostForm["q"] {
				res = append(res, map[string]string{"query": q, "translation": "道:" + q})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": "0", "errorIndex": []int{}, "translateResults": res})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeTranslationServer) setStatus(code int) {
	f.mu.Lock()
	f.status = code
	f.mu.Unlock()
}

func (f *fakeTranslationServer) endpoints() appOption {
	return func(o *server.Options) {
		o.OwnModelNetworks = append(o.OwnModelNetworks, "127.0.0.0/8")
		o.TranslationAPIEndpoints = lookup.APIEndpoints{
			DeepLFree:   f.srv.URL + "/deepl/free",
			DeepLPro:    f.srv.URL + "/deepl/pro",
			Youdao:      f.srv.URL + "/youdao/api",
			YoudaoBatch: f.srv.URL + "/youdao/v2",
		}
	}
}

// Seam: HTTP API /api/papers/{id}/lookup and /lookup/translation in ModeAPI.
// Catches: direct API translation without dictionary senses, 0 credits spent,
// and fallback to ECDICT on no_key / invalid_key / quota / error.
func TestAPIPathSelectionLookupAndFallbacks(t *testing.T) {
	t.Parallel()
	f := newFakeTranslationServer(t)
	m := newScriptedModel()
	a := aiAppWith(t, m, false, withDictionary(t), f.endpoints())
	downloadDictionary(t, a)
	bob := a.user("bob")
	onPlan(t, a, bob, 0) // 0 credits: external API needs none
	setLookupMode(t, bob, "api")

	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	path := fmt.Sprintf("/api/papers/%d/lookup", id)
	sentence := "We show that the large N limit holds."

	checkFallback := func(r map[string]any, wantReason, wantSource string, wantFound bool) {
		t.Helper()
		fb, _ := r["fallback"].(map[string]any)
		if r["source"] != wantSource || r["found"] != wantFound || fb == nil || fb["from"] != "api" || fb["reason"] != wantReason {
			t.Fatalf("want fallback reason=%q source=%q found=%v, got %v", wantReason, wantSource, wantFound, r)
		}
	}

	// 1. No key configured -> falls back to local dictionary for words, empty+fallback for sentences.
	checkFallback(bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json(), "no_key", "dict", true)
	checkFallback(bob.mustOK(bob.do("POST", path+"/translation", map[string]any{"text": sentence})).json(), "no_key", "dict", false)

	// 2. Configure DeepL Free key -> word, phrase, sentence succeed without senses or credits.
	bob.mustOK(bob.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "deepl", "key": "dl-free-key-12345678", "deeplTier": "free",
	}))
	gave := bob.mustOK(bob.do("POST", path, map[string]any{"text": "Gave,"})).json()
	if gave["source"] != "api" || gave["credit"] != "DeepL" || gave["found"] != true || gave["translation"] != "译:Gave" {
		t.Fatalf("word lookup on API: %v", gave)
	}
	if gave["senses"] != nil || gave["phonetics"] != nil || gave["forms"] != nil || gave["relations"] != nil {
		t.Fatalf("API lookup must not attach dictionary fields: %v", gave)
	}
	phrase := bob.mustOK(bob.do("POST", path, map[string]any{"text": "neural network"})).json()
	if phrase["source"] != "api" || phrase["kind"] != "phrase" || phrase["translation"] != "译:neural network" {
		t.Fatalf("phrase lookup on API: %v", phrase)
	}
	// Sentence on /lookup is only classified (not translated until /lookup/translation).
	sMeta := bob.mustOK(bob.do("POST", path, map[string]any{"text": sentence})).json()
	if sMeta["kind"] != "sentence" || sMeta["found"] != false {
		t.Fatalf("sentence /lookup: %v", sMeta)
	}
	sTr := bob.mustOK(bob.do("POST", path+"/translation", map[string]any{"text": sentence})).json()
	if sTr["source"] != "api" || sTr["credit"] != "DeepL" || sTr["kind"] != "sentence" || sTr["found"] != true || sTr["translation"] != "译:"+sentence {
		t.Fatalf("sentence /lookup/translation: %v", sTr)
	}

	// 3. Invalid key (401) -> invalid_key fallback.
	f.setStatus(http.StatusUnauthorized)
	checkFallback(bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json(), "invalid_key", "dict", true)
	checkFallback(bob.mustOK(bob.do("POST", path+"/translation", map[string]any{"text": sentence})).json(), "invalid_key", "dict", false)

	// 4. Quota exceeded (456) -> quota fallback.
	f.setStatus(456)
	checkFallback(bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json(), "quota", "dict", true)
	checkFallback(bob.mustOK(bob.do("POST", path+"/translation", map[string]any{"text": sentence})).json(), "quota", "dict", false)

	// 5. Request error (500) -> error fallback.
	f.setStatus(http.StatusInternalServerError)
	checkFallback(bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json(), "error", "dict", true)

	// Zero site model calls and zero usage records throughout.
	if len(m.calls()) != 0 || len(runsOf(t, a, bob)) != 0 {
		t.Errorf("model calls=%d runs=%d, want 0", len(m.calls()), len(runsOf(t, a, bob)))
	}
}

// Seam: Full paper translation HTTP API + worker in ModeAPI (no site model, 0 credits).
// Catches: credits=0 estimate with api=true, Youdao /v2/api batching + placeholder
// preservation, 0 usage_records, batch failure -> FailUnit(api_quota/api_invalid_key),
// and unit retry after fixing credentials.
func TestAPIPathFullPaperTranslationAndRetry(t *testing.T) {
	t.Parallel()
	f := newFakeTranslationServer(t)
	// No site translation model configured at all!
	a := newApp(t, withMasterKey(masterKey), withBackoff(time.Millisecond), withArxiv(fakeArxiv{extra: sharedPaper}), f.endpoints())
	alice := a.user("alice")
	onPlan(t, a, alice, 0)
	setLookupMode(t, alice, "api")

	id := readyPaper(t, alice, "2401.00002")

	// Before configuring key: estimate is null, POST returns 409 translation_api_unavailable.
	if est := translation(t, alice, id)["estimate"]; est != nil {
		t.Fatalf("estimate before key: %v", est)
	}
	expectError(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil), http.StatusConflict, "translation_api_unavailable")

	// Configure Youdao.
	alice.mustOK(alice.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "youdao", "key": "yd-app-key-1234", "secret": "yd-secret-1234",
	}))

	before := translation(t, alice, id)
	est, _ := before["estimate"].(map[string]any)
	if est == nil || est["credits"] != 0.0 || est["api"] != true || est["provider"] != "有道智云" {
		t.Fatalf("API estimate = %v", before["estimate"])
	}

	expectStatus(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id), nil), http.StatusAccepted)
	done := waitTranslation(t, alice, id, "done")
	if done["total"] != done["done"] || done["failed"] != 0.0 {
		t.Fatalf("API full translation: %v", done)
	}
	if len(runsOf(t, a, alice)) != 0 {
		t.Errorf("API full translation wrote usage_records: %v", runsOf(t, a, alice))
	}
	// Verify placeholder restoration in translated units.
	var hasMath bool
	for _, u := range textUnits(t, alice, id) {
		for _, s := range u["sentences"].([]any) {
			h := s.(map[string]any)["html"].(string)
			if !strings.HasPrefix(h, "道:") || strings.Contains(h, "⟦") {
				t.Errorf("unexpected sentence html: %q", h)
			}
			hasMath = hasMath || strings.Contains(h, "<math")
		}
	}
	if !hasMath {
		t.Error("expected restored <math> placeholder")
	}

	// Failure + retry flow on a personal-copy paper: DeepL returns 456 (quota) on first run.
	alice.mustOK(alice.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "deepl", "key": "dl-free-key-12345678", "deeplTier": "free",
	}))
	f.setStatus(456)
	id2 := readyPaper(t, alice, "hep-th/9711200")
	expectStatus(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", id2), nil), http.StatusAccepted)
	failedDone := waitTranslation(t, alice, id2, "done")
	failedList, _ := failedDone["failedUnits"].([]any)
	if len(failedList) == 0 {
		t.Fatalf("expected failed units on quota 456, got %v", failedDone)
	}
	firstFailed := failedList[0].(map[string]any)
	if firstFailed["error"] != "api_quota" {
		t.Fatalf("failed unit error = %v, want api_quota", firstFailed["error"])
	}

	// Restore quota / fix key and retry one failed unit without charging credits.
	f.setStatus(http.StatusOK)
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/units/%s/retry", id2, firstFailed["id"]), nil))
	afterRetry := waitTranslation(t, alice, id2, "done")
	if afterRetry["failed"].(float64) != float64(len(failedList)-1) {
		t.Fatalf("after retry: %v", afterRetry)
	}
	if len(runsOf(t, a, alice)) != 0 {
		t.Errorf("retry wrote usage_records: %v", runsOf(t, a, alice))
	}

	// Update outdated translation on ModeAPI, and test api_invalid_key / api_error / api_no_key.
	asIfBefore(t, a, id, "UPDATE paper_translation_units SET prompt = 'paper-translation-0' WHERE position < 1 AND "+ofPaper)
	upView := translation(t, alice, id)
	if upEst, _ := upView["estimate"].(map[string]any); upEst == nil || upEst["api"] != true || upEst["credits"] != 0.0 {
		t.Fatalf("update estimate on ModeAPI: %v", upView)
	}
	expectStatus(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/update", id), nil), http.StatusAccepted)
	upDone := waitTranslation(t, alice, id, "done")
	if upDone["outdated"] != 0.0 || len(runsOf(t, a, alice)) != 0 {
		t.Fatalf("after update: %v, runs=%v", upDone, runsOf(t, a, alice))
	}

	// 401 -> api_invalid_key on retry; delete key -> translation_api_unavailable on retry.
	secondFailed := failedList[1].(map[string]any)
	f.setStatus(http.StatusUnauthorized)
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/units/%s/retry", id2, secondFailed["id"]), nil))
	deadline := time.Now().Add(10 * time.Second)
	for {
		st := translation(t, alice, id2)["translation"].(map[string]any)
		if st["state"] == "done" {
			var foundInvalid bool
			for _, x := range st["failedUnits"].([]any) {
				u := x.(map[string]any)
				if u["id"] == secondFailed["id"] && u["error"] == "api_invalid_key" {
					foundInvalid = true
				}
			}
			if foundInvalid {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("unit did not fail with api_invalid_key: %v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
	expectStatus(t, alice.do("DELETE", "/api/me/translation-api/deepl", nil), http.StatusNoContent)
	expectError(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/units/%s/retry", id2, secondFailed["id"]), nil), http.StatusConflict, "translation_api_unavailable")
}

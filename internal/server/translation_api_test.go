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
	mu              sync.Mutex
	srv             *httptest.Server
	status          int
	statusQueue     []int
	calls           int
	lastPath        string
	mangleProtected bool
	partialBadOnce  bool
}

func newFakeTranslationServer(t *testing.T) *fakeTranslationServer {
	t.Helper()
	f := &fakeTranslationServer{status: http.StatusOK}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls++
		f.lastPath = r.URL.Path
		st := f.status
		if len(f.statusQueue) > 0 {
			st = f.statusQueue[0]
			f.statusQueue = f.statusQueue[1:]
		}
		mangle := f.mangleProtected
		partialOnce := f.partialBadOnce
		if partialOnce {
			f.partialBadOnce = false
		}
		f.mu.Unlock()
		if st != http.StatusOK {
			w.WriteHeader(st)
			_, _ = w.Write([]byte(`{"message":"error"}`))
			return
		}
		switch r.URL.Path {
		case "/deepl/free", "/deepl/pro":
			var req struct {
				Text        []string `json:"text"`
				TagHandling string   `json:"tag_handling"`
				IgnoreTags  []string `json:"ignore_tags"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if mangle && (req.TagHandling != "xml" || len(req.IgnoreTags) == 0 || req.IgnoreTags[0] != "x") {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"message":"missing xml tag protection"}`))
				return
			}
			var tr []map[string]string
			for _, s := range req.Text {
				if partialOnce && strings.Contains(s, `<x id=`) {
					// Drop placeholders on sentences with placeholders to force per-unit retry.
					tr = append(tr, map[string]string{"text": "漏了占位符的译文"})
					continue
				}
				txt := "译:" + s
				if mangle && strings.Contains(s, `<x id="0"/>`) && strings.Contains(s, `<x id="1"/>`) {
					// Reorder tags and include an XML entity to verify unescaping & restoration.
					txt = strings.ReplaceAll(txt, `<x id="0"/>`, `__TMP0__`)
					txt = strings.ReplaceAll(txt, `<x id="1"/>`, `<x id="0"/>`)
					txt = strings.ReplaceAll(txt, `__TMP0__`, `<x id="1" />`)
					txt += " &amp; 核查"
				}
				tr = append(tr, map[string]string{"text": txt})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"translations": tr})
		case "/youdao/api":
			_ = r.ParseForm()
			_ = json.NewEncoder(w).Encode(map[string]any{"errorCode": "0", "translation": []string{"道:" + r.PostForm.Get("q")}})
		case "/youdao/v2":
			_ = r.ParseForm()
			var res []map[string]string
			for _, q := range r.PostForm["q"] {
				txt := "道:" + q
				if mangle {
					txt = strings.ReplaceAll(txt, "[[K0]]", "【【 K 0 】】")
					txt = strings.ReplaceAll(txt, "[[K1]]", "[[ k 1 ]]")
				}
				res = append(res, map[string]string{"query": q, "translation": txt})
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
	f.statusQueue = nil
	f.mu.Unlock()
}

func (f *fakeTranslationServer) setStatusQueue(codes ...int) {
	f.mu.Lock()
	f.statusQueue = append([]int(nil), codes...)
	f.mu.Unlock()
}

func (f *fakeTranslationServer) setMangleProtected(v bool) {
	f.mu.Lock()
	f.mangleProtected = v
	f.mu.Unlock()
}

func (f *fakeTranslationServer) setPartialBadOnce(v bool) {
	f.mu.Lock()
	f.partialBadOnce = v
	f.mu.Unlock()
}

func (f *fakeTranslationServer) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeTranslationServer) resetCalls() {
	f.mu.Lock()
	f.calls = 0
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

	// Configure Youdao with mangled protected placeholder spacing/brackets.
	f.setMangleProtected(true)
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

	// Update outdated translation on ModeAPI (now via DeepL with XML tag reordering/entities),
	// and test api_invalid_key / api_error / api_no_key.
	alice.mustOK(alice.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "deepl", "key": "dl-free-key-12345678", "deeplTier": "free",
	}))
	asIfBefore(t, a, id, "UPDATE paper_translation_units SET prompt = 'paper-translation-0' WHERE position < 5 AND "+ofPaper)
	upView := translation(t, alice, id)
	if upEst, _ := upView["estimate"].(map[string]any); upEst == nil || upEst["api"] != true || upEst["credits"] != 0.0 {
		t.Fatalf("update estimate on ModeAPI: %v", upView)
	}
	expectStatus(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/update", id), nil), http.StatusAccepted)
	upDone := waitTranslation(t, alice, id, "done")
	if upDone["outdated"] != 0.0 || upDone["failed"] != 0.0 || len(runsOf(t, a, alice)) != 0 {
		t.Fatalf("after update: %v, runs=%v", upDone, runsOf(t, a, alice))
	}
	f.setMangleProtected(false)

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

// Seam: Full paper translation worker halting on no_key / invalid_key / quota across multi-batch papers.
// Catches: stopping external API requests after the first 401/456 (including inside bad-unit retry),
// failing all remaining batches with api_invalid_key / api_quota, and allowing subsequent retry once fixed.
func TestAPIPathMultiBatchHaltsAfterFatalError(t *testing.T) {
	t.Parallel()
	f := newFakeTranslationServer(t)
	a := newApp(t, withMasterKey(masterKey), withBackoff(time.Millisecond), withArxiv(fakeArxiv{}), f.endpoints())
	alice := a.user("alice")
	bob := a.user("bob")
	setLookupMode(t, alice, "api")
	setLookupMode(t, bob, "api")

	alice.mustOK(alice.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "deepl", "key": "dl-bad-key-12345678", "deeplTier": "free",
	}))
	bob.mustOK(bob.do("PUT", "/api/me/translation-api", map[string]any{
		"provider": "deepl", "key": "dl-good-key-12345678", "deeplTier": "free",
	}))

	// 1. Multi-batch paper hitting 401 on batch 1 makes ONLY 1 HTTP call and marks every unit api_invalid_key.
	p1 := readyPaper(t, alice, "hep-th/9711200")
	f.setStatus(http.StatusUnauthorized)
	f.resetCalls()
	expectStatus(t, alice.do("POST", fmt.Sprintf("/api/papers/%d/translation", p1), nil), http.StatusAccepted)
	st1 := waitTranslation(t, alice, p1, "done")
	if got := f.callCount(); got != 1 {
		t.Fatalf("expected exactly 1 HTTP request on multi-batch 401, got %d", got)
	}
	if st1["failed"] != st1["total"] || st1["done"] != 0.0 {
		t.Fatalf("expected all units failed, got %v", st1)
	}
	for _, item := range st1["failedUnits"].([]any) {
		if item.(map[string]any)["error"] != "api_invalid_key" {
			t.Fatalf("expected api_invalid_key, got %v", item)
		}
	}
	for _, u := range textUnits(t, alice, p1) {
		if u["state"] != "failed" || u["error"] != "api_invalid_key" {
			t.Fatalf("expected UnitView error=api_invalid_key on failed unit, got %v", u)
		}
	}

	// Verify retrying one unit after fixing the key succeeds (apiHalted was scoped to the run).
	firstID := st1["failedUnits"].([]any)[0].(map[string]any)["id"].(string)
	f.setStatus(http.StatusOK)
	alice.mustOK(alice.do("POST", fmt.Sprintf("/api/papers/%d/translation/units/%s/retry", p1, firstID), nil))
	afterRetry := waitTranslation(t, alice, p1, "done")
	if afterRetry["done"] != 1.0 {
		t.Fatalf("expected retried unit done, got %v", afterRetry)
	}
	for _, u := range textUnits(t, alice, p1) {
		if u["id"] == firstID {
			if _, hasErr := u["error"]; hasErr || u["state"] != "done" {
				t.Fatalf("expected retried done unit to omit error, got %v", u)
			}
		}
	}

	// 2. Batch 1 succeeds partially (producing >=2 bad units), then first bad-unit retry gets 456 (quota):
	// remaining bad units AND subsequent batches stop immediately (only 2 HTTP calls total).
	p2 := readyPaper(t, bob, "hep-th/9711200")
	f.setStatus(456)
	f.setStatusQueue(http.StatusOK)
	f.setPartialBadOnce(true)
	f.resetCalls()
	expectStatus(t, bob.do("POST", fmt.Sprintf("/api/papers/%d/translation", p2), nil), http.StatusAccepted)
	st2 := waitTranslation(t, bob, p2, "done")
	if got := f.callCount(); got != 2 {
		t.Fatalf("expected exactly 2 HTTP requests (batch1 + 1st bad retry -> 456), got %d", got)
	}
	if st2["done"].(float64) == 0 || st2["failed"].(float64) < 2 {
		t.Fatalf("expected partial done + >=2 failed units, got %v", st2)
	}
	for _, item := range st2["failedUnits"].([]any) {
		if item.(map[string]any)["error"] != "api_quota" {
			t.Fatalf("expected api_quota on halted failed units, got %v", item)
		}
	}
}

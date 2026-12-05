package server_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/server"
	"github.com/Bank5y/keine/internal/testutil"
)

// withOwnModels opens readers' own models (#139), letting plain http and
// private addresses through within the given networks.
func withOwnModels(networks ...string) appOption {
	return func(o *server.Options) { o.OwnModels, o.OwnModelNetworks = true, networks }
}

const ownPath = "/api/me/own-model"

func TestOwnModelsAreClosedUnlessTheDeployerOpensThem(t *testing.T) {
	t.Parallel()
	a := newApp(t, withMasterKey(masterKey))
	bob := a.user("bob")
	for _, r := range []resp{
		bob.do("GET", ownPath, nil),
		bob.do("GET", ownPath+"/options", nil),
		bob.do("PUT", ownPath, map[string]any{"format": "openai", "baseUrl": "https://model.example/v1", "key": "sk-own-0123456789", "model": "m"}),
		bob.do("PUT", ownPath+"/use", map[string]any{"on": true}),
		bob.do("DELETE", ownPath, nil),
	} {
		expectError(t, r, http.StatusNotFound, "own_models_disabled")
	}
	if own, _ := me(t, bob)["ownModels"].(map[string]any); own == nil || own["enabled"] != false {
		t.Fatalf("/api/me ownModels = %v", me(t, bob)["ownModels"])
	}
}

func TestOwnModelsCannotBeOpenedWithoutAMasterKey(t *testing.T) {
	t.Parallel()
	_, err := server.New(context.Background(), server.Options{DatabaseURL: testutil.NewDatabase(t), OwnModels: true})
	if err == nil {
		t.Fatal("started with own models open and no master key")
	}
}

func ownBody(baseURL, key string) map[string]any {
	return map[string]any{"format": "openai", "baseUrl": baseURL, "key": key, "model": "my-model", "contextWindow": 64000}
}

func TestAReaderSavesTheirOwnModelAfterAConnectionTest(t *testing.T) {
	t.Parallel()
	a := newApp(t, withMasterKey(masterKey), withOwnModels("127.0.0.0/8"))
	f := newFakeModel(t)
	bob := a.user("bob")
	expectError(t, bob.do("GET", ownPath, nil), http.StatusNotFound, "own_model_not_found")

	r := bob.do("PUT", ownPath, ownBody(f.url(), "sk-own-secret-w9x8"))
	expectStatus(t, r, http.StatusOK)
	m := r.json()
	if m["keyLast4"] != "w9x8" || m["model"] != "my-model" || m["search"] != "off" || m["inUse"] != false || m["contextWindow"] != float64(64000) {
		t.Fatalf("saved own model: %s", r.body)
	}
	if strings.Contains(string(r.body), "sk-own-secret") || strings.Contains(string(bob.do("GET", ownPath, nil).body), "sk-own-secret") {
		t.Fatalf("the key came back: %s", r.body)
	}
	// the test was one streaming call declaring a tool, with the reader's key,
	// and asking for no parallel tool calls of an endpoint of unknown make
	if f.calls() != 1 || f.lastKey() != "sk-own-secret-w9x8" {
		t.Fatalf("connection test: %d calls, key %q", f.calls(), f.lastKey())
	}
	if req := f.requests[0]; req["stream"] != true || len(req["tools"].([]any)) == 0 || req["parallel_tool_calls"] != false {
		t.Fatalf("connection test request: %v", req)
	}

	var stored []byte
	conn, err := pgx.Connect(context.Background(), a.dbURL)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	if err := conn.QueryRow(context.Background(), "SELECT api_key FROM own_models").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if len(stored) == 0 || strings.Contains(string(stored), "sk-own-secret") {
		t.Fatalf("key not stored encrypted: %q", stored)
	}

	// the admin sees nothing of it
	admin := a.admin()
	users := admin.mustOK(admin.do("GET", "/api/admin/users", nil))
	if strings.Contains(string(users.body), "my-model") || strings.Contains(string(users.body), "w9x8") {
		t.Fatalf("the admin's user list shows the own model: %s", users.body)
	}

	// a failed test saves nothing
	f.fail = http.StatusUnauthorized
	expectError(t, bob.do("PUT", ownPath, ownBody(f.url(), "sk-own-other-1111")), http.StatusUnprocessableEntity, "model_test_failed")
	if got := bob.mustOK(bob.do("GET", ownPath, nil)).json(); got["keyLast4"] != "w9x8" {
		t.Fatalf("a failed test changed the model: %v", got)
	}
}

// blockedAt tries to save an own model at baseURL and expects the guard to
// have stopped it before it reached anything.
func blockedAt(t *testing.T, c *client, baseURL string) {
	t.Helper()
	r := c.do("PUT", ownPath, ownBody(baseURL, "sk-own-0123456789"))
	expectError(t, r, http.StatusUnprocessableEntity, "model_test_failed")
	if cat := r.json()["error"].(map[string]any)["category"]; cat != "blocked_address" {
		t.Fatalf("%s: category %v: %s", baseURL, cat, r.body)
	}
}

func TestAnOwnModelCannotReachInsideAddresses(t *testing.T) {
	t.Parallel()
	f := newFakeModel(t)
	port := f.srv.URL[strings.LastIndex(f.srv.URL, ":"):]
	a := newApp(t, withMasterKey(masterKey), withOwnModels("169.254.0.0/16", "10.9.0.0/16"))
	bob := a.user("bob")
	for _, u := range []string{
		"https://127.0.0.1" + port + "/v1", // loopback
		"http://127.0.0.1" + port + "/v1",
		"https://localhost" + port + "/v1", // a name that resolves inside
		"https://10.0.0.1/v1",              // private, outside the deployer's networks
		"https://192.168.1.10/v1",
		"http://169.254.169.254/latest/meta-data", // metadata, though inside the networks
		"https://[::1]" + port + "/v1",
		"http://[::ffff:127.0.0.1]" + port + "/v1",
	} {
		blockedAt(t, bob, u)
	}
	if f.calls() != 0 {
		t.Fatalf("the model was reached %d times", f.calls())
	}
	// plain http to a public address is not let through either
	blockedAt(t, bob, "http://93.184.215.14/v1")
}

func TestAnOwnModelInTheDeployersNetworksIsReachedOverHTTPButNotRedirected(t *testing.T) {
	t.Parallel()
	f := newFakeModel(t)
	var redirected int
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected++ }))
	t.Cleanup(elsewhere.Close)
	mover := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(mover.Close)
	a := newApp(t, withMasterKey(masterKey), withOwnModels("127.0.0.0/8"))
	bob := a.user("bob")

	bob.mustOK(bob.do("PUT", ownPath, ownBody(f.url(), "sk-own-0123456789")))
	if f.calls() != 1 {
		t.Fatalf("the model in the deployer's network was not reached: %d calls", f.calls())
	}
	r := bob.do("PUT", ownPath, ownBody(mover.URL+"/v1", "sk-own-0123456789"))
	expectError(t, r, http.StatusUnprocessableEntity, "model_test_failed")
	if redirected != 0 {
		t.Fatal("the redirect was followed")
	}
}

const ownURL = "https://own.example/v1"

// withSiteAndOwn runs the site's models on site and every reader's own
// model (at ownURL) on own.
func withSiteAndOwn(site, own *scriptedModel) appOption {
	return func(o *server.Options) {
		o.AdapterFor = func(e assistant.Endpoint) assistant.Adapter {
			if e.BaseURL == ownURL {
				return own
			}
			return site
		}
	}
}

// ownApp is an app with the site's assistant mapped to site and own
// models open, and a reader bob running on his own model, searching as
// search says (with the Tavily key for "tavily").
func ownApp(t *testing.T, site, own *scriptedModel, f *fakeSearch, search string) (*app, *client) {
	t.Helper()
	a := newApp(t, withSiteAndOwn(site, own), withMasterKey(masterKey), withOwnModels(), withSearch(f))
	mapModel(t, a, map[string]any{"searchRoute": "tavily"}, false)
	admin := a.admin()
	admin.mustOK(admin.do("PUT", "/api/admin/tavily", map[string]any{"key": "tvly-site-key-1234"}))
	bob := a.user("bob")
	body := ownBody(ownURL, "sk-own-0123456789")
	body["search"], body["tavilyKey"] = search, "tvly-bobs-key-5678"
	bob.mustOK(bob.do("PUT", ownPath, body))
	if m := bob.mustOK(bob.do("PUT", ownPath+"/use", map[string]any{"on": true})).json(); m["inUse"] != true {
		t.Fatalf("switch: %v", m)
	}
	return a, bob
}

func TestARunOnTheReadersOwnModelCostsNothingAndIsRecordedAsTheirs(t *testing.T) {
	t.Parallel()
	site := newScriptedModel()
	reply := texts("任期就是 term。")
	reply.result.Usage = assistant.Usage{Input: n64(1_000_000), Output: n64(500_000)}
	own := newScriptedModel(costly(), reply)
	a, bob := ownApp(t, site, own, newFakeSearch(), "off")
	// no credits at all: an own model needs none
	onPlan(t, a, bob, 0)
	id, lesson := analysisColumn(t, bob)

	events, r := analyze(t, bob, id, lesson, agentQuote)
	expectStatus(t, r, http.StatusOK)
	done := lastEvent(t, events)
	if done.name != "done" {
		t.Fatalf("analysis on the own model: %+v", done)
	}
	exp := idOf(pin(bob, id, lesson, done.data["analysisId"].(string)).json())
	ask(t, bob, exp, firstTurn(t, bob, exp), "任期是什么？")

	if len(site.calls()) != 0 || len(own.calls()) != 2 {
		t.Fatalf("site model %d calls, own %d", len(site.calls()), len(own.calls()))
	}
	if own.calls()[0].Model != "my-model" {
		t.Fatalf("own model called as %q", own.calls()[0].Model)
	}
	if runs := runsOf(t, a, bob); len(runs) != 0 {
		t.Fatalf("own model runs left usage rows: %v", runs)
	}
	if cr := credits(t, bob); !near(cr["remaining"], 0) || !near(cr["used"], 0) {
		t.Fatalf("credits = %v", cr)
	}
	for _, m := range turnMetas(t, a, exp) {
		if m["source"] != "own" || m["model"] != "my-model" {
			t.Fatalf("turn meta = %v", m)
		}
	}
}

func TestAnOwnModelFailingIsTheReadersModelErrorAndNeverFallsBackToTheSites(t *testing.T) {
	t.Parallel()
	site := newScriptedModel(texts(goodAnswer))
	own := newScriptedModel(step{err: &assistant.Error{Category: assistant.ErrAuth, Detail: "bad key"}})
	a, bob := ownApp(t, site, own, newFakeSearch(), "off")
	id, lesson := analysisColumn(t, bob)

	events, _ := analyze(t, bob, id, lesson, agentQuote)
	last := lastEvent(t, events)
	if last.name != "error" || last.data["code"] != "own_model_error" || last.data["category"] != "auth" {
		t.Fatalf("expected own_model_error, got %+v", last)
	}
	if len(site.calls()) != 0 {
		t.Fatal("the site's model was called")
	}
	if runs := runsOf(t, a, bob); len(runs) != 0 {
		t.Fatalf("usage rows: %v", runs)
	}
}

func TestAnOwnModelOfflineDeclaresNoSearchAndTheReaderIsTold(t *testing.T) {
	t.Parallel()
	own := newScriptedModel(texts(goodAnswer))
	f := newFakeSearch()
	_, bob := ownApp(t, newScriptedModel(), own, f, "off")
	id, lesson := analysisColumn(t, bob)
	analyze(t, bob, id, lesson, agentQuote)

	if got := declared(own.calls()[0]); has(got, "web_search") || has(got, "web_fetch") || own.calls()[0].ProviderWeb {
		t.Fatalf("offline own model declared %v", got)
	}
	st := me(t, bob)["ownModels"].(map[string]any)
	if st["inUse"] != true || st["offline"] != true || me(t, bob)["aiSearch"] != "" {
		t.Fatalf("/api/me = %v", me(t, bob))
	}
}

func TestAnOwnModelSearchesOnTheReadersTavilyKeyNeverTheSites(t *testing.T) {
	t.Parallel()
	own := newScriptedModel(texts(goodAnswer))
	f := newFakeSearch()
	_, bob := ownApp(t, newScriptedModel(), own, f, "tavily")
	id, lesson := analysisColumn(t, bob)
	analyze(t, bob, id, lesson, agentQuote)

	if got := declared(own.calls()[0]); !has(got, "web_search") {
		t.Fatalf("own model with Tavily declared %v", got)
	}
	f.mu.Lock()
	routes := append([]string(nil), f.routes...)
	f.mu.Unlock()
	// the test search when saving, then the run's route
	if !has(routes, "tavily:tvly-bobs-key-5678") {
		t.Fatalf("routes built: %v", routes)
	}
	for _, r := range routes[1:] {
		if r == "tavily:tvly-site-key-1234" {
			t.Fatalf("the reader's run used the site's Tavily key: %v", routes)
		}
	}
}

func TestDeletingTheOwnModelTurnsItOff(t *testing.T) {
	t.Parallel()
	site := newScriptedModel(texts(goodAnswer))
	own := newScriptedModel()
	_, bob := ownApp(t, site, own, newFakeSearch(), "off")

	expectStatus(t, bob.do("DELETE", ownPath, nil), http.StatusNoContent)
	expectError(t, bob.do("GET", ownPath, nil), http.StatusNotFound, "own_model_not_found")
	if st := me(t, bob)["ownModels"].(map[string]any); st["inUse"] != false {
		t.Fatalf("still in use: %v", st)
	}
	expectError(t, bob.do("PUT", ownPath+"/use", map[string]any{"on": true}), http.StatusNotFound, "own_model_not_found")

	id, lesson := analysisColumn(t, bob)
	analyze(t, bob, id, lesson, agentQuote)
	if len(site.calls()) != 1 || len(own.calls()) != 0 {
		t.Fatalf("after deleting: site %d calls, own %d", len(site.calls()), len(own.calls()))
	}
}

func TestAnOwnKeyTheMasterKeyNoLongerOpensAsksTheReaderToEnterItAgain(t *testing.T) {
	t.Parallel()
	site, own := newScriptedModel(texts(goodAnswer)), newScriptedModel()
	a, bob := ownApp(t, site, own, newFakeSearch(), "off")
	id, lesson := analysisColumn(t, bob)
	b := a.restart(withSiteAndOwn(site, own), withMasterKey("another-master-key-0123456789abcdef"), withOwnModels(), withSearch(newFakeSearch()))
	bob = b.as("bob", "bob-password")

	_, r := analyze(t, bob, id, lesson, agentQuote)
	expectError(t, r, http.StatusConflict, "own_key_unreadable")
	if len(site.calls()) != 0 {
		t.Fatal("the site's model was called")
	}
}

func TestATavilyKeyNoLongerSearchedWithIsNotKept(t *testing.T) {
	t.Parallel()
	_, bob := ownApp(t, newScriptedModel(), newScriptedModel(), newFakeSearch(), "tavily")
	if m := bob.mustOK(bob.do("GET", ownPath, nil)).json(); m["tavilyLast4"] != "5678" {
		t.Fatalf("Tavily key not kept while searched with: %v", m)
	}
	body := ownBody(ownURL, "")
	body["search"] = "off"
	if m := bob.mustOK(bob.do("PUT", ownPath, body)).json(); m["tavilyLast4"] != "" || m["keyLast4"] != "6789" {
		t.Fatalf("after switching search off: %v", m)
	}
	// back to Tavily, a key has to be given again
	body["search"] = "tavily"
	expectError(t, bob.do("PUT", ownPath, body), http.StatusBadRequest, "tavily_key_empty")
}

func TestOwnModelSupportsThinkingAndResponsesFormat(t *testing.T) {
	t.Parallel()
	site := newScriptedModel()
	own := newScriptedModel(texts(goodAnswer))
	_, bob := ownApp(t, site, own, newFakeSearch(), "off")

	// Update bob's own model to openai_responses with supportsThinking=true and provider search
	r := bob.do("PUT", ownPath, map[string]any{
		"format":           "openai_responses",
		"provider":         "openai",
		"baseUrl":          ownURL,
		"key":              "",
		"model":            "gpt-5.4",
		"contextWindow":    128000,
		"search":           "provider",
		"supportsThinking": true,
	})
	expectStatus(t, r, http.StatusOK)
	saved := r.json()
	if saved["format"] != "openai_responses" || saved["provider"] != "openai" ||
		saved["search"] != "provider" || saved["supportsThinking"] != true {
		t.Fatalf("saved = %v", saved)
	}
	got := bob.mustOK(bob.do("GET", ownPath, nil)).json()
	if got["supportsThinking"] != true || got["format"] != "openai_responses" {
		t.Fatalf("get = %v", got)
	}

	id, lesson := analysisColumn(t, bob)
	analyze(t, bob, id, lesson, agentQuote)
	if len(own.calls()) == 0 || !own.calls()[len(own.calls())-1].ProviderWeb {
		t.Fatalf("expected ProviderWeb on own openai_responses run, calls=%+v", own.calls())
	}
}

func TestOwnModelFetchUpstreamModelsAndSSRFGuard(t *testing.T) {
	t.Parallel()
	// Closed when deployer didn't open own models
	closedApp := newApp(t, withMasterKey(masterKey))
	expectError(t, closedApp.user("alice").do("POST", ownPath+"/fetch", map[string]any{
		"format": "openai", "baseUrl": "https://api.openai.com/v1", "key": "sk-1",
	}), http.StatusNotFound, "own_models_disabled")

	// Mock upstream server that checks Authorization header and serves models
	var lastAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastAuth = r.Header.Get("Authorization")
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5.4"},{"id":"gpt-4.1"}]}`))
	}))
	defer upstream.Close()

	// Allow 127.0.0.0/8 for the happy-path test, keep a separate app without 127.0.0.0/8 for SSRF block tests
	a := newApp(t, withMasterKey(masterKey), withOwnModels("127.0.0.0/8"))
	bob := a.user("bob")

	// Explicit key fetch
	res := bob.mustOK(bob.do("POST", ownPath+"/fetch", map[string]any{
		"format": "openai_responses", "provider": "openai", "baseUrl": upstream.URL + "/v1", "key": "sk-bob-explicit",
	})).json()
	if len(res["models"].([]any)) != 2 || lastAuth != "Bearer sk-bob-explicit" {
		t.Fatalf("fetch models=%v auth=%q", res, lastAuth)
	}

	// Save own model with a key, then fetch with blank key -> reuses stored key
	f := newFakeModel(t)
	bob.mustOK(bob.do("PUT", ownPath, ownBody(f.url(), "sk-bob-saved-9999")))
	_ = bob.mustOK(bob.do("POST", ownPath+"/fetch", map[string]any{
		"format": "openai", "baseUrl": upstream.URL + "/v1", "key": "",
	}))
	if lastAuth != "Bearer sk-bob-saved-9999" {
		t.Fatalf("expected stored own model key reused, got auth=%q", lastAuth)
	}

	// SSRF protection: block loopback, localhost, metadata, private IPs, public HTTP, and redirects
	var redirected int
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { redirected++ }))
	defer elsewhere.Close()
	mover := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer mover.Close()

	port := upstream.URL[strings.LastIndex(upstream.URL, ":"):]
	ssrfApp := newApp(t, withMasterKey(masterKey), withOwnModels("169.254.0.0/16", "10.9.0.0/16"))
	eve := ssrfApp.user("eve")
	for _, u := range []string{
		"https://127.0.0.1" + port + "/v1",
		"http://127.0.0.1" + port + "/v1",
		"https://localhost" + port + "/v1",
		"https://10.0.0.1/v1",
		"http://169.254.169.254/latest/meta-data",
		"http://93.184.215.14/v1",
	} {
		r := eve.do("POST", ownPath+"/fetch", map[string]any{"format": "openai", "baseUrl": u, "key": "sk-1"})
		expectError(t, r, http.StatusUnprocessableEntity, "model_fetch_failed")
		if cat := r.json()["error"].(map[string]any)["category"]; cat != "blocked_address" {
			t.Fatalf("%s: expected blocked_address, got %v (%s)", u, cat, r.body)
		}
	}

	// Redirect is never followed even inside allowed network
	r := bob.do("POST", ownPath+"/fetch", map[string]any{"format": "openai", "baseUrl": mover.URL + "/v1", "key": "sk-1"})
	expectError(t, r, http.StatusUnprocessableEntity, "model_fetch_failed")
	if redirected != 0 {
		t.Fatalf("redirect was followed %d times", redirected)
	}
}

func TestOwnModelOptionsExposePresetsAndFormatsForReaders(t *testing.T) {
	t.Parallel()
	a := newApp(t, withMasterKey(masterKey), withOwnModels())
	bob := a.user("bob")

	res := bob.mustOK(bob.do("GET", ownPath+"/options", nil)).json()
	providers, _ := res["providers"].([]any)
	formats, _ := res["formats"].([]any)
	if len(providers) != 8 {
		t.Fatalf("expected 8 provider presets, got %d (%v)", len(providers), providers)
	}
	if len(formats) != 3 {
		t.Fatalf("expected 3 formats, got %d (%v)", len(formats), formats)
	}
	var fmtIDs []string
	for _, f := range formats {
		fmtIDs = append(fmtIDs, f.(map[string]any)["id"].(string))
	}
	for _, want := range []string{"openai", "openai_responses", "anthropic"} {
		if !slices.Contains(fmtIDs, want) {
			t.Fatalf("missing format %q in %v", want, fmtIDs)
		}
	}
}

func TestOwnModelSavesDisplayNameAndAllThreeProtocols(t *testing.T) {
	t.Parallel()
	site := newScriptedModel()
	own := newScriptedModel()
	_, bob := ownApp(t, site, own, newFakeSearch(), "off")

	cases := []struct {
		format, provider, model, displayName, search string
		contextWindow                                int
		thinking                                     bool
	}{
		{"openai", "qwen", "qwen3-max", "Qwen/qwen3-max", "off", 262144, true},
		{"openai_responses", "openai", "gpt-5.4", "OpenAI/gpt-5.4", "provider", 1050000, true},
		{"anthropic", "anthropic", "claude-opus-4-6", "Anthropic/claude-opus-4-6", "provider", 1000000, true},
	}
	for _, tc := range cases {
		saved := bob.mustOK(bob.do("PUT", ownPath, map[string]any{
			"format":           tc.format,
			"provider":         tc.provider,
			"baseUrl":          ownURL,
			"key":              "",
			"model":            tc.model,
			"displayName":      tc.displayName,
			"contextWindow":    tc.contextWindow,
			"search":           tc.search,
			"supportsThinking": tc.thinking,
		})).json()
		if saved["format"] != tc.format || saved["provider"] != tc.provider ||
			saved["model"] != tc.model || saved["displayName"] != tc.displayName ||
			saved["search"] != tc.search || saved["supportsThinking"] != tc.thinking ||
			saved["contextWindow"] != float64(tc.contextWindow) {
			t.Fatalf("saved mismatch for %s: %v", tc.format, saved)
		}
		got := bob.mustOK(bob.do("GET", ownPath, nil)).json()
		if got["displayName"] != tc.displayName || got["supportsThinking"] != tc.thinking {
			t.Fatalf("get mismatch for %s: %v", tc.format, got)
		}
		u := me(t, bob)
		if u["aiProvider"] != tc.displayName+"（自带模型）" {
			t.Fatalf("aiProvider = %v, want %q", u["aiProvider"], tc.displayName+"（自带模型）")
		}
		capAna := u["aiCapabilities"].(map[string]any)["analysis"].(map[string]any)
		if capAna["modelName"] != tc.displayName || capAna["thinking"] != tc.thinking {
			t.Fatalf("aiCapabilities.analysis = %v", capAna)
		}
	}
}

func TestOwnModelThinkingAndWebTogglesPassThroughToAdapter(t *testing.T) {
	t.Parallel()
	site := newScriptedModel()
	own := newScriptedModel(
		texts(goodAnswer), // 1. analysis with personal settings {web:true, thinking:true}
		texts(goodAnswer), // 2. analysis with personal settings {web:false, thinking:false}
		texts("问询回答"),     // 3. inquiry with override {web:false, thinking:true}
		texts("续问回答"),     // 4. dialogue turn {web:false, thinking:true}
		texts("新节点回答"),    // 5. dialogue openNode {web:true, thinking:false}
		step{err: &assistant.Error{Category: assistant.ErrUnavailable, Detail: "down"}},
		step{err: &assistant.Error{Category: assistant.ErrUnavailable, Detail: "down"}},
		texts("重试回答"),     // 6. dialogue retry {web:false, thinking:true}
		texts(goodAnswer), // 7. analysis after supportsThinking=false -> clamped
		texts("不思考续问"),    // 8. dialogue turn after supportsThinking=false -> clamped
	)
	_, bob := ownApp(t, site, own, newFakeSearch(), "off")
	bob.mustOK(bob.do("PUT", ownPath, map[string]any{
		"format": "openai_responses", "provider": "openai", "baseUrl": ownURL,
		"key": "", "model": "gpt-5.4", "displayName": "OpenAI/gpt-5.4",
		"contextWindow": 1050000, "search": "provider", "supportsThinking": true,
	}))
	id, lesson := analysisColumn(t, bob)

	// 1. Personal settings: web=true, thinking=true
	bob.mustOK(bob.do("PUT", "/api/me/analysis-settings", map[string]any{"webSearch": true, "thinking": true}))
	ev1, r1 := analyze(t, bob, id, lesson, agentQuote)
	expectStatus(t, r1, http.StatusOK)
	if lastEvent(t, ev1).name != "done" {
		t.Fatalf("analysis 1 failed: %+v", lastEvent(t, ev1))
	}
	c1 := own.calls()[len(own.calls())-1]
	if !c1.Thinking || !c1.ProviderWeb {
		t.Fatalf("call 1: want Thinking=true ProviderWeb=true, got %+v", c1)
	}

	// 2. Personal settings: web=false, thinking=false
	bob.mustOK(bob.do("PUT", "/api/me/analysis-settings", map[string]any{"webSearch": false, "thinking": false}))
	ev2, r2 := analyze(t, bob, id, lesson, agentQuote)
	expectStatus(t, r2, http.StatusOK)
	done2 := lastEvent(t, ev2)
	if done2.name != "done" {
		t.Fatalf("analysis 2 failed: %+v", done2)
	}
	c2 := own.calls()[len(own.calls())-1]
	if c2.Thinking || c2.ProviderWeb {
		t.Fatalf("call 2: want Thinking=false ProviderWeb=false, got %+v", c2)
	}

	// 3. Inquiry with per-run override {webSearch:false, thinking:true}
	ev3, r3 := postEvents(t, bob, fmt.Sprintf("/api/courses/%d/lessons/%d/analysis", id, lesson), map[string]any{
		"quote": agentQuote["quote"], "prefix": agentQuote["prefix"], "suffix": agentQuote["suffix"],
		"question": "这段话怎么理解？", "webSearch": false, "thinking": true,
	})
	expectStatus(t, r3, http.StatusOK)
	if lastEvent(t, ev3).name != "done" {
		t.Fatalf("inquiry failed: %+v", lastEvent(t, ev3))
	}
	c3 := own.calls()[len(own.calls())-1]
	if !c3.Thinking || c3.ProviderWeb {
		t.Fatalf("call 3 (inquiry): want Thinking=true ProviderWeb=false, got %+v", c3)
	}

	// Pin analysis 2 to test dialogue turns, nodes, retry
	// Re-run/pin: analysis 2 was dropped by inquiry 3, so pin inquiry 3 instead!
	exp := idOf(pin(bob, id, lesson, lastEvent(t, ev3).data["analysisId"].(string)).json())
	t1 := firstTurn(t, bob, exp)

	// 4. Dialogue turn {webSearch:false, thinking:true}
	ev4, r4 := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns", exp), map[string]any{
		"after": t1, "question": question("续问"), "webSearch": false, "thinking": true,
	})
	expectStatus(t, r4, http.StatusOK)
	turn2 := lastEvent(t, ev4).data["result"].(map[string]any)
	c4 := own.calls()[len(own.calls())-1]
	if !c4.Thinking || c4.ProviderWeb {
		t.Fatalf("call 4 (turn): want Thinking=true ProviderWeb=false, got %+v", c4)
	}

	// 5. Dialogue openNode {webSearch:true, thinking:false}
	ev5, r5 := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/nodes", exp), map[string]any{
		"fork": int(turn2["id"].(float64)), "kind": "child", "question": question("子节点"), "webSearch": true, "thinking": false,
	})
	expectStatus(t, r5, http.StatusOK)
	_ = lastEvent(t, ev5)
	c5 := own.calls()[len(own.calls())-1]
	if c5.Thinking || !c5.ProviderWeb {
		t.Fatalf("call 5 (node): want Thinking=false ProviderWeb=true, got %+v", c5)
	}

	// 6. Dialogue retry {webSearch:false, thinking:true}
	evFail, _ := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns", exp), map[string]any{
		"after": int(turn2["id"].(float64)), "question": question("失败轮"), "webSearch": true, "thinking": false,
	})
	failedTurn := lastEvent(t, evFail).data["result"].(map[string]any)
	ev6, r6 := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns/%v/retry", exp, failedTurn["id"]), map[string]any{
		"webSearch": false, "thinking": true,
	})
	expectStatus(t, r6, http.StatusOK)
	if lastEvent(t, ev6).name != "done" {
		t.Fatalf("retry failed: %+v", lastEvent(t, ev6))
	}
	c6 := own.calls()[len(own.calls())-1]
	if !c6.Thinking || c6.ProviderWeb {
		t.Fatalf("call 6 (retry): want Thinking=true ProviderWeb=false, got %+v", c6)
	}

	// 7 & 8. Disable supportsThinking on own model -> clamped to false everywhere
	bob.mustOK(bob.do("PUT", ownPath, map[string]any{
		"format": "openai_responses", "provider": "openai", "baseUrl": ownURL,
		"key": "", "model": "gpt-4.1", "displayName": "OpenAI/gpt-4.1",
		"contextWindow": 1047576, "search": "provider", "supportsThinking": false,
	}))
	bob.mustOK(bob.do("PUT", "/api/me/analysis-settings", map[string]any{"webSearch": true, "thinking": true}))
	ev7, r7 := analyze(t, bob, id, lesson, map[string]any{"quote": "大模型", "prefix": "", "suffix": ""})
	expectStatus(t, r7, http.StatusOK)
	if lastEvent(t, ev7).name != "done" {
		t.Fatalf("analysis 7 failed: %+v", lastEvent(t, ev7))
	}
	if own.calls()[len(own.calls())-1].Thinking {
		t.Fatalf("expected Thinking clamped to false on analysis when own model supportsThinking=false")
	}

	ev8, r8 := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns", exp), map[string]any{
		"after": int(failedTurn["id"].(float64)), "question": question("再问"), "webSearch": true, "thinking": true,
	})
	expectStatus(t, r8, http.StatusOK)
	if lastEvent(t, ev8).name != "done" {
		t.Fatalf("turn 8 failed: %+v", lastEvent(t, ev8))
	}
	if own.calls()[len(own.calls())-1].Thinking {
		t.Fatalf("expected Thinking clamped to false on dialogue when own model supportsThinking=false")
	}
	if len(site.calls()) != 0 {
		t.Fatalf("site model should never be called, got %d calls", len(site.calls()))
	}
}

func TestOwnModelFetchAnthropicFormat(t *testing.T) {
	t.Parallel()
	var gotKey, gotVer string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotKey = r.Header.Get("x-api-key")
		gotVer = r.Header.Get("anthropic-version")
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-opus-4-6","display_name":"Claude Opus 4.6"}],"has_more":false}`))
	}))
	defer upstream.Close()

	a := newApp(t, withMasterKey(masterKey), withOwnModels("127.0.0.0/8"))
	bob := a.user("bob")
	res := bob.mustOK(bob.do("POST", ownPath+"/fetch", map[string]any{
		"format": "anthropic", "provider": "anthropic", "baseUrl": upstream.URL, "key": "sk-ant-test-1234",
	})).json()
	models := res["models"].([]any)
	if len(models) != 1 || gotKey != "sk-ant-test-1234" || gotVer == "" {
		t.Fatalf("anthropic fetch: models=%v key=%q ver=%q", models, gotKey, gotVer)
	}
	m0 := models[0].(map[string]any)
	defaults := m0["defaults"].(map[string]any)
	if m0["id"] != "claude-opus-4-6" || defaults["supportsThinking"] != true || defaults["searchRoute"] != "provider" {
		t.Fatalf("anthropic defaults mismatch: %v", m0)
	}
}

func TestOwnModelWireThinkingAndToolWebToggle(t *testing.T) {
	t.Parallel()
	// 1. DeepSeek tool-route webSearch toggle off removes web_search/web_fetch tools
	own := newScriptedModel(texts(goodAnswer), texts(goodAnswer))
	_, bob := ownApp(t, newScriptedModel(), own, newFakeSearch(), "off")
	bob.mustOK(bob.do("PUT", ownPath, map[string]any{
		"format": "openai", "provider": "deepseek", "baseUrl": ownURL,
		"key": "", "model": "deepseek-chat", "displayName": "DeepSeek/deepseek-chat",
		"contextWindow": 128000, "search": "deepseek", "supportsThinking": true,
	}))
	courseID, lessonID := analysisColumn(t, bob)

	bob.mustOK(bob.do("PUT", "/api/me/analysis-settings", map[string]any{"webSearch": false, "thinking": true}))
	evOff, rOff := analyze(t, bob, courseID, lessonID, agentQuote)
	expectStatus(t, rOff, http.StatusOK)
	if lastEvent(t, evOff).name != "done" {
		t.Fatalf("deepseek web-off analysis failed: %+v", lastEvent(t, evOff))
	}
	cOff := own.calls()[len(own.calls())-1]
	if !cOff.Thinking || slices.ContainsFunc(cOff.Tools, func(ts assistant.ToolSpec) bool { return strings.HasPrefix(ts.Name, "web_") }) {
		t.Fatalf("expected Thinking=true and no web tools when webSearch=false, got thinking=%v tools=%v", cOff.Thinking, cOff.Tools)
	}

	bob.mustOK(bob.do("PUT", "/api/me/analysis-settings", map[string]any{"webSearch": true, "thinking": false}))
	evOn, rOn := analyze(t, bob, courseID, lessonID, agentQuote)
	expectStatus(t, rOn, http.StatusOK)
	if lastEvent(t, evOn).name != "done" {
		t.Fatalf("deepseek web-on analysis failed: %+v", lastEvent(t, evOn))
	}
	cOn := own.calls()[len(own.calls())-1]
	if cOn.Thinking || !slices.ContainsFunc(cOn.Tools, func(ts assistant.ToolSpec) bool { return ts.Name == "web_search" }) {
		t.Fatalf("expected Thinking=false and web_search declared when webSearch=true, got thinking=%v tools=%v", cOn.Thinking, cOn.Tools)
	}

	// 2. Wire-level check through real adapters: OpenAI Responses + Anthropic thinking passthrough
	var mu sync.Mutex
	var wireReqs []map[string]any
	wireSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		wireReqs = append(wireReqs, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		switch r.URL.Path {
		case "/v1/responses":
			_, _ = fmt.Fprintf(w, "event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\n", goodAnswer)
			_, _ = fmt.Fprint(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"usage\":{\"input_tokens\":10,\"output_tokens\":20}}}\n\n")
		case "/v1/messages":
			_, _ = fmt.Fprint(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"claude-opus-4-6\",\"content\":[],\"usage\":{\"input_tokens\":10,\"output_tokens\":0}}}\n\n")
			_, _ = fmt.Fprint(w, "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n")
			_, _ = fmt.Fprintf(w, "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":%q}}\n\n", goodAnswer)
			_, _ = fmt.Fprint(w, "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\n")
			_, _ = fmt.Fprint(w, "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":20}}\n\n")
			_, _ = fmt.Fprint(w, "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer wireSrv.Close()

	wireApp := newApp(t, withMasterKey(masterKey), withOwnModels("127.0.0.0/8"))
	alice := wireApp.user("alice")
	cID, lID := analysisColumn(t, alice)
	alice.mustOK(alice.do("PUT", "/api/me/analysis-settings", map[string]any{"webSearch": true, "thinking": true}))

	// OpenAI Responses wire test
	alice.mustOK(alice.do("PUT", ownPath, map[string]any{
		"format": "openai_responses", "provider": "openai", "baseUrl": wireSrv.URL + "/v1",
		"key": "sk-wire-oa-1234", "model": "gpt-5.4", "displayName": "OpenAI/gpt-5.4",
		"contextWindow": 1050000, "search": "provider", "supportsThinking": true,
	}))
	alice.mustOK(alice.do("PUT", ownPath+"/use", map[string]any{"on": true}))
	evOA, rOA := analyze(t, alice, cID, lID, agentQuote)
	expectStatus(t, rOA, http.StatusOK)
	if lastEvent(t, evOA).name != "done" {
		t.Fatalf("wire openai_responses analysis failed: %+v", lastEvent(t, evOA))
	}
	mu.Lock()
	oaBody := wireReqs[len(wireReqs)-1]
	mu.Unlock()
	if reasoning, _ := oaBody["reasoning"].(map[string]any); reasoning == nil || reasoning["effort"] != "medium" {
		t.Fatalf("expected wire openai_responses reasoning.effort=medium, got %v", oaBody["reasoning"])
	}

	// Anthropic Messages wire test
	alice.mustOK(alice.do("PUT", ownPath, map[string]any{
		"format": "anthropic", "provider": "anthropic", "baseUrl": wireSrv.URL,
		"key": "sk-wire-ant-1234", "model": "claude-opus-4-6", "displayName": "Anthropic/claude-opus-4-6",
		"contextWindow": 1000000, "search": "provider", "supportsThinking": true,
	}))
	evAnt, rAnt := analyze(t, alice, cID, lID, agentQuote)
	expectStatus(t, rAnt, http.StatusOK)
	if lastEvent(t, evAnt).name != "done" {
		t.Fatalf("wire anthropic analysis failed: %+v", lastEvent(t, evAnt))
	}
	mu.Lock()
	antBody := wireReqs[len(wireReqs)-1]
	mu.Unlock()
	if thinking, _ := antBody["thinking"].(map[string]any); thinking == nil || thinking["type"] != "adaptive" {
		t.Fatalf("expected wire anthropic thinking.type=adaptive, got %v", antBody["thinking"])
	}
}

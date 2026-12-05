package server_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/Bank5y/keine/internal/assistant"
)

func TestMeAnalysisSettingsAndCapabilities(t *testing.T) {
	t.Parallel()
	m := newScriptedModel()
	a := newApp(t, withModel(m), withMasterKey(masterKey), withOwnModels("127.0.0.0/8"))
	admin := a.admin()
	alice := a.user("alice")

	// Site model: DeepSeek with thinking supported & deepseek search
	dsID := addModel(t, admin, map[string]any{
		"format": "openai", "provider": "deepseek", "key": "sk-ds-12345678",
		"model": "deepseek-chat", "displayName": "DeepSeek/deepseek-chat",
		"searchRoute": "deepseek", "supportsThinking": true, "rates": rates,
	})
	// Site model: GPT-4.1 without thinking & search off
	plainID := addModel(t, admin, map[string]any{
		"format": "openai", "provider": "openai", "baseUrl": "https://api.openai.com/v1", "key": "sk-oa-12345678",
		"model": "gpt-4.1", "displayName": "OpenAI/gpt-4.1",
		"searchRoute": "off", "supportsThinking": false, "rates": rates,
	})
	admin.mustOK(admin.do("PUT", "/api/admin/turns/analysis", map[string]any{"modelId": dsID}))
	admin.mustOK(admin.do("PUT", "/api/admin/turns/followup", map[string]any{"modelId": plainID}))
	admin.mustOK(admin.do("PUT", "/api/admin/turns/report", map[string]any{"modelId": dsID}))
	admin.mustOK(admin.do("PUT", "/api/admin/turns/concept_index", map[string]any{"modelId": dsID}))

	u := me(t, alice)
	as, ok := u["analysisSettings"].(map[string]any)
	if !ok || as["webSearch"] != true || as["thinking"] != false {
		t.Fatalf("expected default analysisSettings {webSearch:true, thinking:false}, got %v", u["analysisSettings"])
	}
	caps, ok := u["aiCapabilities"].(map[string]any)
	if !ok {
		t.Fatalf("missing aiCapabilities in /api/me: %v", u)
	}
	anaCap := caps["analysis"].(map[string]any)
	folCap := caps["followup"].(map[string]any)
	if anaCap["webSearch"] != true || anaCap["thinking"] != true || anaCap["source"] != "site" {
		t.Fatalf("unexpected analysis capability: %v", anaCap)
	}
	if folCap["webSearch"] != false || folCap["thinking"] != false || folCap["webSearchReason"] == "" || folCap["thinkingReason"] == "" {
		t.Fatalf("unexpected followup capability for off/no-think site model: %v", folCap)
	}

	// Update personal analysis settings
	saved := alice.mustOK(alice.do("PUT", "/api/me/analysis-settings", map[string]any{"webSearch": false, "thinking": true})).json()
	if saved["webSearch"] != false || saved["thinking"] != true {
		t.Fatalf("unexpected PUT response: %v", saved)
	}
	if got := me(t, alice)["analysisSettings"].(map[string]any); got["webSearch"] != false || got["thinking"] != true {
		t.Fatalf("persisted analysisSettings mismatch: %v", got)
	}

	// Switch alice to an own model with thinking=true and web=off
	f := newFakeModel(t)
	alice.mustOK(alice.do("PUT", ownPath, map[string]any{
		"format": "openai", "baseUrl": f.url(), "key": "sk-own-12345678",
		"model": "own-r1", "search": "off", "supportsThinking": true,
	}))
	alice.mustOK(alice.do("PUT", ownPath+"/use", map[string]any{"on": true}))

	capsOwn := me(t, alice)["aiCapabilities"].(map[string]any)
	anaOwn := capsOwn["analysis"].(map[string]any)
	if anaOwn["source"] != "own" || anaOwn["webSearch"] != false || anaOwn["thinking"] != true || anaOwn["webSearchReason"] == "" {
		t.Fatalf("expected own model capabilities, got %v", anaOwn)
	}
}

func TestAnalysisUsesPersonalSettingsClampsUnsupportedAndDropsSearchEstimate(t *testing.T) {
	t.Parallel()
	search := &fakeSearch{}
	// Two calls: standalone entity (no forced search when web off), then normal analysis on no-think model
	m := newScriptedModel(texts(standaloneAnswer), texts(goodAnswer))
	a := newApp(t, withModel(m), withSearch(search), withMasterKey(masterKey))
	admin := a.admin()
	bob := a.user("bob")

	// Model with DeepSeek search + supportsThinking=false
	id := addModel(t, admin, map[string]any{
		"format": "openai", "provider": "deepseek", "key": "sk-ds-12345678",
		"model": "deepseek-no-think", "displayName": "DeepSeek/no-think",
		"searchRoute": "deepseek", "supportsThinking": false, "rates": rates,
	})
	for _, k := range []string{"analysis", "followup", "report", "concept_index"} {
		admin.mustOK(admin.do("PUT", "/api/admin/turns/"+k, map[string]any{"modelId": id}))
	}

	// Plan with 1.0 credit: enough when search (2*1.0=2.0) is excluded, insufficient when webSearch is true!
	onPlan(t, a, bob, 1.0)
	courseID, lesson := analysisColumn(t, bob)

	// Default webSearch=true -> credit estimate includes 2 searches -> 402
	_, r := analyze(t, bob, courseID, lesson, agentQuote)
	expectError(t, r, http.StatusPaymentRequired, "credits_insufficient")

	// Turn webSearch=false, thinking=true -> succeeds (no search estimate) & clamps thinking=false
	bob.mustOK(bob.do("PUT", "/api/me/analysis-settings", map[string]any{"webSearch": false, "thinking": true}))
	events, r := analyze(t, bob, courseID, lesson, agentQuote)
	expectStatus(t, r, http.StatusOK)
	if last := lastEvent(t, events); last.name != "done" {
		t.Fatalf("expected done even for standalone answer with web off, got %+v", last)
	}
	req := m.calls()[0]
	if req.Thinking {
		t.Fatalf("expected Thinking clamped to false on unsupported model")
	}
	if req.ProviderWeb || slices.ContainsFunc(req.Tools, func(t assistant.ToolSpec) bool { return t.Name == "web_search" || t.Name == "web_fetch" }) {
		t.Fatalf("expected no web tools when webSearch=false, got tools=%v providerWeb=%v", req.Tools, req.ProviderWeb)
	}
}

func TestInquiryOverridesOnceWithoutChangingPersonalSettings(t *testing.T) {
	t.Parallel()
	search := &fakeSearch{}
	m := newScriptedModel(texts("回答一"), texts(goodAnswer))
	a := newApp(t, withModel(m), withSearch(search), withMasterKey(masterKey))
	admin := a.admin()
	bob := a.user("bob")

	id := addModel(t, admin, map[string]any{
		"format": "openai", "provider": "deepseek", "key": "sk-ds-12345678",
		"model": "deepseek-chat", "displayName": "DeepSeek/deepseek-chat",
		"searchRoute": "deepseek", "supportsThinking": true, "rates": rates,
	})
	for _, k := range []string{"analysis", "followup", "report", "concept_index"} {
		admin.mustOK(admin.do("PUT", "/api/admin/turns/"+k, map[string]any{"modelId": id}))
	}
	courseID, lesson := analysisColumn(t, bob)

	// Personal default is webSearch=true, thinking=false.
	// Inquiry sends temporary override webSearch=false, thinking=true.
	body := map[string]any{
		"quote": agentQuote["quote"], "prefix": agentQuote["prefix"], "suffix": agentQuote["suffix"],
		"question": "这段话怎么理解？", "webSearch": false, "thinking": true,
	}
	events, r := postEvents(t, bob, fmt.Sprintf("/api/courses/%d/lessons/%d/analysis", courseID, lesson), body)
	expectStatus(t, r, http.StatusOK)
	if last := lastEvent(t, events); last.name != "done" {
		t.Fatalf("inquiry failed: %+v", last)
	}
	call := m.calls()[0]
	if !call.Thinking {
		t.Fatalf("expected inquiry Thinking=true")
	}
	if slices.ContainsFunc(call.Tools, func(t assistant.ToolSpec) bool { return t.Name == "web_search" || t.Name == "web_fetch" }) {
		t.Fatalf("expected inquiry web tools omitted when webSearch=false")
	}
	// Personal settings remain untouched
	if got := me(t, bob)["analysisSettings"].(map[string]any); got["webSearch"] != true || got["thinking"] != false {
		t.Fatalf("inquiry override mutated personal analysisSettings: %v", got)
	}

	// Normal analysis still reads personal settings (webSearch=true, thinking=false)
	events2, r2 := analyze(t, bob, courseID, lesson, agentQuote)
	expectStatus(t, r2, http.StatusOK)
	if last := lastEvent(t, events2); last.name != "done" {
		t.Fatalf("analysis failed: %+v", last)
	}
	call2 := m.calls()[1]
	if call2.Thinking {
		t.Fatalf("expected analysis Thinking=false from personal settings")
	}
	if !slices.ContainsFunc(call2.Tools, func(t assistant.ToolSpec) bool { return t.Name == "web_search" }) {
		t.Fatalf("expected analysis web_search mounted from personal settings")
	}
}

func TestDialogueTurnsNodesAndRetryHonorTogglesAndClamp(t *testing.T) {
	t.Parallel()
	search := &fakeSearch{}
	m := newScriptedModel(
		texts(goodAnswer),
		texts("续问关闭联网且开启思考。"),
		texts("新节点开启联网且关闭思考。"),
		step{err: &assistant.Error{Category: assistant.ErrUnavailable, Detail: "down"}},
		step{err: &assistant.Error{Category: assistant.ErrUnavailable, Detail: "down"}},
		texts("重试关闭联网且开启思考。"),
	)
	a := newApp(t, withModel(m), withSearch(search), withMasterKey(masterKey))
	admin := a.admin()
	bob := a.user("bob")

	anaID := addModel(t, admin, map[string]any{
		"format": "openai", "provider": "deepseek", "key": "sk-ds-12345678",
		"model": "deepseek-chat", "displayName": "DeepSeek/deepseek-chat",
		"searchRoute": "deepseek", "supportsThinking": true, "rates": rates,
	})
	folID := addModel(t, admin, map[string]any{
		"format": "openai", "provider": "deepseek", "key": "sk-ds-12345678",
		"model": "deepseek-chat", "displayName": "DeepSeek/deepseek-chat",
		"searchRoute": "deepseek", "supportsThinking": true, "rates": rates,
	})
	admin.mustOK(admin.do("PUT", "/api/admin/turns/analysis", map[string]any{"modelId": anaID}))
	admin.mustOK(admin.do("PUT", "/api/admin/turns/followup", map[string]any{"modelId": folID}))
	admin.mustOK(admin.do("PUT", "/api/admin/turns/report", map[string]any{"modelId": anaID}))
	admin.mustOK(admin.do("PUT", "/api/admin/turns/concept_index", map[string]any{"modelId": anaID}))

	_, _, exp := pinnedExploration(t, bob)
	t1 := firstTurn(t, bob, exp)

	// 1. Continue turn with webSearch=false, thinking=true
	events1, r1 := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns", exp), map[string]any{
		"after": t1, "question": question("续问一"), "webSearch": false, "thinking": true,
	})
	expectStatus(t, r1, http.StatusOK)
	turn2 := lastEvent(t, events1).data["result"].(map[string]any)
	c1 := m.calls()[1]
	if !c1.Thinking || slices.ContainsFunc(c1.Tools, func(t assistant.ToolSpec) bool { return strings.HasPrefix(t.Name, "web_") }) {
		t.Fatalf("turn call mismatch: thinking=%v tools=%v", c1.Thinking, c1.Tools)
	}

	// 2. Open new node with webSearch=true, thinking=false
	events2, r2 := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/nodes", exp), map[string]any{
		"fork": int(turn2["id"].(float64)), "kind": "child", "question": question("子节点一"), "webSearch": true, "thinking": false,
	})
	expectStatus(t, r2, http.StatusOK)
	_ = lastEvent(t, events2)
	c2 := m.calls()[2]
	if c2.Thinking || !slices.ContainsFunc(c2.Tools, func(t assistant.ToolSpec) bool { return t.Name == "web_search" }) {
		t.Fatalf("node call mismatch: thinking=%v tools=%v", c2.Thinking, c2.Tools)
	}

	// 3. Failed turn then retry with webSearch=false, thinking=true
	eventsFail, _ := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns", exp), map[string]any{
		"after": int(turn2["id"].(float64)), "question": question("失败一轮"), "webSearch": true, "thinking": false,
	})
	failedTurn := lastEvent(t, eventsFail).data["result"].(map[string]any)
	eventsRetry, rRetry := postEvents(t, bob, fmt.Sprintf("/api/explorations/%d/turns/%v/retry", exp, failedTurn["id"]), map[string]any{
		"webSearch": false, "thinking": true,
	})
	expectStatus(t, rRetry, http.StatusOK)
	if last := lastEvent(t, eventsRetry); last.name != "done" {
		t.Fatalf("retry failed: %+v", last)
	}
	cRetry := m.calls()[len(m.calls())-1]
	if !cRetry.Thinking || slices.ContainsFunc(cRetry.Tools, func(t assistant.ToolSpec) bool { return strings.HasPrefix(t.Name, "web_") }) {
		t.Fatalf("retry call mismatch: thinking=%v tools=%v", cRetry.Thinking, cRetry.Tools)
	}
}

package server_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/server"
)

// withDictionary serves ECDICT from internal/dict's fixtures.
func withDictionary(t *testing.T) appOption {
	t.Helper()
	ts := httptest.NewServer(http.FileServer(http.Dir("../dict/testdata")))
	t.Cleanup(ts.Close)
	return func(o *server.Options) { o.DictionaryURL = ts.URL + "/" }
}

func downloadDictionary(t *testing.T, a *app) {
	t.Helper()
	admin := a.admin()
	expectStatus(t, admin.do("POST", "/api/admin/dictionary/download", nil), http.StatusOK)
	deadline := time.Now().Add(15 * time.Second)
	for {
		st := admin.mustOK(admin.do("GET", "/api/admin/dictionary", nil)).json()
		if st["state"] == "ready" {
			if st["entries"].(float64) < 10 {
				t.Fatalf("dictionary %v", st)
			}
			return
		}
		if st["state"] == "failed" || time.Now().After(deadline) {
			t.Fatalf("dictionary %v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestAWordOrPhraseIsLookedUpLocallyAndFree: no model is called, no
// credits are spent; a form is shown by its lemma's entry.
func TestAWordOrPhraseIsLookedUpLocallyAndFree(t *testing.T) {
	t.Parallel()
	m := newScriptedModel()
	a := aiAppWith(t, m, false, withDictionary(t))
	bob := a.user("bob")
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	path := fmt.Sprintf("/api/papers/%d/lookup", id)

	if r := bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json(); r["dictionary"] != false || r["found"] != false {
		t.Fatalf("before the download: %v", r)
	}
	downloadDictionary(t, a)

	gave := bob.mustOK(bob.do("POST", path, map[string]any{"text": " Gave,"})).json()
	e := gave["entry"].(map[string]any)
	if gave["kind"] != "word" || e["headword"] != "Gave" || e["lemma"] != "give" || e["phonetic"] != "giv" {
		t.Fatalf("gave: %v", gave)
	}
	if s := e["senses"].([]any)[1].(map[string]any); s["pos"] != "vt." || s["text"] != "给, 授予, 供给, 产生, 发表, 付出, 献出, 让出" {
		t.Errorf("senses %v", e["senses"])
	}
	nn := bob.mustOK(bob.do("POST", path, map[string]any{"text": "neural network"})).json()
	if nn["kind"] != "phrase" || nn["entry"].(map[string]any)["senses"].([]any)[0].(map[string]any)["text"] != "神经网络" {
		t.Errorf("phrase: %v", nn)
	}
	if miss := bob.mustOK(bob.do("POST", path, map[string]any{"text": "AdS"})).json(); miss["found"] != false || miss["kind"] != "word" {
		t.Errorf("miss: %v", miss)
	}
	if s := bob.mustOK(bob.do("POST", path, map[string]any{"text": "We show that the large N limit holds."})).json(); s["kind"] != "sentence" {
		t.Errorf("sentence: %v", s)
	}
	if len(m.calls()) != 0 || len(runsOf(t, a, bob)) != 0 {
		t.Errorf("%d model calls, %d runs", len(m.calls()), len(runsOf(t, a, bob)))
	}
}

// TestASentenceOrAnEntityIsToldByTheModelAtTheReadersCost.
func TestASentenceOrAnEntityIsToldByTheModelAtTheReadersCost(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(texts("我们表明大 N 极限成立。"), texts(`{"entity": true, "name": "反德西特空间", "category": "物理概念", "intro": "负常曲率的时空。"}`))
	a := aiAppWith(t, m, false, withDictionary(t))
	bob := a.user("bob")
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))

	tr := bob.mustOK(bob.do("POST", fmt.Sprintf("/api/papers/%d/lookup/translation", id), map[string]any{"text": "We show that the large N limit holds."})).json()
	if tr["translation"] != "我们表明大 N 极限成立。" || m.calls()[0].Messages[0].Content != assistant.SelectionTranslationPrompt.System {
		t.Errorf("translation %v", tr)
	}
	e := bob.mustOK(bob.do("POST", fmt.Sprintf("/api/papers/%d/lookup/entity", id), map[string]any{"text": "AdS", "sentence": "supergravity on AdS spacetimes"})).json()
	if e["entity"] != true || e["name"] != "反德西特空间" {
		t.Errorf("entity %v", e)
	}
	if runs := runsOf(t, a, bob); len(runs) != 2 || runs[0].(map[string]any)["kind"] != "translation" {
		t.Errorf("runs %v", runs)
	}
}

package server_test

import (
	"errors"
	"fmt"
	"net/url"
	"testing"
	"time"
)

// waitTitle waits until the paper's card has a translated title, and
// returns it.
func waitTitle(t *testing.T, c *client, id any) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		p := c.mustOK(c.do("GET", fmt.Sprintf("/api/papers/%v", id), nil)).json()["paper"].(map[string]any)
		if s := p["translatedTitle"].(string); s != "" {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("no translated title: %v", p)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAPaperGetsItsTranslatedTitleForEveryReader(t *testing.T) {
	t.Parallel()
	m := newScriptedModel()
	a := aiApp(t, m)
	alice, bob := a.user("alice"), a.user("bob")
	p := addPaper(t, alice, "2210.03629")
	if p["translatedTitle"] != "" {
		t.Errorf("a title before it was translated: %v", p["translatedTitle"])
	}
	want := "译：" + p["title"].(string)
	if got := waitTitle(t, bob, p["id"]); got != want {
		t.Errorf("translated title %q, want %q", got, want)
	}
	if calls := m.titleCalls(); len(calls) != 1 || len(m.calls()) != 0 {
		t.Errorf("titles sent %v, other calls %d", calls, len(m.calls()))
	}

	// the library lists it, and finds the paper by it
	list := bob.mustOK(bob.do("GET", "/api/papers?q="+url.QueryEscape("译："), nil)).list("papers")
	if len(list) != 1 || list[0].(map[string]any)["translatedTitle"] != want {
		t.Errorf("found by its translated title: %v", list)
	}
}

func TestATitleThatFailedIsNotKeptAndAPaperAddedBeforeAModelGetsOne(t *testing.T) {
	t.Parallel()
	m := newScriptedModel()
	m.title = func(title string) (string, error) {
		if title == "Large N" {
			return "", errors.New("down")
		}
		return "两行\n译名", nil
	}
	a := newApp(t, withModel(m), withMasterKey(masterKey), withArxiv(fakeArxiv{extra: sharedPaper}))
	alice := a.user("alice")
	react := addPaper(t, alice, "2210.03629")
	large := addPaper(t, alice, "2401.00002")
	mapModel(t, a, map[string]any{"searchRoute": "off"}, false)

	deadline := time.Now().Add(15 * time.Second)
	for len(m.titleCalls()) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("titles sent: %v", m.titleCalls())
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	for _, p := range []map[string]any{react, large} {
		got := alice.mustOK(alice.do("GET", fmt.Sprintf("/api/papers/%v", p["id"]), nil)).json()["paper"].(map[string]any)
		if got["translatedTitle"] != "" {
			t.Errorf("%v kept %q", p["arxivId"], got["translatedTitle"])
		}
	}
	// a failed title waits before it is tried again, though asked
	admin := a.admin()
	models := admin.mustOK(admin.do("GET", "/api/admin/models", nil)).list("models")
	admin.mustOK(admin.do("PUT", "/api/admin/turns/translation", map[string]any{"modelId": models[0].(map[string]any)["id"]}))
	time.Sleep(200 * time.Millisecond)
	if n := len(m.titleCalls()); n != 2 {
		t.Errorf("%d title calls, want 2", n)
	}
}

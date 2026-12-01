package server_test

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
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
	awaitDictionary(t, admin)
}

// awaitDictionary waits for the dictionary to be ready.
func awaitDictionary(t *testing.T, admin *client) {
	t.Helper()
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

// TestTheDictionaryDownloadTellsItsProgress: while ecdict.csv is half
// sent, the admin page is told which file, and how far along it is.
func TestTheDictionaryDownloadTellsItsProgress(t *testing.T) {
	t.Parallel()
	csv, err := os.ReadFile("../dict/testdata/ecdict.csv")
	if err != nil {
		t.Fatal(err)
	}
	half, release := len(csv)/2, make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "ecdict.csv") {
			http.ServeFile(w, r, "../dict/testdata"+r.URL.Path)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(csv)))
		_, _ = w.Write(csv[:half])
		w.(http.Flusher).Flush()
		<-release
		_, _ = w.Write(csv[half:])
	}))
	t.Cleanup(ts.Close)
	var once sync.Once
	let := func() { once.Do(func() { close(release) }) }
	t.Cleanup(let) // a failed test must not leave the handler waiting
	a := aiAppWith(t, newScriptedModel(), false, func(o *server.Options) { o.DictionaryURL = ts.URL + "/" })
	admin := a.admin()
	expectStatus(t, admin.do("POST", "/api/admin/dictionary/download", nil), http.StatusOK)

	deadline := time.Now().Add(10 * time.Second)
	for {
		st := admin.mustOK(admin.do("GET", "/api/admin/dictionary", nil)).json()
		p, _ := st["progress"].(map[string]any)
		if p != nil && p["file"] == "ecdict.csv" && p["done"] == float64(half) {
			if st["state"] != "downloading" || p["phase"] != "download" || p["total"] != float64(len(csv)) {
				t.Fatalf("half way: %v", st)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no progress: %v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	let()
	for st := admin.mustOK(admin.do("GET", "/api/admin/dictionary", nil)).json(); st["state"] != "ready"; st = admin.mustOK(admin.do("GET", "/api/admin/dictionary", nil)).json() {
		if st["state"] == "failed" || time.Now().After(deadline) {
			t.Fatalf("dictionary %v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if st := admin.mustOK(admin.do("GET", "/api/admin/dictionary", nil)).json(); st["progress"] != nil {
		t.Errorf("progress once ready: %v", st)
	}
}

// uploadDictionary posts files (form field to its content) as the
// admin page's upload does.
func uploadDictionary(c *client, files map[string][]byte) resp {
	c.a.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for field, b := range files {
		fw, _ := w.CreateFormFile(field, field+".txt")
		_, _ = fw.Write(b)
	}
	_ = w.Close()
	req, _ := http.NewRequest("POST", c.a.srv.URL+"/api/admin/dictionary/upload", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return c.send(req)
}

// TestAnAdminUploadsTheDictionaryByHand: where GitHub cannot be reached,
// ecdict.csv (and, if at hand, lemma.en.txt) uploaded from the admin's
// own computer is imported as a download would be.
func TestAnAdminUploadsTheDictionaryByHand(t *testing.T) {
	t.Parallel()
	csv, _ := os.ReadFile("../dict/testdata/ecdict.csv")
	lemmas, _ := os.ReadFile("../dict/testdata/lemma.en.txt")
	a := aiAppWith(t, newScriptedModel(), false)
	admin, bob := a.admin(), a.user("bob")
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	look := func(w string) map[string]any {
		return bob.mustOK(bob.do("POST", fmt.Sprintf("/api/papers/%d/lookup", id), map[string]any{"text": w})).json()
	}

	expectStatus(t, uploadDictionary(bob, map[string][]byte{"entries": csv}), http.StatusForbidden)
	expectStatus(t, uploadDictionary(admin, map[string][]byte{"lemmas": lemmas}), http.StatusBadRequest)
	expectStatus(t, uploadDictionary(admin, map[string][]byte{"entries": []byte("word,phonetic\nhello,h\n")}), http.StatusBadRequest)
	if st := admin.mustOK(admin.do("GET", "/api/admin/dictionary", nil)).json(); st["state"] != "none" {
		t.Fatalf("a refused upload changed the dictionary: %v", st)
	}

	// without the lemma list, a form only it knows is not found
	admin.mustOK(uploadDictionary(admin, map[string][]byte{"entries": csv}))
	awaitDictionary(t, admin)
	if e := look("gave")["entry"].(map[string]any); e["lemma"] != "give" {
		t.Errorf("gave without the lemma list: %v", e)
	}
	if r := look("retrieved"); r["found"] != false {
		t.Errorf("retrieved without the lemma list: %v", r)
	}

	admin.mustOK(uploadDictionary(admin, map[string][]byte{"entries": csv, "lemmas": lemmas}))
	awaitDictionary(t, admin)
	if e := look("retrieved")["entry"].(map[string]any); e["lemma"] != "retrieve" {
		t.Errorf("retrieved: %v", e)
	}
}

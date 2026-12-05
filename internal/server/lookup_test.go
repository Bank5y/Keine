package server_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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
	"github.com/Bank5y/keine/internal/lookup"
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

// setLookupMode switches the reader's selection translation path.
func setLookupMode(t *testing.T, c *client, mode string) {
	t.Helper()
	c.mustOK(c.do("PUT", "/api/me/lookup", map[string]any{"mode": mode}))
}

// TestTheLookupPathIsTheReadersOwnSettingAIByDefault (#276).
func TestTheLookupPathIsTheReadersOwnSettingAIByDefault(t *testing.T) {
	t.Parallel()
	a := newApp(t)
	bob, carol := a.user("bob"), a.user("carol")
	if m := me(t, bob)["lookupMode"]; m != "ai" {
		t.Fatalf("by default %v", m)
	}
	setLookupMode(t, bob, "dict")
	if m := me(t, bob)["lookupMode"]; m != "dict" {
		t.Errorf("after switching %v", m)
	}
	if m := me(t, carol)["lookupMode"]; m != "ai" {
		t.Errorf("another reader's %v", m)
	}
	expectError(t, bob.do("PUT", "/api/me/lookup", map[string]any{"mode": "magic"}), http.StatusBadRequest, "bad_lookup_mode")
}

// TestOnTheDictionaryPathAWordIsLookedUpLocallyAndFree: no model is
// called, no credits are spent; a form is shown by its lemma's entry; a
// sentence is not translated (#282, #276).
func TestOnTheDictionaryPathAWordIsLookedUpLocallyAndFree(t *testing.T) {
	t.Parallel()
	m := newScriptedModel()
	a := aiAppWith(t, m, false, withDictionary(t))
	bob := a.user("bob")
	setLookupMode(t, bob, "dict")
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	path := fmt.Sprintf("/api/papers/%d/lookup", id)

	if r := bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json(); r["dictionary"] != false || r["found"] != false || r["source"] != "dict" {
		t.Fatalf("before the download: %v", r)
	}
	downloadDictionary(t, a)

	gave := bob.mustOK(bob.do("POST", path, map[string]any{"text": " Gave,"})).json()
	if gave["kind"] != "word" || gave["source"] != "dict" || gave["headword"] != "Gave" || gave["lemma"] != "give" || gave["credit"] != "ECDICT（MIT）" {
		t.Fatalf("gave: %v", gave)
	}
	if p := gave["phonetics"].([]any)[0].(map[string]any); p["symbol"] != "giv" {
		t.Errorf("phonetics %v", gave["phonetics"])
	}
	if s := gave["senses"].([]any)[1].(map[string]any); s["pos"] != "vt." || len(s["means"].([]any)) != 8 || s["means"].([]any)[1] != "授予" {
		t.Errorf("senses %v", gave["senses"])
	}
	if _, ok := gave["fallback"]; ok {
		t.Errorf("fell back on the reader's own path: %v", gave)
	}
	nn := bob.mustOK(bob.do("POST", path, map[string]any{"text": "neural network"})).json()
	if nn["kind"] != "phrase" || nn["senses"].([]any)[0].(map[string]any)["means"].([]any)[0] != "神经网络" {
		t.Errorf("phrase: %v", nn)
	}
	if miss := bob.mustOK(bob.do("POST", path, map[string]any{"text": "AdS", "sentence": "supergravity on AdS spacetimes"})).json(); miss["found"] != false || miss["kind"] != "word" || miss["dictionary"] != true {
		t.Errorf("miss: %v", miss)
	}
	sentence := "We show that the large N limit holds."
	if s := bob.mustOK(bob.do("POST", path, map[string]any{"text": sentence})).json(); s["kind"] != "sentence" || s["found"] != false {
		t.Errorf("sentence: %v", s)
	}
	expectError(t, bob.do("POST", path+"/translation", map[string]any{"text": sentence}), http.StatusConflict, "lookup_ai_off")
	if len(m.calls()) != 0 || len(runsOf(t, a, bob)) != 0 {
		t.Errorf("%d model calls, %d runs", len(m.calls()), len(runsOf(t, a, bob)))
	}
}

// explained is a model's explanation of "gave" in its sentence.
const explained = `{"kind": "word", "phonetics": [{"region": "uk", "symbol": "ɡeɪv"}], "senses": [{"pos": "v.", "means": ["给", "提出"]}], "forms": [{"name": "原形", "words": ["give"]}], "relations": [{"type": "synonym", "words": ["offered"]}], "contextual": "在本句中指「提出」证明。"}`

// TestOnTheAIPathTheModelTellsTheSelectionAtTheReadersCost (#277): a word
// explained in its sentence, a proper noun, a sentence translated; each
// a run of the reader's.
func TestOnTheAIPathTheModelTellsTheSelectionAtTheReadersCost(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(texts(explained), texts(`{"kind": "entity", "entity": {"name": "反德西特空间", "category": "物理概念", "intro": "负常曲率的时空。"}}`), texts("我们表明大 N 极限成立。"))
	a := aiAppWith(t, m, false, withDictionary(t))
	bob := a.user("bob")
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	path := fmt.Sprintf("/api/papers/%d/lookup", id)

	gave := bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave", "sentence": "Maldacena gave a proof."})).json()
	if gave["source"] != "ai" || gave["kind"] != "word" || gave["found"] != true || gave["headword"] != "gave" || gave["credit"] != "AI 生成" || gave["contextual"] != "在本句中指「提出」证明。" {
		t.Fatalf("gave: %v", gave)
	}
	if r := gave["relations"].([]any)[0].(map[string]any); r["type"] != "synonym" {
		t.Errorf("relations %v", gave["relations"])
	}
	if c := m.calls()[0].Messages; c[0].Content != assistant.SelectionExplanationPrompt.System || !strings.Contains(c[1].Content, "Maldacena gave a proof.") {
		t.Errorf("request %v", c)
	}
	ads := bob.mustOK(bob.do("POST", path, map[string]any{"text": "AdS", "sentence": "supergravity on AdS spacetimes"})).json()
	if e, _ := ads["entity"].(map[string]any); ads["kind"] != "entity" || e["name"] != "反德西特空间" {
		t.Errorf("entity: %v", ads)
	}
	sentence := "We show that the large N limit holds."
	if s := bob.mustOK(bob.do("POST", path, map[string]any{"text": sentence})).json(); s["kind"] != "sentence" || len(m.calls()) != 2 {
		t.Errorf("a sentence is translated only when asked: %v", s)
	}
	tr := bob.mustOK(bob.do("POST", path+"/translation", map[string]any{"text": sentence})).json()
	if tr["source"] != "ai" || tr["kind"] != "sentence" || tr["translation"] != "我们表明大 N 极限成立。" || m.calls()[2].Messages[0].Content != assistant.SelectionTranslationPrompt.System {
		t.Errorf("translation %v", tr)
	}
	if runs := runsOf(t, a, bob); len(runs) != 3 || runs[0].(map[string]any)["kind"] != "translation" {
		t.Errorf("runs %v", runs)
	}
}

// TestTheAIPathFallsBackToTheDictionary (#276): out of credits, the
// model failing or telling nothing usable, the reader gets the local
// dictionary's entry and why.
func TestTheAIPathFallsBackToTheDictionary(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(unavailable(), unavailable(), texts("I think it means to give."), texts(explained))
	a := aiAppWith(t, m, false, withDictionary(t))
	downloadDictionary(t, a)
	bob := a.user("bob")
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	path := fmt.Sprintf("/api/papers/%d/lookup", id)
	fellBack := func(r map[string]any, reason string) {
		t.Helper()
		f, _ := r["fallback"].(map[string]any)
		if r["source"] != "dict" || f["from"] != "ai" || f["reason"] != reason {
			t.Errorf("want a fallback for %s: %v", reason, r)
		}
	}

	failed := bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json()
	fellBack(failed, "error")
	if failed["found"] != true || failed["lemma"] != "give" {
		t.Errorf("the dictionary's entry: %v", failed)
	}
	fellBack(bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json(), "error")
	if ok := bob.mustOK(bob.do("POST", path, map[string]any{"text": "AdS"})).json(); ok["found"] != true || ok["source"] != "ai" {
		t.Errorf("explained: %v", ok)
	}

	onPlan(t, a, bob, 0)
	calls := len(m.calls())
	fellBack(bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json(), "credits")
	tr := bob.mustOK(bob.do("POST", path+"/translation", map[string]any{"text": "We show that the large N limit holds."})).json()
	fellBack(tr, "credits")
	if tr["found"] != false || tr["translation"] != nil {
		t.Errorf("an untranslated sentence: %v", tr)
	}
	if len(m.calls()) != calls {
		t.Errorf("the model was called with no credits")
	}
}

// TestWithNoTranslationModelTheAIPathFallsBack.
func TestWithNoTranslationModelTheAIPathFallsBack(t *testing.T) {
	t.Parallel()
	a := newApp(t, withDictionary(t))
	downloadDictionary(t, a)
	bob := a.user("bob")
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	r := bob.mustOK(bob.do("POST", fmt.Sprintf("/api/papers/%d/lookup", id), map[string]any{"text": "gave"})).json()
	if f, _ := r["fallback"].(map[string]any); r["found"] != true || f["reason"] != "unavailable" {
		t.Errorf("%v", r)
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
	setLookupMode(t, bob, "dict")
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
	if e := look("gave"); e["lemma"] != "give" {
		t.Errorf("gave without the lemma list: %v", e)
	}
	if r := look("retrieved"); r["found"] != false {
		t.Errorf("retrieved without the lemma list: %v", r)
	}

	admin.mustOK(uploadDictionary(admin, map[string][]byte{"entries": csv, "lemmas": lemmas}))
	awaitDictionary(t, admin)
	if e := look("retrieved"); e["lemma"] != "retrieve" {
		t.Errorf("retrieved: %v", e)
	}
}

type namedUpload struct {
	filename string
	body     []byte
}

func uploadDictionaryNamed(c *client, files map[string]namedUpload) resp {
	c.a.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for field, f := range files {
		fw, _ := w.CreateFormFile(field, f.filename)
		_, _ = fw.Write(f.body)
	}
	_ = w.Close()
	req, _ := http.NewRequest("POST", c.a.srv.URL+"/api/admin/dictionary/upload", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return c.send(req)
}

func dictTarGzOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for name, body := range files {
		hdr := &tar.Header{
			Name:     name,
			Typeflag: tar.TypeReg,
			Mode:     0o644,
			Size:     int64(len(body)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// Seam under test: POST /api/admin/dictionary/upload -> POST /api/papers/{id}/lookup.
// Catches: end-to-end multipart upload of .zip and .tar.gz source archives
// (including subdirectories and optional lemma.en.txt), error HTTP status/code
// mapping, Postgres import, and dictionary lookup; plus archive bomb rejection.
// Misses: browser file-picker extension filtering and UI hints.
func TestAnAdminUploadsDictionarySourceArchive(t *testing.T) {
	t.Parallel()
	csvBytes, err := os.ReadFile("../dict/testdata/ecdict.csv")
	if err != nil {
		t.Fatal(err)
	}
	lemmaBytes, err := os.ReadFile("../dict/testdata/lemma.en.txt")
	if err != nil {
		t.Fatal(err)
	}

	a := aiAppWith(t, newScriptedModel(), false)
	admin, bob := a.admin(), a.user("bob")
	setLookupMode(t, bob, "dict")
	paperID := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	look := func(w string) map[string]any {
		return bob.mustOK(bob.do("POST", fmt.Sprintf("/api/papers/%d/lookup", paperID), map[string]any{"text": w})).json()
	}

	// Reject archives without ecdict.csv and corrupt archives before touching state.
	noCSVZip := zipOf(t, map[string]string{"ecdict-sqlite-28/ecdict.sqlite": "sqlite", "__MACOSX/ecdict.csv": "junk"})
	r := uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"ecdict-sqlite-28.zip", noCSVZip}})
	expectError(t, r, http.StatusBadRequest, "bad_dictionary")
	if !strings.Contains(string(r.body), "ecdict.csv") {
		t.Errorf("missing ecdict.csv message: %s", r.body)
	}

	noCSVTarGz := dictTarGzOf(t, map[string]string{"ECDICT-1.0.28/README.md": "hello"})
	expectError(t, uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"ECDICT-1.0.28.tar.gz", noCSVTarGz}}), http.StatusBadRequest, "bad_dictionary")
	badCSVZip := zipOf(t, map[string]string{"ECDICT-1.0.28/ecdict.csv": "word,phonetic\nhello,h\n"})
	expectError(t, uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"bad-csv.zip", badCSVZip}}), http.StatusBadRequest, "bad_dictionary")
	expectError(t, uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"broken.zip", []byte("not-a-zip")}}), http.StatusBadRequest, "bad_dictionary")
	if st := admin.mustOK(admin.do("GET", "/api/admin/dictionary", nil)).json(); st["state"] != "none" {
		t.Fatalf("refused archive changed dictionary state: %v", st)
	}

	// Upload .zip without lemma.en.txt first.
	zipNoLemma := zipOf(t, map[string]string{
		"ECDICT-1.0.28/ecdict.csv": string(csvBytes),
	})
	admin.mustOK(uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"ECDICT-1.0.28.zip", zipNoLemma}}))
	awaitDictionary(t, admin)
	if e := look("gave"); e["lemma"] != "give" {
		t.Errorf("gave from zip without lemmas: %v", e)
	}
	if miss := look("retrieved"); miss["found"] != false {
		t.Errorf("retrieved without lemma.en.txt: %v", miss)
	}

	// Upload .zip with nested ecdict.csv and lemma.en.txt (and __MACOSX decoy).
	zipWithLemma := zipOf(t, map[string]string{
		"__MACOSX/ECDICT-1.0.28/ecdict.csv": "bad,header\n",
		"ECDICT-1.0.28/ecdict.csv":          string(csvBytes),
		"ECDICT-1.0.28/lemma.en.txt":        string(lemmaBytes),
	})
	admin.mustOK(uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"ECDICT-1.0.28.zip", zipWithLemma}}))
	awaitDictionary(t, admin)
	if e := look("retrieved"); e["lemma"] != "retrieve" {
		t.Errorf("retrieved from zip with lemmas: %v", e)
	}
	if nn := look("neural network"); nn["kind"] != "phrase" {
		t.Errorf("phrase from zip: %v", nn)
	}

	// Upload .tar.gz with nested ecdict.csv and lemma.en.txt.
	targz := dictTarGzOf(t, map[string]string{
		"__MACOSX/ECDICT-1.0.28/ecdict.csv": "bad,header\n",
		"ECDICT-1.0.28/ecdict.csv":          string(csvBytes),
		"ECDICT-1.0.28/lemma.en.txt":        string(lemmaBytes),
	})
	admin.mustOK(uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"ECDICT-1.0.28.tar.gz", targz}}))
	awaitDictionary(t, admin)
	if e := look("retrieved"); e["lemma"] != "retrieve" {
		t.Errorf("retrieved from tar.gz: %v", e)
	}
	admin.mustOK(uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"ECDICT-1.0.28.tgz", targz}}))
	awaitDictionary(t, admin)
	if e := look("retrieved"); e["lemma"] != "retrieve" {
		t.Errorf("retrieved from tgz: %v", e)
	}

	// Upload .zip without lemma.en.txt alongside explicit lemmas field.
	admin.mustOK(uploadDictionaryNamed(admin, map[string]namedUpload{
		"entries": {"ECDICT-1.0.28.zip", zipNoLemma},
		"lemmas":  {"lemma.en.txt", lemmaBytes},
	}))
	awaitDictionary(t, admin)
	if e := look("retrieved"); e["lemma"] != "retrieve" {
		t.Errorf("retrieved from zip + explicit lemmas: %v", e)
	}

	// Rejected upload afterwards must keep dictionary ready.
	expectError(t, uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"empty.zip", noCSVZip}}), http.StatusBadRequest, "bad_dictionary")
	if st := admin.mustOK(admin.do("GET", "/api/admin/dictionary", nil)).json(); st["state"] != "ready" {
		t.Fatalf("ready dictionary disturbed by rejected upload: %v", st)
	}
}

func TestDictionaryUploadRejectsArchiveBombs(t *testing.T) {
	t.Parallel()
	a := newApp(t, withUploadLimit(4<<10))
	admin := a.admin()

	zipBomb := zipOf(t, map[string]string{
		"ECDICT-1.0.28/ecdict.csv": "word,phonetic,translation,exchange,tag\n" + strings.Repeat("a", 32<<10),
	})
	if len(zipBomb) >= 4<<10 {
		t.Fatalf("expected compressed zip bomb < 4KiB, got %d", len(zipBomb))
	}
	rz := uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"bomb.zip", zipBomb}})
	expectError(t, rz, http.StatusRequestEntityTooLarge, "dictionary_too_large")
	if !strings.Contains(string(rz.body), "解压后") {
		t.Errorf("expected unpacked limit message, got %s", rz.body)
	}

	tarGzBomb := dictTarGzOf(t, map[string]string{
		"ECDICT-1.0.28/ecdict.csv": "word,phonetic,translation,exchange,tag\n",
		"ECDICT-1.0.28/junk.bin":   strings.Repeat("a", 32<<10),
	})
	if len(tarGzBomb) >= 4<<10 {
		t.Fatalf("expected compressed tar.gz bomb < 4KiB, got %d", len(tarGzBomb))
	}
	rt := uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"bomb.tar.gz", tarGzBomb}})
	expectError(t, rt, http.StatusRequestEntityTooLarge, "dictionary_too_large")
	if !strings.Contains(string(rt.body), "解压后") {
		t.Errorf("expected unpacked limit message, got %s", rt.body)
	}

	oversizedUpload := bytes.Repeat([]byte("x"), 5<<10)
	expectError(t, uploadDictionaryNamed(admin, map[string]namedUpload{"entries": {"big.csv", oversizedUpload}}), http.StatusRequestEntityTooLarge, "dictionary_too_large")
}

// TestTheAIPathCostsCreditsOnTheSitesModelAndNoneOnTheReadersOwn (#277):
// on their own model a reader with no credits is still explained to, and
// its failure falls back to the dictionary, never to the site's model.
func TestTheAIPathCostsCreditsOnTheSitesModelAndNoneOnTheReadersOwn(t *testing.T) {
	t.Parallel()
	costly := func() step {
		s := texts(explained)
		s.result.Usage = assistant.Usage{Input: n64(100_000), Output: n64(50_000)}
		return s
	}
	t.Run("site", func(t *testing.T) {
		t.Parallel()
		a := aiAppWith(t, newScriptedModel(costly()), false)
		bob := a.user("bob")
		id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
		if r := bob.mustOK(bob.do("POST", fmt.Sprintf("/api/papers/%d/lookup", id), map[string]any{"text": "gave"})).json(); r["source"] != "ai" {
			t.Fatalf("%v", r)
		}
		if used := credits(t, bob)["used"].(float64); used <= 0 {
			t.Errorf("used %v credits", used)
		}
	})
	t.Run("own", func(t *testing.T) {
		t.Parallel()
		site := newScriptedModel()
		a, bob := ownApp(t, site, newScriptedModel(costly(), unavailable(), unavailable()), newFakeSearch(), "off")
		onPlan(t, a, bob, 0)
		id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
		path := fmt.Sprintf("/api/papers/%d/lookup", id)
		if r := bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json(); r["source"] != "ai" {
			t.Errorf("on the own model with no credits: %v", r)
		}
		r := bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json()
		if f, _ := r["fallback"].(map[string]any); f["reason"] != "own_error" {
			t.Errorf("own model failing: %v", r)
		}
		if len(site.calls()) != 0 || !near(credits(t, bob)["used"], 0) {
			t.Errorf("site model %d calls, credits %v", len(site.calls()), credits(t, bob))
		}
	})
}

// Seam under test (Slice 3b): Wiktionary admin download/upload endpoints and
// layered lookup priority (ECDICT first without merging, Wiktionary fallback,
// Wiktionary-only mode, AI fallback to Wiktionary) over real HTTP + Postgres.
// Catches: route wiring, auth/admin gating, error codes (400/409/413), progress &
// ResumeDownloads, ECDICT/Wiktionary isolation, CreditWiktionary attribution.
// Misses: browser UI rendering (covered in Slice 4).

func withWiktionary(t *testing.T, file string) appOption {
	t.Helper()
	ts := httptest.NewServer(http.FileServer(http.Dir("../dict/testdata")))
	t.Cleanup(ts.Close)
	return func(o *server.Options) { o.WiktionaryURL = ts.URL + "/" + file }
}

func downloadWiktionary(t *testing.T, a *app) {
	t.Helper()
	admin := a.admin()
	expectStatus(t, admin.do("POST", "/api/admin/dictionary/wiktionary/download", nil), http.StatusOK)
	awaitWiktionary(t, admin)
}

func awaitWiktionary(t *testing.T, admin *client) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		st := admin.mustOK(admin.do("GET", "/api/admin/dictionary/wiktionary", nil)).json()
		if st["state"] == "ready" {
			if st["entries"].(float64) < 5 {
				t.Fatalf("wiktionary %v", st)
			}
			return
		}
		if st["state"] == "failed" || time.Now().After(deadline) {
			t.Fatalf("wiktionary %v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func uploadWiktionary(c *client, filename string, data []byte) resp {
	c.a.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, _ := w.CreateFormFile("file", filename)
	_, _ = fw.Write(data)
	_ = w.Close()
	req, _ := http.NewRequest("POST", c.a.srv.URL+"/api/admin/dictionary/wiktionary/upload", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return c.send(req)
}

func TestWiktionaryLayeringWithAndWithoutECDICT(t *testing.T) {
	t.Parallel()
	// Start with ONLY Wiktionary downloaded (no ECDICT, no WordNet).
	a := aiAppWith(t, newScriptedModel(), false, withDictionary(t), withWiktionary(t, "wiktionary.jsonl.gz"), withWordNet(t))
	downloadWiktionary(t, a)
	bob := a.user("bob")
	setLookupMode(t, bob, "dict")
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	path := fmt.Sprintf("/api/papers/%d/lookup", id)

	// 1. Only Wiktionary ready -> dictionary: true, "give" comes from Wiktionary with multi-POS senses & UK/US phonetics.
	give := bob.mustOK(bob.do("POST", path, map[string]any{"text": "give"})).json()
	if give["source"] != "dict" || give["credit"] != lookup.CreditWiktionary || give["found"] != true || give["dictionary"] != true {
		t.Fatalf("wiktionary-only give = %v", give)
	}
	if senses, _ := give["senses"].([]any); len(senses) < 4 {
		t.Errorf("expected merged verb+noun Chinese+English senses, got %v", give["senses"])
	}

	// 2. English-only entry ("agentic") still shown with Found: true and Wiktionary credit.
	agentic := bob.mustOK(bob.do("POST", path, map[string]any{"text": "agentic"})).json()
	if agentic["found"] != true || agentic["credit"] != lookup.CreditWiktionary || agentic["dictionary"] != true {
		t.Fatalf("agentic = %v", agentic)
	}
	if s := agentic["senses"].([]any)[0].(map[string]any); s["means"].([]any)[0] != "Relating to or exhibiting agency." {
		t.Errorf("agentic senses = %v", agentic["senses"])
	}

	// 3. Inflected form ("tokenizations") resolved via Wiktionary forms without ECDICT.
	toks := bob.mustOK(bob.do("POST", path, map[string]any{"text": "tokenizations"})).json()
	if toks["found"] != true || toks["lemma"] != "tokenization" || toks["credit"] != lookup.CreditWiktionary {
		t.Fatalf("tokenizations = %v", toks)
	}

	// 4. Miss while only Wiktionary is ready reports dictionary: true, found: false.
	miss := bob.mustOK(bob.do("POST", path, map[string]any{"text": "nonexistentword"})).json()
	if miss["found"] != false || miss["dictionary"] != true {
		t.Fatalf("miss = %v", miss)
	}

	// 5. Download WordNet (still no ECDICT):
	//    - "give" hits Wiktionary (Layer 1b) and is enriched with WordNet relations (Layer 2)
	//    - "took" misses Wiktionary and falls back to standalone WordNet
	downloadWordNet(t, a)
	giveWiktWN := bob.mustOK(bob.do("POST", path, map[string]any{"text": "give"})).json()
	if giveWiktWN["credit"] != "Wiktionary（CC BY-SA 4.0）· WordNet（CC BY 4.0）" || len(giveWiktWN["relations"].([]any)) == 0 {
		t.Fatalf("Wiktionary + WordNet layered give = %v", giveWiktWN)
	}
	took := bob.mustOK(bob.do("POST", path, map[string]any{"text": "took"})).json()
	if took["found"] != true || took["lemma"] != "take" || !strings.Contains(took["credit"].(string), lookup.CreditWordNet) {
		t.Fatalf("standalone WordNet took = %v", took)
	}

	// 6. Now download ECDICT: ECDICT hits ("give") MUST return ECDICT + WordNet without querying/merging Wiktionary!
	downloadDictionary(t, a)
	giveEC := bob.mustOK(bob.do("POST", path, map[string]any{"text": "give"})).json()
	if giveEC["credit"] != "ECDICT（MIT）· WordNet（CC BY 4.0）" || giveEC["found"] != true {
		t.Fatalf("with ECDICT ready, give = %v", giveEC)
	}
	// Verify Wiktionary English gloss was NOT merged into ECDICT result.
	for _, raw := range giveEC["senses"].([]any) {
		for _, m := range raw.(map[string]any)["means"].([]any) {
			if strings.Contains(m.(string), "To move, shift") {
				t.Fatalf("ECDICT result merged Wiktionary sense: %v", giveEC)
			}
		}
	}

	// 7. ECDICT miss ("agentic", "tokenizations") STILL falls back to Wiktionary!
	agenticAfter := bob.mustOK(bob.do("POST", path, map[string]any{"text": "agentic"})).json()
	if agenticAfter["found"] != true || agenticAfter["credit"] != lookup.CreditWiktionary {
		t.Fatalf("ECDICT miss -> Wiktionary hit = %v", agenticAfter)
	}
}

func TestWiktionaryAdminDownloadProgressUploadValidationAndRestart(t *testing.T) {
	t.Parallel()
	jsonl, err := os.ReadFile("../dict/testdata/wiktionary.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	half, release := len(jsonl)/2, make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(len(jsonl)))
		_, _ = w.Write(jsonl[:half])
		w.(http.Flusher).Flush()
		<-release
		_, _ = w.Write(jsonl[half:])
	}))
	t.Cleanup(ts.Close)
	var once sync.Once
	let := func() { once.Do(func() { close(release) }) }
	t.Cleanup(let)

	a := aiAppWith(t, newScriptedModel(), false, func(o *server.Options) {
		o.WiktionaryURL = ts.URL + "/wiktionary.jsonl"
		o.MaxWiktionaryUnpackedBytes = 1024
	})
	admin, bob := a.admin(), a.user("bob")

	// Non-admin cannot access admin wiktionary endpoints.
	expectStatus(t, bob.do("GET", "/api/admin/dictionary/wiktionary", nil), http.StatusForbidden)
	expectStatus(t, bob.do("POST", "/api/admin/dictionary/wiktionary/download", nil), http.StatusForbidden)
	expectStatus(t, uploadWiktionary(bob, "wiktionary.jsonl", jsonl), http.StatusForbidden)

	// Invalid uploads rejected before altering state.
	expectError(t, uploadWiktionary(admin, "bad.csv", []byte("word,phonetic\nhi,h\n")), http.StatusBadRequest, "bad_dictionary")
	if st := admin.mustOK(admin.do("GET", "/api/admin/dictionary/wiktionary", nil)).json(); st["state"] != "none" {
		t.Fatalf("bad upload modified state: %v", st)
	}

	// Gzip bomb exceeding MaxWiktionaryUnpackedBytes is rejected with 413 dictionary_too_large.
	var gzBomb bytes.Buffer
	zw := gzip.NewWriter(&gzBomb)
	_, _ = zw.Write([]byte(`{"word":"big","lang_code":"en","pos":"noun","senses":[{"glosses":["` + strings.Repeat("a", 2048) + `"]}]}` + "\n"))
	_ = zw.Close()
	expectError(t, uploadWiktionary(admin, "bomb.jsonl.gz", gzBomb.Bytes()), http.StatusRequestEntityTooLarge, "dictionary_too_large")

	// Start download and observe progress at half way, plus 409 busy on second download.
	expectStatus(t, admin.do("POST", "/api/admin/dictionary/wiktionary/download", nil), http.StatusOK)
	expectError(t, admin.do("POST", "/api/admin/dictionary/wiktionary/download", nil), http.StatusConflict, "dictionary_busy")

	deadline := time.Now().Add(10 * time.Second)
	for {
		st := admin.mustOK(admin.do("GET", "/api/admin/dictionary/wiktionary", nil)).json()
		p, _ := st["progress"].(map[string]any)
		if p != nil && p["file"] == "wiktionary.jsonl" && p["done"] == float64(half) {
			if st["state"] != "downloading" || p["phase"] != "download" || p["total"] != float64(len(jsonl)) {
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
	// Wait for download to finish (note MaxWiktionaryUnpackedBytes is 1024 and jsonl is 3.6KB,
	// so background import fails cleanly on unpacked limit — let's verify state becomes "failed" or restart with larger limit!).
	for {
		st := admin.mustOK(admin.do("GET", "/api/admin/dictionary/wiktionary", nil)).json()
		if st["state"] == "failed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("expected unpack limit failure: %v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Restart without tiny unpacked limit and upload valid .jsonl.gz manually.
	// Also verify interrupted download cleanup on restart.
	a.server.Close()
	a = a.restart()
	admin = a.admin()
	if st := admin.mustOK(admin.do("GET", "/api/admin/dictionary/wiktionary", nil)).json(); st["state"] != "failed" {
		t.Fatalf("after restart state = %v, want failed", st)
	}
	gzBytes, err := os.ReadFile("../dict/testdata/wiktionary.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	admin.mustOK(uploadWiktionary(admin, "wiktionary.jsonl.gz", gzBytes))
	awaitWiktionary(t, admin)

	// AI fallback (no translation model / unavailable) falls back to Wiktionary when ECDICT is absent!
	bob = a.as("bob", "bob-password")
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	r := bob.mustOK(bob.do("POST", fmt.Sprintf("/api/papers/%d/lookup", id), map[string]any{"text": "agentic"})).json()
	if f, _ := r["fallback"].(map[string]any); r["found"] != true || r["credit"] != lookup.CreditWiktionary || f["reason"] != "unavailable" {
		t.Fatalf("AI fallback to Wiktionary = %v", r)
	}
}

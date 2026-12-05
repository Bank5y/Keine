package server_test

import (
	"archive/zip"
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

	"github.com/Bank5y/keine/internal/server"
)

// Seams under test:
// - Seam 4: /api/admin/dictionary/wordnet*, /api/papers/{id}/lookup, and
//   server startup ResumeDownloads against real PostgreSQL.
//   Catches: migration 0054 schema issues, SQL lookup/lemmatization across
//   wordnet_forms + dict_lemmas, Layer 1+2 enrichment, standalone WordNet
//   fallback, upload validation/bomb caps, and download state recovery.
//   Misses: live GitHub network downloads and React UI rendering.

func withWordNet(t *testing.T) appOption {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "oewn.zip"):
			http.ServeFile(w, r, "../dict/testdata/wordnet-oewn.zip")
		case strings.HasSuffix(r.URL.Path, "omw.tar.xz"):
			http.ServeFile(w, r, "../dict/testdata/omw-cmn-sample.tar.xz")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ts.Close)
	return func(o *server.Options) {
		o.WordNetURL = ts.URL + "/oewn.zip"
		o.WordNetOMWURL = ts.URL + "/omw.tar.xz"
	}
}

func downloadWordNet(t *testing.T, a *app) {
	t.Helper()
	admin := a.admin()
	expectStatus(t, admin.do("POST", "/api/admin/dictionary/wordnet/download", map[string]any{"omw": true}), http.StatusOK)
	awaitWordNet(t, admin)
}

func awaitWordNet(t *testing.T, admin *client) map[string]any {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for {
		st := admin.mustOK(admin.do("GET", "/api/admin/dictionary/wordnet", nil)).json()
		if st["state"] == "ready" {
			if st["entries"].(float64) < 5 {
				t.Fatalf("wordnet %v", st)
			}
			return st
		}
		if st["state"] == "failed" || time.Now().After(deadline) {
			t.Fatalf("wordnet %v", st)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func uploadWordNetFiles(c *client, oewn []uploadPart, omw *uploadPart) resp {
	c.a.t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, p := range oewn {
		fw, _ := w.CreateFormFile("oewn", p.name)
		_, _ = fw.Write(p.data)
	}
	if omw != nil {
		fw, _ := w.CreateFormFile("omw", omw.name)
		_, _ = fw.Write(omw.data)
	}
	_ = w.Close()
	req, _ := http.NewRequest("POST", c.a.srv.URL+"/api/admin/dictionary/wordnet/upload", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return c.send(req)
}

type uploadPart struct {
	name string
	data []byte
}

// TestWordNetDownloadProgressAndInterruptedRestart (#280).
func TestWordNetDownloadProgressAndInterruptedRestart(t *testing.T) {
	t.Parallel()
	zipBytes, err := os.ReadFile("../dict/testdata/wordnet-oewn.zip")
	if err != nil {
		t.Fatal(err)
	}
	half, release := len(zipBytes)/2, make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "omw.tar.xz") {
			http.ServeFile(w, r, "../dict/testdata/omw-cmn-sample.tar.xz")
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(zipBytes)))
		_, _ = w.Write(zipBytes[:half])
		w.(http.Flusher).Flush()
		<-release
		_, _ = w.Write(zipBytes[half:])
	}))
	t.Cleanup(ts.Close)
	var once sync.Once
	let := func() { once.Do(func() { close(release) }) }
	t.Cleanup(let)

	a := newApp(t, func(o *server.Options) {
		o.WordNetURL = ts.URL + "/oewn.zip"
		o.WordNetOMWURL = ts.URL + "/omw.tar.xz"
	})
	admin, bob := a.admin(), a.user("bob")
	expectStatus(t, bob.do("GET", "/api/admin/dictionary/wordnet", nil), http.StatusForbidden)

	expectStatus(t, admin.do("POST", "/api/admin/dictionary/wordnet/download", nil), http.StatusOK)
	deadline := time.Now().Add(10 * time.Second)
	for {
		st := admin.mustOK(admin.do("GET", "/api/admin/dictionary/wordnet", nil)).json()
		p, _ := st["progress"].(map[string]any)
		if p != nil && p["phase"] == "download" && p["done"] == float64(half) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no progress: %v", st)
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Simulate server restart while downloading: ResumeDownloads flips state to failed.
	a = a.restart(withWordNet(t))
	admin = a.admin()
	st := admin.mustOK(admin.do("GET", "/api/admin/dictionary/wordnet", nil)).json()
	if st["state"] != "failed" || st["error"] == "" {
		t.Fatalf("after restart while downloading: %v", st)
	}
	let()

	// Redownload succeeds cleanly.
	downloadWordNet(t, a)
	st = admin.mustOK(admin.do("GET", "/api/admin/dictionary/wordnet", nil)).json()
	if st["hasOmw"] != true || st["relations"].(float64) < 5 {
		t.Fatalf("ready wordnet state: %v", st)
	}
}

// TestWordNetLayeredAndStandaloneLookup (#280):
// - Layer 1 (ECDICT) hit enriches relations for gave -> give and Paris -> city.
// - Layer 1 miss (took -> take, bestowed -> bestow) returns WordNet standalone with OMW Chinese.
// - Without ECDICT, gave still resolves via wordnet_forms to give with senses & relations.
// - dict_lemmas also resolves inflected words missing from wordnet_forms.
func TestWordNetLayeredAndStandaloneLookup(t *testing.T) {
	t.Parallel()
	a := newApp(t, withDictionary(t), withWordNet(t))
	bob := a.user("bob")
	setLookupMode(t, bob, "dict")
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	path := fmt.Sprintf("/api/papers/%d/lookup", id)

	// 1. WordNet only (ECDICT not downloaded yet): "gave" resolves via wordnet_forms -> "give".
	downloadWordNet(t, a)
	gaveOnly := bob.mustOK(bob.do("POST", path, map[string]any{"text": "Gave"})).json()
	if gaveOnly["found"] != true || gaveOnly["dictionary"] != true || gaveOnly["source"] != "dict" {
		t.Fatalf("wordnet only gave: %v", gaveOnly)
	}
	if gaveOnly["lemma"] != "give" || gaveOnly["credit"] != "WordNet（CC BY 4.0）· OMW" {
		t.Fatalf("wordnet only lemma/credit: %v", gaveOnly)
	}
	if len(gaveOnly["senses"].([]any)) == 0 {
		t.Fatalf("wordnet only missing senses: %v", gaveOnly)
	}
	if !hasRelation(gaveOnly, "synonym", "grant") || !hasRelation(gaveOnly, "antonym", "take") || !hasRelation(gaveOnly, "hypernym", "transfer") || !hasRelation(gaveOnly, "hyponym", "donate") {
		t.Fatalf("wordnet only relations incomplete: %v", gaveOnly["relations"])
	}
	if miss := bob.mustOK(bob.do("POST", path, map[string]any{"text": "zzzzmissing"})).json(); miss["found"] != false || miss["dictionary"] != true {
		t.Fatalf("miss when wordnet ready: %v", miss)
	}

	// 2. Now download ECDICT too: Layer 1 hit ("gave") gets enriched with Layer 2 relations.
	downloadDictionary(t, a)
	gaveLayered := bob.mustOK(bob.do("POST", path, map[string]any{"text": "gave"})).json()
	if gaveLayered["lemma"] != "give" || gaveLayered["credit"] != "ECDICT（MIT）· WordNet（CC BY 4.0）" {
		t.Fatalf("layered gave: %v", gaveLayered)
	}
	if !hasRelation(gaveLayered, "synonym", "grant") || !hasRelation(gaveLayered, "antonym", "take") || !hasRelation(gaveLayered, "hypernym", "transfer") || !hasRelation(gaveLayered, "hyponym", "donate") {
		t.Fatalf("layered relations incomplete: %v", gaveLayered["relations"])
	}

	// Proper noun with instance_hypernym in OEWN: Paris (in ECDICT) gets hypernym city.
	paris := bob.mustOK(bob.do("POST", path, map[string]any{"text": "Paris"})).json()
	if !hasRelation(paris, "hypernym", "city") || paris["credit"] != "ECDICT（MIT）· WordNet（CC BY 4.0）" {
		t.Fatalf("layered Paris: %v", paris)
	}

	// 3. Layer 1 miss when ECDICT is ready ("took" not in ecdict.csv): falls through to WordNet standalone.
	took := bob.mustOK(bob.do("POST", path, map[string]any{"text": "took"})).json()
	if took["found"] != true || took["lemma"] != "take" || took["credit"] != "WordNet（CC BY 4.0）· OMW" {
		t.Fatalf("layer1 miss took: %v", took)
	}
	if !hasRelation(took, "antonym", "give") || !hasRelation(took, "hyponym", "retrieve") {
		t.Fatalf("took relations: %v", took["relations"])
	}

	// 4. Form only in dict_lemmas (not in wordnet_forms): "bestowxx" -> "bestow" works too!
	csvBytes, _ := os.ReadFile("../dict/testdata/ecdict.csv")
	lemmaBytes := []byte("bestow/100 -> bestowxx\n")
	a.admin().mustOK(uploadDictionary(a.admin(), map[string][]byte{"entries": csvBytes, "lemmas": lemmaBytes}))
	awaitDictionary(t, a.admin())
	viaDictLemmas := bob.mustOK(bob.do("POST", path, map[string]any{"text": "bestowxx"})).json()
	if viaDictLemmas["found"] != true || viaDictLemmas["lemma"] != "bestow" || !hasRelation(viaDictLemmas, "synonym", "give") {
		t.Fatalf("dict_lemmas fallback to wordnet: %v", viaDictLemmas)
	}
}

// TestWordNetManualUploadAndAIFallback (#280).
func TestWordNetManualUploadAndAIFallback(t *testing.T) {
	t.Parallel()
	m := newScriptedModel(unavailable())
	a := aiAppWith(t, m, false, withDictionary(t))
	downloadDictionary(t, a)
	admin, bob := a.admin(), a.user("bob")

	oewnZip, _ := os.ReadFile("../dict/testdata/wordnet-oewn.zip")
	omwXML, _ := os.ReadFile("../dict/testdata/omw-cmn-sample.xml")

	// Reject non-admin, missing OEWN, bad OEWN, bad OMW, and malformed zip.
	expectStatus(t, uploadWordNetFiles(bob, []uploadPart{{name: "oewn.zip", data: oewnZip}}, nil), http.StatusForbidden)
	expectError(t, uploadWordNetFiles(admin, nil, &uploadPart{name: "omw.xml", data: omwXML}), http.StatusBadRequest, "bad_wordnet")
	expectError(t, uploadWordNetFiles(admin, []uploadPart{{name: "bad.json", data: []byte(`{"x":1}`)}}, nil), http.StatusBadRequest, "bad_wordnet")
	expectError(t, uploadWordNetFiles(admin, []uploadPart{{name: "oewn.zip", data: oewnZip}}, &uploadPart{name: "bad.xml", data: []byte("<bad/>")}), http.StatusBadRequest, "bad_omw")
	if st := admin.mustOK(admin.do("GET", "/api/admin/dictionary/wordnet", nil)).json(); st["state"] != "none" {
		t.Fatalf("refused upload changed state: %v", st)
	}

	// Upload OEWN zip + OMW plain XML.
	admin.mustOK(uploadWordNetFiles(admin, []uploadPart{{name: "oewn.zip", data: oewnZip}}, &uploadPart{name: "omw.xml", data: omwXML}))
	awaitWordNet(t, admin)

	// AI fallback also receives Layer 1 + Layer 2 enrichment.
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	r := bob.mustOK(bob.do("POST", fmt.Sprintf("/api/papers/%d/lookup", id), map[string]any{"text": "gave"})).json()
	if f, _ := r["fallback"].(map[string]any); f["reason"] != "error" || r["credit"] != "ECDICT（MIT）· WordNet（CC BY 4.0）" {
		t.Fatalf("AI fallback layered: %v", r)
	}
	if !hasRelation(r, "synonym", "grant") {
		t.Fatalf("AI fallback missing WordNet relations: %v", r)
	}
}

// TestWordNetDownloadWithoutOMWUsesEnglishCredit (#280).
func TestWordNetDownloadWithoutOMWUsesEnglishCredit(t *testing.T) {
	t.Parallel()
	a := newApp(t, withWordNet(t))
	admin, bob := a.admin(), a.user("bob")
	setLookupMode(t, bob, "dict")
	expectStatus(t, admin.do("POST", "/api/admin/dictionary/wordnet/download", map[string]any{"omw": false}), http.StatusOK)
	st := awaitWordNet(t, admin)
	if st["hasOmw"] != false {
		t.Fatalf("expected hasOmw false: %v", st)
	}
	id := int(addPaper(t, bob, "hep-th/9711200")["id"].(float64))
	gave := bob.mustOK(bob.do("POST", fmt.Sprintf("/api/papers/%d/lookup", id), map[string]any{"text": "gave"})).json()
	if gave["found"] != true || gave["credit"] != "WordNet（CC BY 4.0）" {
		t.Fatalf("wordnet without OMW credit: %v", gave)
	}
}

func TestWordNetUploadMayNotUnpackPastLimit(t *testing.T) {
	t.Parallel()
	a := newApp(t, func(o *server.Options) { o.MaxDictionaryUploadBytes = 1024 })
	admin := a.admin()

	var bomb bytes.Buffer
	zw := zip.NewWriter(&bomb)
	fw, _ := zw.Create("entries-x.json")
	_, _ = fw.Write(bytes.Repeat([]byte(" "), 8192))
	_ = zw.Close()

	expectError(t, uploadWordNetFiles(admin, []uploadPart{{name: "bomb.zip", data: bomb.Bytes()}}, nil), http.StatusRequestEntityTooLarge, "wordnet_too_large")
}

func hasRelation(r map[string]any, relType, word string) bool {
	rels, _ := r["relations"].([]any)
	for _, raw := range rels {
		m, _ := raw.(map[string]any)
		if m["type"] != relType {
			continue
		}
		words, _ := m["words"].([]any)
		for _, w := range words {
			if w == word {
				return true
			}
		}
	}
	return false
}

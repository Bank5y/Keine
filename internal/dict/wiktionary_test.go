package dict

import (
	"bytes"
	"compress/gzip"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Seam under test (Slice 1): CheckWiktionary and ReadWiktionary over .jsonl and .jsonl.gz streams.
// Catches: lang_code == "en" filtering, gzip magic-byte detection, unpacked-size bomb limit,
// UK/US IPA normalization, form pruning (obsolete/alternative/archaic/table-tags), glosses,
// zh/cmn Mandarin translation filtering (Dungan/dialects) & Trad/Simp handling, English-only entries.
// Misses: PostgreSQL ingestion, multi-row DB query merging, and HTTP layering (tested in Slices 2-3).

func TestCheckWiktionaryAcceptsJSONLAndGzipAndRejectsInvalid(t *testing.T) {
	for _, path := range []string{"testdata/wiktionary.jsonl", "testdata/wiktionary.jsonl.gz"} {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		err = CheckWiktionary(f, 0)
		f.Close()
		if err != nil {
			t.Fatalf("CheckWiktionary(%s) = %v, want nil", path, err)
		}
	}

	for name, in := range map[string]string{
		"empty":     "",
		"csv":       "word,phonetic,translation,exchange,tag\ngive,giv,n. 给,,\n",
		"html":      "<!doctype html><html><body>error</body></html>",
		"badjson":   "{not json\n",
		"no_word":   `{"lang_code":"en","pos":"noun"}` + "\n",
		"jsonarray": `[{"word":"give"}]` + "\n",
	} {
		if err := CheckWiktionary(strings.NewReader(in), 0); !errors.Is(err, ErrNotWiktionary) {
			t.Errorf("%s: got %v, want ErrNotWiktionary", name, err)
		}
	}

	// Gzip bomb exceeding unpacked limit is caught.
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write([]byte(`{"word":"big","lang_code":"en","pos":"noun","senses":[{"glosses":["` + strings.Repeat("a", 2048) + `"]}]}` + "\n"))
	_ = zw.Close()
	if err := CheckWiktionary(bytes.NewReader(gz.Bytes()), 1024); !errors.Is(err, ErrWiktionaryTooLarge) {
		t.Errorf("bomb: got %v, want ErrWiktionaryTooLarge", err)
	}
}

func TestReadWiktionaryPrunesAndFiltersBothFormats(t *testing.T) {
	readAll := func(path string) []WiktionaryRecord {
		t.Helper()
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var got []WiktionaryRecord
		if err := ReadWiktionary(f, 0, func(rec WiktionaryRecord) error {
			got = append(got, rec)
			return nil
		}); err != nil {
			t.Fatalf("ReadWiktionary(%s): %v", path, err)
		}
		return got
	}

	plain := readAll("testdata/wiktionary.jsonl")
	gz := readAll("testdata/wiktionary.jsonl.gz")
	if !reflect.DeepEqual(plain, gz) {
		t.Fatalf("jsonl and jsonl.gz differ:\nplain=%+v\ngz=%+v", plain, gz)
	}

	byKey := map[string]WiktionaryRecord{}
	for _, r := range plain {
		if r.Word == "bonjour" {
			t.Fatalf("non-en entry was not filtered: %+v", r)
		}
		byKey[r.Word+":"+r.POS] = r
	}

	// 1. give (verb): UK/US IPA without slashes, pruned forms (no archaic/obsolete/alternative/table-tags),
	//    sub-sense glosses, Mandarin Simplified Chinese only (no Dungan/Cantonese/Hokkien/Wu/Hakka).
	giveV, ok := byKey["give:v."]
	if !ok {
		t.Fatalf("missing give:v. in %+v", byKey)
	}
	wantPhon := []Phonetic{{Region: "uk", Symbol: "ɡɪv"}, {Region: "us", Symbol: "ɡɪv"}}
	if !reflect.DeepEqual(giveV.Phonetics, wantPhon) {
		t.Errorf("give phonetics = %+v, want %+v", giveV.Phonetics, wantPhon)
	}
	wantForms := []WiktionaryForm{
		{Label: "过去式", Words: []string{"gave"}},
		{Label: "过去分词", Words: []string{"given"}},
		{Label: "现在分词", Words: []string{"giving"}},
		{Label: "第三人称单数", Words: []string{"gives"}},
	}
	if !reflect.DeepEqual(giveV.Forms, wantForms) {
		t.Errorf("give forms = %+v, want %+v", giveV.Forms, wantForms)
	}
	wantGlosses := []string{
		"To move, shift, provide something abstract or concrete to someone or something.",
		"To make a gift of.",
	}
	if !reflect.DeepEqual(giveV.Glosses, wantGlosses) {
		t.Errorf("give glosses = %+v, want %+v", giveV.Glosses, wantGlosses)
	}
	wantTr := []string{"给", "给予"}
	if !reflect.DeepEqual(giveV.Translations, wantTr) {
		t.Errorf("give translations = %+v, want %+v", giveV.Translations, wantTr)
	}
	if giveV.FormOnly {
		t.Errorf("give:v. should not be FormOnly")
	}

	// 2. give (noun): separate POS record preserved with its own translation & plural form.
	giveN, ok := byKey["give:n."]
	if !ok {
		t.Fatalf("missing give:n.")
	}
	if !reflect.DeepEqual(giveN.Translations, []string{"弹性"}) {
		t.Errorf("give:n. translations = %+v", giveN.Translations)
	}

	// 3. gave (verb): form-only entry keeps form_of target "give".
	gaveV, ok := byKey["gave:v."]
	if !ok || !gaveV.FormOnly || !reflect.DeepEqual(gaveV.FormOfLemmas, []string{"give"}) {
		t.Errorf("gave:v. = %+v, want FormOnly with FormOfLemmas=[give]", gaveV)
	}

	// 4. agentic (adj): English-only entry (no Chinese translations) is kept.
	agentic, ok := byKey["agentic:adj."]
	if !ok {
		t.Fatalf("missing English-only entry agentic")
	}
	if len(agentic.Translations) != 0 || !reflect.DeepEqual(agentic.Glosses, []string{"Relating to or exhibiting agency."}) {
		t.Errorf("agentic = %+v", agentic)
	}
	if !reflect.DeepEqual(agentic.Phonetics, []Phonetic{{Symbol: "eɪˈdʒɛntɪk"}}) {
		t.Errorf("agentic phonetics = %+v", agentic.Phonetics)
	}

	// 5. tokenization (noun): sense-level translations extracted with Trad/Simp resolved.
	tok, ok := byKey["tokenization:n."]
	if !ok || !reflect.DeepEqual(tok.Translations, []string{"标记化"}) {
		t.Errorf("tokenization = %+v", tok)
	}

	// 6. ReadWiktionary enforces unpacked size cap on gzipped streams.
	var gzBomb bytes.Buffer
	zw := gzip.NewWriter(&gzBomb)
	for range 20 {
		_, _ = zw.Write([]byte(`{"word":"pad","lang_code":"en","pos":"noun","senses":[{"glosses":["` + strings.Repeat("x", 200) + `"]}]}` + "\n"))
	}
	_ = zw.Close()
	if err := ReadWiktionary(bytes.NewReader(gzBomb.Bytes()), 1024, func(WiktionaryRecord) error { return nil }); !errors.Is(err, ErrWiktionaryTooLarge) {
		t.Errorf("ReadWiktionary bomb: got %v, want ErrWiktionaryTooLarge", err)
	}
}

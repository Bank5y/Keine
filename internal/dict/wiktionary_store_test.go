package dict_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Bank5y/keine/internal/db"
	"github.com/Bank5y/keine/internal/dict"
	"github.com/Bank5y/keine/internal/testutil"
)

// Seam under test (Slice 2): dict.Store Wiktionary lifecycle and lookup against real PostgreSQL.
// Catches: 0053_wiktionary.sql schema/indexes, ECDICT/Wiktionary isolation, ResumeDownloads,
// multi-POS merging, duplicate form handling, wiktionary_forms + dict_lemmas fallback,
// form-only vs own-entry (reasoning) lemma handling, English-only & phrase lookup, bomb guard.
// Misses: lookup.FromWiktionary result conversion and server HTTP layering (tested in Slice 3).

func TestStoreWiktionaryLifecycleIsolationAndLookup(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool, err := db.Open(ctx, testutil.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := dict.NewStore(pool)

	// 1. Initial state is "none", not ready.
	st, err := store.WiktionaryState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "none" || st.Entries != 0 || store.WiktionaryReady(ctx) {
		t.Fatalf("initial wiktionary state = %+v, ready=%v", st, store.WiktionaryReady(ctx))
	}

	// 2. BeginWiktionary marks downloading and rejects concurrent BeginWiktionary;
	//    ResumeDownloads resets both ECDICT and Wiktionary interrupted downloads.
	if err := store.Begin(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.BeginWiktionary(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.BeginWiktionary(ctx); !errors.Is(err, dict.ErrBusy) {
		t.Fatalf("concurrent BeginWiktionary = %v, want ErrBusy", err)
	}
	if err := store.ResumeDownloads(ctx); err != nil {
		t.Fatal(err)
	}
	ecSt, err := store.State(ctx)
	if err != nil {
		t.Fatal(err)
	}
	wkSt, err := store.WiktionaryState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ecSt.State != "failed" || wkSt.State != "failed" || !strings.Contains(wkSt.Error, "重启") {
		t.Fatalf("after ResumeDownloads: ecdict=%+v wikt=%+v", ecSt, wkSt)
	}

	// 3. Import ECDICT first so we verify ImportWiktionary does NOT truncate ECDICT.
	ecCSV, err := os.Open("testdata/ecdict.csv")
	if err != nil {
		t.Fatal(err)
	}
	defer ecCSV.Close()
	ecLemmas, err := os.Open("testdata/lemma.en.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer ecLemmas.Close()
	if err := store.Import(ctx, ecCSV, ecLemmas); err != nil {
		t.Fatal(err)
	}

	// 4. Import Wiktionary (.jsonl.gz) with progress tracking.
	gzFile, err := os.Open("testdata/wiktionary.jsonl.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer gzFile.Close()
	fi, _ := gzFile.Stat()
	if err := store.BeginWiktionary(ctx); err != nil {
		t.Fatal(err)
	}
	if err := store.ImportWiktionary(ctx, store.TrackWiktionary("import", "wiktionary.jsonl.gz", fi.Size(), gzFile), 0); err != nil {
		t.Fatal(err)
	}

	// ECDICT must still be intact and ready!
	if !store.Ready(ctx) || !store.WiktionaryReady(ctx) {
		t.Fatalf("ready ecdict=%v wikt=%v", store.Ready(ctx), store.WiktionaryReady(ctx))
	}
	if ecEntry, ok, err := store.Look(ctx, "give"); err != nil || !ok || ecEntry.Headword != "give" {
		t.Fatalf("ECDICT after Wiktionary import: entry=%+v ok=%v err=%v", ecEntry, ok, err)
	}

	wkSt, err = store.WiktionaryState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if wkSt.State != "ready" || wkSt.Entries < 8 || wkSt.Progress != nil {
		t.Fatalf("ready wiktionary state = %+v", wkSt)
	}

	// 5. Multi-POS merging on "give": verb + noun merged, UK/US phonetics deduplicated, forms pruned.
	give, ok, err := store.LookWiktionary(ctx, "Give")
	if err != nil || !ok {
		t.Fatalf("LookWiktionary(Give): ok=%v err=%v", ok, err)
	}
	if give.Kind != dict.Word || give.Headword != "Give" || give.Lemma != "" {
		t.Errorf("give header = %+v", give)
	}
	if len(give.Senses) != 2 || give.Senses[0].POS != "v." || give.Senses[1].POS != "n." {
		t.Errorf("give senses = %+v", give.Senses)
	}
	if !reflect.DeepEqual(give.Senses[0].Translations, []string{"给", "给予"}) {
		t.Errorf("give verb translations = %+v", give.Senses[0].Translations)
	}
	if !reflect.DeepEqual(give.Senses[1].Translations, []string{"弹性"}) {
		t.Errorf("give noun translations = %+v", give.Senses[1].Translations)
	}
	if len(give.Phonetics) != 2 {
		t.Errorf("give phonetics = %+v", give.Phonetics)
	}

	// 6. Form-only entry "gave" resolves to "give" with Lemma "give".
	gave, ok, err := store.LookWiktionary(ctx, "Gave,")
	if err != nil || !ok {
		t.Fatalf("LookWiktionary(Gave,): ok=%v err=%v", ok, err)
	}
	if gave.Headword != "Gave" || gave.Lemma != "give" || len(gave.Senses) != 2 {
		t.Errorf("gave = %+v", gave)
	}

	// 7. Form not having its own entry ("tokenizations") resolves via wiktionary_forms to "tokenization".
	toks, ok, err := store.LookWiktionary(ctx, "tokenizations")
	if err != nil || !ok {
		t.Fatalf("LookWiktionary(tokenizations): ok=%v err=%v", ok, err)
	}
	if toks.Headword != "tokenizations" || toks.Lemma != "tokenization" || !reflect.DeepEqual(toks.Senses[0].Translations, []string{"标记化"}) {
		t.Errorf("tokenizations = %+v", toks)
	}

	// 8. Word with its own entry ("reasoning") keeps its own sense AND names its lemma ("reason").
	reasoning, ok, err := store.LookWiktionary(ctx, "reasoning")
	if err != nil || !ok {
		t.Fatalf("LookWiktionary(reasoning): ok=%v err=%v", ok, err)
	}
	if reasoning.Lemma != "reason" || reasoning.Senses[0].Glosses[0] != "The deduction of inferences or interpretations from premises." {
		t.Errorf("reasoning = %+v", reasoning)
	}

	// 9. English-only entry ("agentic") is found and returns English glosses.
	agentic, ok, err := store.LookWiktionary(ctx, "agentic")
	if err != nil || !ok {
		t.Fatalf("LookWiktionary(agentic): ok=%v err=%v", ok, err)
	}
	if len(agentic.Senses) != 1 || len(agentic.Senses[0].Translations) != 0 || agentic.Senses[0].Glosses[0] != "Relating to or exhibiting agency." {
		t.Errorf("agentic = %+v", agentic)
	}

	// 10. Phrase lookup ("foundation model").
	fm, ok, err := store.LookWiktionary(ctx, "Foundation model")
	if err != nil || !ok {
		t.Fatalf("LookWiktionary(Foundation model): ok=%v err=%v", ok, err)
	}
	if fm.Kind != dict.Phrase || fm.Headword != "foundation model" || !reflect.DeepEqual(fm.Senses[0].Translations, []string{"基础模型"}) {
		t.Errorf("foundation model = %+v", fm)
	}

	// 11. Non-"en" entry ("bonjour") was filtered out.
	if _, ok, err := store.LookWiktionary(ctx, "bonjour"); err != nil || ok {
		t.Errorf("bonjour should not exist: ok=%v err=%v", ok, err)
	}
}

func TestStoreWiktionaryWithoutECDICTAndWithDictLemmasFallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool, err := db.Open(ctx, testutil.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := dict.NewStore(pool)

	// Import ONLY Wiktionary (no ECDICT at all).
	f, err := os.Open("testdata/wiktionary.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := store.ImportWiktionary(ctx, f, 0); err != nil {
		t.Fatal(err)
	}
	if store.Ready(ctx) {
		t.Fatalf("ECDICT should still not be ready")
	}
	if !store.WiktionaryReady(ctx) {
		t.Fatalf("Wiktionary should be ready")
	}

	// Wiktionary's own forms table resolves "tokenizations" -> "tokenization" without ECDICT.
	toks, ok, err := store.LookWiktionary(ctx, "tokenizations")
	if err != nil || !ok || toks.Lemma != "tokenization" {
		t.Fatalf("without ECDICT tokenizations = %+v ok=%v err=%v", toks, ok, err)
	}

	// When ECDICT lemmas list is present, dict_lemmas resolves a form that Wiktionary's forms omitted.
	// Insert a dict_lemmas mapping reranked -> rerank via ECDICT Import.
	ecCSV := strings.NewReader("word,phonetic,definition,translation,pos,collins,oxford,tag,bnc,frq,exchange,detail,audio\n")
	ecLemmas := strings.NewReader("rerank/10 -> reranked\n")
	if err := store.Import(ctx, ecCSV, ecLemmas); err != nil {
		t.Fatal(err)
	}
	reranked, ok, err := store.LookWiktionary(ctx, "reranked")
	if err != nil || !ok || reranked.Lemma != "rerank" || !reflect.DeepEqual(reranked.Senses[0].Translations, []string{"重排"}) {
		t.Fatalf("dict_lemmas fallback reranked = %+v ok=%v err=%v", reranked, ok, err)
	}

	// Bomb upload during ImportWiktionary fails with ErrWiktionaryTooLarge without clobbering existing Wiktionary.
	var gzBomb bytes.Buffer
	zw := gzip.NewWriter(&gzBomb)
	for range 20 {
		_, _ = zw.Write([]byte(`{"word":"pad","lang_code":"en","pos":"noun","senses":[{"glosses":["` + strings.Repeat("x", 200) + `"]}]}` + "\n"))
	}
	_ = zw.Close()
	if err := store.ImportWiktionary(ctx, bytes.NewReader(gzBomb.Bytes()), 1024); !errors.Is(err, dict.ErrWiktionaryTooLarge) {
		t.Fatalf("bomb ImportWiktionary = %v, want ErrWiktionaryTooLarge", err)
	}
	if reranked2, ok, err := store.LookWiktionary(ctx, "reranked"); err != nil || !ok || reranked2.Lemma != "rerank" {
		t.Fatalf("failed import modified existing entries: %+v ok=%v err=%v", reranked2, ok, err)
	}
}

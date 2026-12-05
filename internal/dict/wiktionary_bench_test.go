package dict_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/Bank5y/keine/internal/db"
	"github.com/Bank5y/keine/internal/dict"
	"github.com/Bank5y/keine/internal/testutil"
)

// makeSyntheticWiktionaryGzip generates n English Wiktionary entries (plus 25%
// non-English lines to exercise filtering) as a realistic .jsonl.gz payload.
func makeSyntheticWiktionaryGzip(n int) (gzBytes []byte, rawBytes int) {
	var raw bytes.Buffer
	for i := range n {
		word := fmt.Sprintf("term%05d", i)
		pos := "noun"
		if i%3 == 0 {
			pos = "verb"
		}
		if i%2 == 0 {
			fmt.Fprintf(&raw,
				`{"word":%q,"lang_code":"en","pos":%q,"sounds":[{"ipa":"/tɜːm%d/","tags":["UK"]},{"ipa":"/tɜrm%d/","tags":["US"]}],"forms":[{"form":"%ss","tags":["plural"]},{"form":"%sed","tags":["past"]},{"form":"%s-tbl","tags":["table-tags"]}],"senses":[{"glosses":["First technical definition of %s in academic text."]},{"glosses":["Second contextual meaning of %s."]}],"translations":[{"lang":"Chinese","code":"cmn","word":"術語%d /术语%d","tags":["Mandarin"]},{"lang":"Chinese","code":"zh","word":"гэй","tags":["Dungan"]}]}`+"\n",
				word, pos, i, i, word, word, word, word, word, i, i)
		} else {
			fmt.Fprintf(&raw,
				`{"word":%q,"lang_code":"en","pos":%q,"sounds":[{"ipa":"/tɜːm%d/"}],"senses":[{"glosses":["English-only specialized definition of %s."]}]}`+"\n",
				word, pos, i, word)
		}
		if i%4 == 0 {
			fmt.Fprintf(&raw, `{"word":"mot%05d","lang_code":"fr","pos":"noun","senses":[{"glosses":["non-en"]}]}`+"\n", i)
		}
	}
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	_, _ = zw.Write(raw.Bytes())
	_ = zw.Close()
	return gz.Bytes(), raw.Len()
}

// TestWiktionaryImportMetrics measures import duration and PostgreSQL storage
// footprint for 1,000 English Wiktionary entries from .jsonl.gz.
//
// Measured baseline (AMD Ryzen 7 7840H, postgres:17-alpine):
//   - Sample (1,000 English entries + 250 skipped non-English lines):
//     raw=388,225 B, gz=21,544 B, import=36 ms,
//     wiktionary_entries=491,520 B, wiktionary_forms=139,264 B,
//     total=630,784 B (630.8 B/entry); prune-stream CPU ~5.65 ms / 1,000 entries.
//   - Extrapolated full English dump (~1.4M-1.5M English entries):
//     ~883-946 MB PostgreSQL footprint (tables + indexes) and ~50-60 s COPY import
//     (plus gzip decompression time when streaming raw-wiktextract-data.jsonl.gz).
func TestWiktionaryImportMetrics(t *testing.T) {
	t.Parallel()
	const sampleEntries = 1000
	gz, rawLen := makeSyntheticWiktionaryGzip(sampleEntries)

	ctx := context.Background()
	pool, err := db.Open(ctx, testutil.NewDatabase(t))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	store := dict.NewStore(pool)

	start := time.Now()
	if err := store.ImportWiktionary(ctx, bytes.NewReader(gz), 0); err != nil {
		t.Fatal(err)
	}
	elapsed := time.Since(start)

	var entriesRows, formsRows int64
	var entriesBytes, formsBytes int64
	if err := pool.QueryRow(ctx, "SELECT count(*), pg_total_relation_size('wiktionary_entries') FROM wiktionary_entries").Scan(&entriesRows, &entriesBytes); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*), pg_total_relation_size('wiktionary_forms') FROM wiktionary_forms").Scan(&formsRows, &formsBytes); err != nil {
		t.Fatal(err)
	}
	if entriesRows != sampleEntries {
		t.Fatalf("got %d entries, want %d", entriesRows, sampleEntries)
	}
	totalBytes := entriesBytes + formsBytes
	t.Logf(
		"Wiktionary 1k sample: raw=%d B, gz=%d B, import=%s, entries_rows=%d (%d B), forms_rows=%d (%d B), total=%d B (%.1f B/entry)",
		rawLen, len(gz), elapsed.Round(time.Millisecond), entriesRows, entriesBytes, formsRows, formsBytes, totalBytes, float64(totalBytes)/float64(entriesRows),
	)
}

func BenchmarkWiktionaryPruneStream1000(b *testing.B) {
	gz, _ := makeSyntheticWiktionaryGzip(1000)
	b.ResetTimer()
	for range b.N {
		var count int
		if err := dict.ReadWiktionary(bytes.NewReader(gz), 0, func(dict.WiktionaryRecord) error {
			count++
			return nil
		}); err != nil {
			b.Fatal(err)
		}
		if count != 1000 {
			b.Fatalf("count = %d", count)
		}
	}
}

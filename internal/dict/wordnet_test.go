package dict

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/ulikunitz/xz"
)

// Seams under test:
// - Seam 1: ParseWordNet / ParseOMW in internal/dict (pure parsing, relation
//   derivation, ILI alignment, form indexing, and archive size-cap validation).
//   Catches: OEWN JSON + OMW XML parsing bugs, missing inverted hyponyms or
//   instance_hypernyms, broken ILI joins, and compression-bomb bypasses.
//   Misses: PostgreSQL persistence, SQL ordering, and HTTP multipart handling.

func TestParseWordNetWithOMWDerivesRelationsSensesAndForms(t *testing.T) {
	oewnFile, err := os.Open("testdata/wordnet-oewn.zip")
	if err != nil {
		t.Fatal(err)
	}
	defer oewnFile.Close()
	omwFile, err := os.Open("testdata/omw-cmn-sample.tar.xz")
	if err != nil {
		t.Fatal(err)
	}
	defer omwFile.Close()

	data, err := ParseWordNet(
		[]WordNetInput{{Name: "wordnet-oewn.zip", Reader: oewnFile}},
		&WordNetInput{Name: "omw-cmn-sample.tar.xz", Reader: omwFile},
		MaxWordNetUnpacked,
	)
	if err != nil {
		t.Fatalf("ParseWordNet: %v", err)
	}
	if !data.HasOMW {
		t.Fatalf("expected HasOMW true")
	}

	byWord := map[string]ParsedWordNetEntry{}
	for _, e := range data.Entries {
		byWord[e.Word] = e
	}

	give, ok := byWord["give"]
	if !ok {
		t.Fatalf("missing entry for give")
	}
	if got, want := give.Relations["synonym"], []string{"grant", "bestow", "springiness"}; !reflect.DeepEqual(got, want) {
		t.Errorf("give synonyms = %v, want %v", got, want)
	}
	if got, want := give.Relations["antonym"], []string{"take"}; !reflect.DeepEqual(got, want) {
		t.Errorf("give antonyms = %v, want %v", got, want)
	}
	if got, want := give.Relations["hypernym"], []string{"transfer", "pass"}; !reflect.DeepEqual(got, want) {
		t.Errorf("give hypernyms = %v, want %v", got, want)
	}
	if got, want := give.Relations["hyponym"], []string{"donate", "present"}; !reflect.DeepEqual(got, want) {
		t.Errorf("give hyponyms = %v, want %v", got, want)
	}
	if len(give.Phonetics) != 2 || give.Phonetics[0] != (WordNetPhonetic{Region: "uk", Symbol: "ɡɪv"}) || give.Phonetics[1] != (WordNetPhonetic{Region: "us", Symbol: "ɡɪv"}) {
		t.Errorf("give phonetics = %+v", give.Phonetics)
	}
	if len(give.Senses) != 2 {
		t.Fatalf("give senses = %+v, want 2 senses (v. and n.)", give.Senses)
	}
	if give.Senses[0].POS != "v." || !reflect.DeepEqual(give.Senses[0].Means, []string{"给", "给予", "赐予", "transfer possession of something concrete or abstract to somebody"}) {
		t.Errorf("give verb sense = %+v", give.Senses[0])
	}
	if give.Senses[1].POS != "n." || !reflect.DeepEqual(give.Senses[1].Means, []string{"弹性", "the elasticity of something that can be stretched and returns to its original length"}) {
		t.Errorf("give noun sense = %+v", give.Senses[1])
	}
	if got := data.Forms["gave"]; got != "give" {
		t.Errorf("form gave -> %q, want give", got)
	}
	if got := data.Forms["took"]; got != "take" {
		t.Errorf("form took -> %q, want take", got)
	}

	paris, ok := byWord["Paris"]
	if !ok {
		t.Fatalf("missing entry for Paris")
	}
	if got, want := paris.Relations["hypernym"], []string{"city", "metropolis"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Paris instance_hypernym = %v, want %v", got, want)
	}
	if !paris.HasOMW || len(paris.Senses) == 0 || paris.Senses[0].Means[0] != "巴黎" {
		t.Errorf("Paris senses = %+v", paris.Senses)
	}
}

func TestParseWordNetSupportsTarGzPlainXMLAndCapsArchiveSize(t *testing.T) {
	// Plain XML OMW alongside tar.gz OEWN.
	xmlBytes, err := os.ReadFile("testdata/omw-cmn-sample.xml")
	if err != nil {
		t.Fatal(err)
	}
	tarGz := buildTestTarGz(t, map[string][]byte{
		"entries-b.json": []byte(`{"bright":{"a":{"sense":[{"id":"bright%3:00:00::","synset":"001-a","antonym":["dark%3:00:00::"]}]}}}`),
		"adj.all.json":   []byte(`{"001-a":{"ili":"i1","partOfSpeech":"a","members":["bright","luminous"],"definition":["emitting light"]}}`),
	})

	data, err := ParseWordNet(
		[]WordNetInput{{Name: "oewn.tar.gz", Reader: bytes.NewReader(tarGz)}},
		&WordNetInput{Name: "omw-cmn-sample.xml", Reader: bytes.NewReader(xmlBytes)},
		MaxWordNetUnpacked,
	)
	if err != nil {
		t.Fatalf("tar.gz + xml: %v", err)
	}
	if !data.HasOMW {
		t.Fatalf("expected dataset HasOMW true")
	}
	if len(data.Entries) != 1 || data.Entries[0].Word != "bright" || data.Entries[0].HasOMW {
		t.Fatalf("entries = %+v", data.Entries)
	}
	if got := data.Entries[0].Relations["antonym"]; !reflect.DeepEqual(got, []string{"dark"}) {
		t.Errorf("antonym from sense ID = %v, want [dark]", got)
	}

	// Compression bomb checks: zip, tar.gz, tar.xz must reject unpacked payloads exceeding limit.
	huge := bytes.Repeat([]byte("A"), 8192)
	zipBomb := buildTestZip(t, map[string][]byte{"entries-a.json": huge})
	if _, err := ParseWordNet([]WordNetInput{{Name: "bomb.zip", Reader: bytes.NewReader(zipBomb)}}, nil, 1024); !errors.Is(err, ErrArchiveTooLarge) {
		t.Errorf("zip bomb err = %v, want ErrArchiveTooLarge", err)
	}

	gzBomb := buildTestTarGz(t, map[string][]byte{"entries-a.json": huge})
	if _, err := ParseWordNet([]WordNetInput{{Name: "bomb.tar.gz", Reader: bytes.NewReader(gzBomb)}}, nil, 1024); !errors.Is(err, ErrArchiveTooLarge) {
		t.Errorf("tar.gz bomb err = %v, want ErrArchiveTooLarge", err)
	}

	xzBomb := buildTestTarXz(t, map[string][]byte{"omw-cmn.xml": huge})
	if _, err := ParseOMW(bytes.NewReader(xzBomb), "bomb.tar.xz", 1024); !errors.Is(err, ErrArchiveTooLarge) {
		t.Errorf("tar.xz bomb err = %v, want ErrArchiveTooLarge", err)
	}

	// Invalid inputs return ErrNotWordNet / ErrNotOMW.
	if _, err := ParseWordNet([]WordNetInput{{Name: "bad.json", Reader: strings.NewReader(`{"hello":1}`)}}, nil, 1024); !errors.Is(err, ErrNotWordNet) {
		t.Errorf("invalid OEWN err = %v, want ErrNotWordNet", err)
	}
	if _, err := ParseOMW(strings.NewReader("<not-omw/>"), "bad.xml", 1024); !errors.Is(err, ErrNotOMW) {
		t.Errorf("invalid OMW err = %v, want ErrNotOMW", err)
	}

	// Non-XML metadata files like LICENSE containing "<email>" inside tar.xz must be skipped cleanly.
	omwWithAngleLicense := buildTestTarXz(t, map[string][]byte{
		"omw-cmn/LICENSE":     []byte("Copyright Francis Bond <bond@ieee.org>\n"),
		"omw-cmn/omw-cmn.xml": xmlBytes,
	})
	if m, err := ParseOMW(bytes.NewReader(omwWithAngleLicense), "omw.tar.xz", MaxWordNetUnpacked); err != nil || len(m["i32744"]) == 0 {
		t.Errorf("OMW tar.xz with LICENSE <email>: m=%v err=%v", m, err)
	}
}

func TestParseWordNetCapsRelationWordsAndDeduplicates(t *testing.T) {
	// Build a synset with more than maxRelationWords members + duplicates.
	var members []string
	for i := range 20 {
		members = append(members, `"`+string(rune('a'+i))+`word"`)
	}
	members = append(members, `"aword"`, `"AWORD"`, `"target"`)
	synJSON := `{"001-n":{"ili":"i1","partOfSpeech":"n","members":[` + strings.Join(members, ",") + `],"definition":["test"]}}`
	entJSON := `{"target":{"n":{"sense":[{"id":"target%1:00:00::","synset":"001-n"}]}}}`

	data, err := ParseWordNet(
		[]WordNetInput{
			{Name: "entries-t.json", Reader: strings.NewReader(entJSON)},
			{Name: "noun.test.json", Reader: strings.NewReader(synJSON)},
		},
		nil,
		MaxWordNetUnpacked,
	)
	if err != nil {
		t.Fatalf("ParseWordNet: %v", err)
	}
	if len(data.Entries) != 1 {
		t.Fatalf("entries = %+v", data.Entries)
	}
	syns := data.Entries[0].Relations["synonym"]
	if len(syns) != maxRelationWords {
		t.Errorf("synonyms len = %d (%v), want %d", len(syns), syns, maxRelationWords)
	}
	// Ensure no duplicates or self ("target").
	seen := map[string]bool{}
	for _, w := range syns {
		if strings.EqualFold(w, "target") {
			t.Errorf("self included in synonyms: %v", syns)
		}
		if seen[strings.ToLower(w)] {
			t.Errorf("duplicate %q in synonyms: %v", w, syns)
		}
		seen[strings.ToLower(w)] = true
	}
}

func buildTestZip(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, b := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildTestTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	writeTarFiles(t, gw, files)
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildTestTarXz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	xw, err := xz.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	writeTarFiles(t, xw, files)
	if err := xw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeTarFiles(t *testing.T, dst io.Writer, files map[string][]byte) {
	t.Helper()
	tw := tar.NewWriter(dst)
	for name, b := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: int64(len(b))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(b); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
}

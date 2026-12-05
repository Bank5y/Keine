package dict

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"strings"
	"testing"
)

// Seams under test in archive_test.go:
// - dict.UnpackUpload / dict.ExtractZip / dict.ExtractTarGz:
//   Catches: path resolution (subdirectories, __MACOSX, non-regular entries),
//   missing ecdict.csv, corrupt archives, and zip / tar.gz bomb size caps
//   (both declared header totals and streaming decompressed bytes).
//   Misses: HTTP multipart parsing, status codes, Postgres COPY import, UI.

func buildZip(t *testing.T, entries []struct {
	name string
	body string
	mode fs.FileMode
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{
			Name:   e.name,
			Method: zip.Deflate,
		}
		if e.mode != 0 {
			h.SetMode(e.mode)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if e.mode&fs.ModeDir == 0 && e.body != "" {
			if _, err := io.WriteString(w, e.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func readAndClose(t *testing.T, f *os.File) string {
	t.Helper()
	if f == nil {
		return ""
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestExtractZipFindsNestedECDICTAndSkipsNonRegularAndMacOSX(t *testing.T) {
	csvBytes, err := os.ReadFile("testdata/ecdict.csv")
	if err != nil {
		t.Fatal(err)
	}
	lemmaBytes, err := os.ReadFile("testdata/lemma.en.txt")
	if err != nil {
		t.Fatal(err)
	}

	raw := buildZip(t, []struct {
		name string
		body string
		mode fs.FileMode
	}{
		{name: "__MACOSX/ECDICT-1.0.28/ecdict.csv", body: "junk"},
		{name: "ECDICT-1.0.28/", mode: fs.ModeDir | 0o755},
		{name: "ECDICT-1.0.28/symlink/ecdict.csv", body: "symlink-target", mode: fs.ModeSymlink | 0o777},
		{name: "ECDICT-1.0.28/sub/ecdict.csv", body: "deeper-csv"},
		{name: "ECDICT-1.0.28/ecdict.csv", body: string(csvBytes)},
		{name: "ECDICT-1.0.28/lemma.en.txt", body: string(lemmaBytes)},
	})

	entries, lemmas, err := ExtractZip(bytes.NewReader(raw), int64(len(raw)), MaxArchiveUnpacked)
	if err != nil {
		t.Fatalf("ExtractZip failed: %v", err)
	}
	gotCSV := readAndClose(t, entries)
	gotLemmas := readAndClose(t, lemmas)
	if gotCSV != string(csvBytes) {
		t.Errorf("entries mismatch: got %d bytes, want %d", len(gotCSV), len(csvBytes))
	}
	if gotLemmas != string(lemmaBytes) {
		t.Errorf("lemmas mismatch: got %d bytes, want %d", len(gotLemmas), len(lemmaBytes))
	}
}

func TestExtractZipMissingECDICTCSV(t *testing.T) {
	raw := buildZip(t, []struct {
		name string
		body string
		mode fs.FileMode
	}{
		{name: "ecdict-sqlite-28/ecdict.sqlite", body: "sqlite"},
		{name: "__MACOSX/ecdict.csv", body: "ignored"},
	})

	entries, lemmas, err := ExtractZip(bytes.NewReader(raw), int64(len(raw)), MaxArchiveUnpacked)
	if !errors.Is(err, ErrMissingECDICTCSV) {
		if entries != nil {
			entries.Close()
		}
		if lemmas != nil {
			lemmas.Close()
		}
		t.Fatalf("got err=%v, want ErrMissingECDICTCSV", err)
	}
	if entries != nil || lemmas != nil {
		t.Fatalf("expected nil files on error, got entries=%v lemmas=%v", entries, lemmas)
	}
}

func TestExtractZipWithoutLemmasAndCorruptZip(t *testing.T) {
	csvBytes, err := os.ReadFile("testdata/ecdict.csv")
	if err != nil {
		t.Fatal(err)
	}
	raw := buildZip(t, []struct {
		name string
		body string
		mode fs.FileMode
	}{
		{name: "ecdict.csv", body: string(csvBytes)},
	})

	entries, lemmas, err := ExtractZip(bytes.NewReader(raw), int64(len(raw)), MaxArchiveUnpacked)
	if err != nil {
		t.Fatalf("ExtractZip failed: %v", err)
	}
	if lemmas != nil {
		lemmas.Close()
		t.Fatalf("expected nil lemmas when archive lacks lemma.en.txt")
	}
	if got := readAndClose(t, entries); got != string(csvBytes) {
		t.Errorf("entries mismatch")
	}

	_, _, err = ExtractZip(bytes.NewReader([]byte("not a zip")), 9, MaxArchiveUnpacked)
	if !errors.Is(err, ErrBadArchive) {
		t.Fatalf("corrupt zip err=%v, want ErrBadArchive", err)
	}
}

func TestExtractZipRejectsZipBombs(t *testing.T) {
	t.Run("declared total exceeds limit", func(t *testing.T) {
		raw := buildZip(t, []struct {
			name string
			body string
			mode fs.FileMode
		}{
			{name: "ecdict.csv", body: "word,phonetic,translation,exchange,tag\n"},
			{name: "junk.bin", body: strings.Repeat("a", 2048)},
		})
		entries, lemmas, err := ExtractZip(bytes.NewReader(raw), int64(len(raw)), 1024)
		if !errors.Is(err, ErrArchiveTooLarge) {
			if entries != nil {
				entries.Close()
			}
			if lemmas != nil {
				lemmas.Close()
			}
			t.Fatalf("got err=%v, want ErrArchiveTooLarge", err)
		}
	})

	t.Run("uint64 overflow in declared sizes", func(t *testing.T) {
		r := &zip.Reader{
			File: []*zip.File{
				{FileHeader: zip.FileHeader{UncompressedSize64: math.MaxUint64 - 5}},
				{FileHeader: zip.FileHeader{UncompressedSize64: 10}},
			},
		}
		if zipUnpacksWithin(r, MaxArchiveUnpacked) {
			t.Fatal("expected overflow to be rejected")
		}
	})

	t.Run("forged smaller header size stops before unpacking payload", func(t *testing.T) {
		raw := buildZip(t, []struct {
			name string
			body string
			mode fs.FileMode
		}{
			{name: "ecdict.csv", body: "word,phonetic,translation,exchange,tag\n" + strings.Repeat("a", 8192)},
		})
		// Forge uncompressed size in central dir (PK\x01\x02 + 24) to 10 bytes.
		patched := append([]byte(nil), raw...)
		cdIdx := bytes.Index(patched, []byte("PK\x01\x02"))
		if cdIdx < 0 {
			t.Fatal("central dir not found")
		}
		binary.LittleEndian.PutUint32(patched[cdIdx+24:cdIdx+28], 10)

		entries, lemmas, err := ExtractZip(bytes.NewReader(patched), int64(len(patched)), 1024)
		if !errors.Is(err, ErrBadArchive) {
			if entries != nil {
				entries.Close()
			}
			if lemmas != nil {
				lemmas.Close()
			}
			t.Fatalf("forged zip bomb got err=%v, want ErrBadArchive", err)
		}
	})
}

type tarEntry struct {
	name     string
	body     string
	typeflag byte
	linkname string
}

func buildTarGz(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, e := range entries {
		tf := e.typeflag
		if tf == 0 {
			tf = tar.TypeReg
		}
		hdr := &tar.Header{
			Name:     e.name,
			Typeflag: tf,
			Mode:     0o644,
			Linkname: e.linkname,
		}
		if tf == tar.TypeDir {
			hdr.Mode = 0o755
		}
		if tf == tar.TypeReg || tf == tar.TypeRegA {
			hdr.Size = int64(len(e.body))
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if hdr.Size > 0 {
			if _, err := io.WriteString(tw, e.body); err != nil {
				t.Fatal(err)
			}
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

func TestExtractTarGzFindsNestedECDICTAndSkipsNonRegularAndMacOSX(t *testing.T) {
	csvBytes, err := os.ReadFile("testdata/ecdict.csv")
	if err != nil {
		t.Fatal(err)
	}
	lemmaBytes, err := os.ReadFile("testdata/lemma.en.txt")
	if err != nil {
		t.Fatal(err)
	}

	raw := buildTarGz(t, []tarEntry{
		{name: "__MACOSX/ECDICT-1.0.28/ecdict.csv", body: "junk"},
		{name: "ECDICT-1.0.28/", typeflag: tar.TypeDir},
		{name: "ECDICT-1.0.28/symlink/ecdict.csv", typeflag: tar.TypeSymlink, linkname: "/etc/passwd"},
		{name: "ECDICT-1.0.28/sub/ecdict.csv", body: "deeper-csv"},
		{name: "ECDICT-1.0.28/ecdict.csv", body: string(csvBytes)},
		{name: "ECDICT-1.0.28/lemma.en.txt", body: string(lemmaBytes)},
	})

	entries, lemmas, err := ExtractTarGz(bytes.NewReader(raw), MaxArchiveUnpacked)
	if err != nil {
		t.Fatalf("ExtractTarGz failed: %v", err)
	}
	if got := readAndClose(t, entries); got != string(csvBytes) {
		t.Errorf("entries mismatch: got %d bytes, want %d", len(got), len(csvBytes))
	}
	if got := readAndClose(t, lemmas); got != string(lemmaBytes) {
		t.Errorf("lemmas mismatch: got %d bytes, want %d", len(got), len(lemmaBytes))
	}
}

func TestExtractTarGzMissingECDICTCSVAndCorrupt(t *testing.T) {
	raw := buildTarGz(t, []tarEntry{
		{name: "ecdict-sqlite-28/ecdict.sqlite", body: "sqlite"},
		{name: "__MACOSX/ecdict.csv", body: "ignored"},
		{name: "ECDICT-1.0.28/ecdict.csv", typeflag: tar.TypeSymlink, linkname: "other"},
	})
	entries, lemmas, err := ExtractTarGz(bytes.NewReader(raw), MaxArchiveUnpacked)
	if !errors.Is(err, ErrMissingECDICTCSV) {
		if entries != nil {
			entries.Close()
		}
		if lemmas != nil {
			lemmas.Close()
		}
		t.Fatalf("got err=%v, want ErrMissingECDICTCSV", err)
	}

	_, _, err = ExtractTarGz(bytes.NewReader([]byte("not gzip")), MaxArchiveUnpacked)
	if !errors.Is(err, ErrBadArchive) {
		t.Fatalf("corrupt tar.gz err=%v, want ErrBadArchive", err)
	}
}

func TestExtractTarGzRejectsBombs(t *testing.T) {
	t.Run("trailing junk entry exceeds limit", func(t *testing.T) {
		raw := buildTarGz(t, []tarEntry{
			{name: "ecdict.csv", body: "word,phonetic,translation,exchange,tag\n"},
			{name: "junk.bin", body: strings.Repeat("a", 2048)},
		})
		entries, lemmas, err := ExtractTarGz(bytes.NewReader(raw), 1024)
		if !errors.Is(err, ErrArchiveTooLarge) {
			if entries != nil {
				entries.Close()
			}
			if lemmas != nil {
				lemmas.Close()
			}
			t.Fatalf("got err=%v, want ErrArchiveTooLarge", err)
		}
		if entries != nil || lemmas != nil {
			t.Fatalf("expected nil files on error")
		}
	})

	t.Run("cumulative size across multiple files exceeds limit", func(t *testing.T) {
		raw := buildTarGz(t, []tarEntry{
			{name: "ecdict.csv", body: strings.Repeat("a", 600)},
			{name: "lemma.en.txt", body: strings.Repeat("b", 600)},
		})
		entries, lemmas, err := ExtractTarGz(bytes.NewReader(raw), 1024)
		if !errors.Is(err, ErrArchiveTooLarge) {
			if entries != nil {
				entries.Close()
			}
			if lemmas != nil {
				lemmas.Close()
			}
			t.Fatalf("got err=%v, want ErrArchiveTooLarge", err)
		}
	})

	t.Run("many empty tar headers exceed decompressed stream cap", func(t *testing.T) {
		var list []tarEntry
		for i := range 200 {
			list = append(list, tarEntry{name: "empty-" + string(rune('a'+i%26)) + ".txt", typeflag: tar.TypeDir})
		}
		raw := buildTarGz(t, list)
		entries, lemmas, err := ExtractTarGz(bytes.NewReader(raw), 1024)
		if !errors.Is(err, ErrArchiveTooLarge) {
			if entries != nil {
				entries.Close()
			}
			if lemmas != nil {
				lemmas.Close()
			}
			t.Fatalf("got err=%v, want ErrArchiveTooLarge", err)
		}
	})
}

func TestUnpackUploadDetectsFormatsAndRewindsCSV(t *testing.T) {
	csvBytes, err := os.ReadFile("testdata/ecdict.csv")
	if err != nil {
		t.Fatal(err)
	}
	lemmaBytes, err := os.ReadFile("testdata/lemma.en.txt")
	if err != nil {
		t.Fatal(err)
	}

	writeTemp := func(b []byte) *os.File {
		f, err := newUnlinkedTemp("keine-ecdict-test-*")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(b); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		return f
	}

	t.Run("plain csv even with .txt filename", func(t *testing.T) {
		f := writeTemp(csvBytes)
		defer f.Close()
		entries, lemmas, unpacked, err := UnpackUpload(f, "entries.txt", MaxArchiveUnpacked)
		if err != nil || unpacked || entries != nil || lemmas != nil {
			t.Fatalf("got entries=%v lemmas=%v unpacked=%v err=%v", entries, lemmas, unpacked, err)
		}
		got, _ := io.ReadAll(f)
		if string(got) != string(csvBytes) {
			t.Errorf("csv file was not rewound")
		}
	})

	t.Run("zip detected by magic bytes regardless of filename", func(t *testing.T) {
		raw := buildZip(t, []struct {
			name string
			body string
			mode fs.FileMode
		}{
			{name: "ECDICT-1.0.28/ecdict.csv", body: string(csvBytes)},
			{name: "ECDICT-1.0.28/lemma.en.txt", body: string(lemmaBytes)},
		})
		f := writeTemp(raw)
		defer f.Close()
		entries, lemmas, unpacked, err := UnpackUpload(f, "upload.bin", MaxArchiveUnpacked)
		if err != nil || !unpacked {
			t.Fatalf("got unpacked=%v err=%v", unpacked, err)
		}
		if got := readAndClose(t, entries); got != string(csvBytes) {
			t.Errorf("entries mismatch")
		}
		if got := readAndClose(t, lemmas); got != string(lemmaBytes) {
			t.Errorf("lemmas mismatch")
		}
	})

	t.Run("tar.gz detected by magic bytes regardless of filename", func(t *testing.T) {
		raw := buildTarGz(t, []tarEntry{
			{name: "ECDICT-1.0.28/ecdict.csv", body: string(csvBytes)},
		})
		f := writeTemp(raw)
		defer f.Close()
		entries, lemmas, unpacked, err := UnpackUpload(f, "upload.bin", MaxArchiveUnpacked)
		if err != nil || !unpacked {
			t.Fatalf("got unpacked=%v err=%v", unpacked, err)
		}
		if lemmas != nil {
			lemmas.Close()
			t.Errorf("expected nil lemmas")
		}
		if got := readAndClose(t, entries); got != string(csvBytes) {
			t.Errorf("entries mismatch")
		}
	})

	t.Run("empty file with .zip or .tar.gz extension returns ErrBadArchive", func(t *testing.T) {
		for _, name := range []string{"bad.zip", "bad.tar.gz", "bad.tgz"} {
			f := writeTemp(nil)
			_, _, unpacked, err := UnpackUpload(f, name, MaxArchiveUnpacked)
			f.Close()
			if !unpacked || !errors.Is(err, ErrBadArchive) {
				t.Errorf("%s: got unpacked=%v err=%v, want unpacked=true ErrBadArchive", name, unpacked, err)
			}
		}
	})
}

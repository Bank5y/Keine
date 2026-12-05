package dict

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"strings"
)

// MaxArchiveUnpacked caps the total unpacked bytes allowed when
// extracting an uploaded ECDICT archive (ecdict.csv is ~63 MB).
const MaxArchiveUnpacked int64 = 512 << 20

// ErrMissingECDICTCSV: the uploaded archive contained no ecdict.csv.
var ErrMissingECDICTCSV = errors.New("missing ecdict.csv in dictionary archive")

// ErrBadArchive: the uploaded archive could not be read as a valid zip or tar.gz.
var ErrBadArchive = errors.New("invalid dictionary archive")

// ErrArchiveTooLarge: the uploaded archive unpacks past the allowed size limit.
var ErrArchiveTooLarge = errors.New("dictionary archive exceeds unpacked size limit")

func normalizeLimit(limit int64) int64 {
	if limit <= 0 {
		return MaxArchiveUnpacked
	}
	return limit
}

// classifyArchivePath checks whether rawName refers to ecdict.csv or
// lemma.en.txt (outside __MACOSX/), returning ("entries"|"lemmas", depth, true).
func classifyArchivePath(rawName string) (kind string, depth int, ok bool) {
	normalized := strings.ReplaceAll(rawName, "\\", "/")
	if strings.HasSuffix(normalized, "/") {
		return "", 0, false
	}
	for _, part := range strings.Split(normalized, "/") {
		if part == "__MACOSX" {
			return "", 0, false
		}
	}
	cleaned := strings.TrimPrefix(path.Clean("/"+normalized), "/")
	if cleaned == "" || cleaned == "." {
		return "", 0, false
	}
	switch path.Base(cleaned) {
	case "ecdict.csv":
		return "entries", strings.Count(cleaned, "/"), true
	case "lemma.en.txt":
		return "lemmas", strings.Count(cleaned, "/"), true
	default:
		return "", 0, false
	}
}

func newUnlinkedTemp() (*os.File, error) {
	f, err := os.CreateTemp("", "keine-ecdict-*")
	if err != nil {
		return nil, err
	}
	_ = os.Remove(f.Name())
	return f, nil
}

// copyBounded copies from r into a new unlinked temp file rewound to 0,
// capping bytes read at remaining+1 and returning ErrArchiveTooLarge if
// remaining is exceeded.
func copyBounded(r io.Reader, remaining int64) (*os.File, int64, error) {
	f, err := newUnlinkedTemp()
	if err != nil {
		return nil, 0, err
	}
	n, err := io.Copy(f, io.LimitReader(r, remaining+1))
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	if n > remaining {
		f.Close()
		return nil, n, ErrArchiveTooLarge
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, n, nil
}

func zipUnpacksWithin(r *zip.Reader, limit int64) bool {
	var total uint64
	for _, f := range r.File {
		if total += f.UncompressedSize64; total > uint64(limit) || total < f.UncompressedSize64 {
			return false
		}
	}
	return true
}

// ExtractZip locates ecdict.csv (required) and lemma.en.txt (optional) in a
// zip archive, skipping __MACOSX/ and non-regular entries, and enforces limit
// on both declared total size and actual extracted bytes.
func ExtractZip(r io.ReaderAt, size, limit int64) (entries, lemmas *os.File, err error) {
	limit = normalizeLimit(limit)
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrBadArchive, err)
	}
	if !zipUnpacksWithin(zr, limit) {
		return nil, nil, ErrArchiveTooLarge
	}

	var entriesPick, lemmasPick *zip.File
	entriesDepth, lemmasDepth := -1, -1
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || !f.Mode().IsRegular() {
			continue
		}
		kind, depth, ok := classifyArchivePath(f.Name)
		if !ok {
			continue
		}
		switch kind {
		case "entries":
			if entriesPick == nil || depth < entriesDepth {
				entriesPick, entriesDepth = f, depth
			}
		case "lemmas":
			if lemmasPick == nil || depth < lemmasDepth {
				lemmasPick, lemmasDepth = f, depth
			}
		}
	}
	if entriesPick == nil {
		return nil, nil, ErrMissingECDICTCSV
	}

	var copied int64
	extractOne := func(zf *zip.File) (*os.File, error) {
		rc, err := zf.Open()
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrBadArchive, err)
		}
		defer rc.Close()
		f, n, err := copyBounded(rc, limit-copied)
		if err != nil {
			if errors.Is(err, ErrArchiveTooLarge) {
				return nil, err
			}
			return nil, fmt.Errorf("%w: %v", ErrBadArchive, err)
		}
		copied += n
		return f, nil
	}

	entries, err = extractOne(entriesPick)
	if err != nil {
		return nil, nil, err
	}
	if lemmasPick != nil {
		lemmas, err = extractOne(lemmasPick)
		if err != nil {
			entries.Close()
			return nil, nil, err
		}
	}
	return entries, lemmas, nil
}

// limitCounter bounds total decompressed bytes read from a stream (e.g.
// gzip output) so tar headers/padding bombs cannot bypass per-entry checks.
type limitCounter struct {
	r        io.Reader
	read     int64
	limit    int64
	exceeded bool
}

func (l *limitCounter) Read(p []byte) (int, error) {
	if l.exceeded {
		return 0, ErrArchiveTooLarge
	}
	rem := l.limit - l.read
	if rem < 0 {
		l.exceeded = true
		return 0, ErrArchiveTooLarge
	}
	if int64(len(p)) > rem+1 {
		p = p[:rem+1]
	}
	n, err := l.r.Read(p)
	l.read += int64(n)
	if l.read > l.limit {
		l.exceeded = true
		n -= int(l.read - l.limit)
		l.read = l.limit
		return n, ErrArchiveTooLarge
	}
	return n, err
}

func tarStreamLimit(limit int64) int64 {
	slack := min(max(limit/4, 16<<10), 32<<20)
	if limit > math.MaxInt64-slack {
		return math.MaxInt64
	}
	return limit + slack
}

// ExtractTarGz locates ecdict.csv (required) and lemma.en.txt (optional) in
// a .tar.gz stream, skipping __MACOSX/ and non-regular entries, while enforcing
// limit on both declared entry sizes and cumulative decompressed bytes.
func ExtractTarGz(r io.Reader, limit int64) (entries, lemmas *os.File, err error) {
	limit = normalizeLimit(limit)
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %v", ErrBadArchive, err)
	}
	defer gz.Close()

	lr := &limitCounter{r: gz, limit: tarStreamLimit(limit)}
	tr := tar.NewReader(lr)

	var entriesDepth, lemmasDepth = -1, -1
	var declaredTotal, copied int64
	cleanup := func() {
		if entries != nil {
			entries.Close()
			entries = nil
		}
		if lemmas != nil {
			lemmas.Close()
			lemmas = nil
		}
	}

	for {
		hdr, err := tr.Next()
		if lr.exceeded || errors.Is(err, ErrArchiveTooLarge) {
			cleanup()
			return nil, nil, ErrArchiveTooLarge
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("%w: %v", ErrBadArchive, err)
		}
		if hdr.Size < 0 {
			cleanup()
			return nil, nil, ErrBadArchive
		}
		if hdr.Size > limit-declaredTotal {
			cleanup()
			return nil, nil, ErrArchiveTooLarge
		}
		declaredTotal += hdr.Size

		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		kind, depth, ok := classifyArchivePath(hdr.Name)
		if !ok {
			continue
		}
		if (kind == "entries" && entries != nil && depth >= entriesDepth) ||
			(kind == "lemmas" && lemmas != nil && depth >= lemmasDepth) {
			continue
		}

		f, n, err := copyBounded(tr, limit-copied)
		if lr.exceeded || errors.Is(err, ErrArchiveTooLarge) {
			cleanup()
			return nil, nil, ErrArchiveTooLarge
		}
		if err != nil {
			cleanup()
			return nil, nil, fmt.Errorf("%w: %v", ErrBadArchive, err)
		}
		copied += n
		if kind == "entries" {
			if entries != nil {
				entries.Close()
			}
			entries, entriesDepth = f, depth
		} else {
			if lemmas != nil {
				lemmas.Close()
			}
			lemmas, lemmasDepth = f, depth
		}
	}

	if entries == nil {
		cleanup()
		return nil, nil, ErrMissingECDICTCSV
	}
	return entries, lemmas, nil
}

func detectArchiveKind(r io.ReadSeeker, filename string) (string, error) {
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	var hdr [4]byte
	n, err := io.ReadFull(r, hdr[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", err
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	b := hdr[:n]
	if bytes.HasPrefix(b, []byte{0x50, 0x4b, 0x03, 0x04}) ||
		bytes.HasPrefix(b, []byte{0x50, 0x4b, 0x05, 0x06}) ||
		bytes.HasPrefix(b, []byte{0x50, 0x4b, 0x07, 0x08}) {
		return "zip", nil
	}
	if len(b) >= 2 && b[0] == 0x1f && b[1] == 0x8b {
		return "targz", nil
	}
	lower := strings.ToLower(filename)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		return "zip", nil
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "targz", nil
	default:
		return "", nil
	}
}

// UnpackUpload checks whether f is a .zip or .tar.gz archive (by magic bytes
// or filename extension). When it is not an archive, it rewinds f and returns
// unpacked=false; otherwise it extracts ecdict.csv and optional lemma.en.txt
// into unlinked temporary files bounded by limit.
func UnpackUpload(f *os.File, filename string, limit int64) (entries, lemmas *os.File, unpacked bool, err error) {
	kind, err := detectArchiveKind(f, filename)
	if err != nil {
		return nil, nil, false, err
	}
	switch kind {
	case "":
		return nil, nil, false, nil
	case "zip":
		fi, err := f.Stat()
		if err != nil {
			return nil, nil, true, err
		}
		entries, lemmas, err = ExtractZip(f, fi.Size(), limit)
		return entries, lemmas, true, err
	case "targz":
		entries, lemmas, err = ExtractTarGz(f, limit)
		return entries, lemmas, true, err
	default:
		return nil, nil, false, nil
	}
}

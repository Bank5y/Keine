package dict

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/ulikunitz/xz"
)

// WordNet data sources and licenses (#280):
//   - Open English WordNet (OEWN): CC BY 4.0
//     (https://github.com/globalwordnet/english-wordnet)
//   - Open Multilingual Wordnet Chinese (omw-cmn): Princeton WordNet-style
//     open license (Copyright Francis Bond, Shan Wang, Luís Morgado da Costa;
//     free to use, copy, modify, and distribute with attribution retained).

const (
	// MaxWordNetUnpacked caps total unpacked bytes accepted from WordNet/OMW
	// archives or plain files to guard against compression bombs.
	MaxWordNetUnpacked int64 = 512 << 20

	maxRelationWords    = 8
	maxSensesPerEntry   = 8
	maxOMWMeansPerSense = 5
)

var (
	// ErrNotWordNet: uploaded data does not contain valid Open English WordNet JSON.
	ErrNotWordNet = errors.New("not Open English WordNet JSON")
	// ErrNotOMW: uploaded data is not valid Open Multilingual Wordnet WN-LMF XML.
	ErrNotOMW = errors.New("not Open Multilingual Wordnet XML")
	// ErrArchiveTooLarge: archive or unpacked contents exceed the size cap.
	ErrArchiveTooLarge = errors.New("archive exceeds unpacked size limit")
)

var wordNetRelationOrder = []string{"synonym", "antonym", "hypernym", "hyponym"}

// WordNetInput is one uploaded or downloaded file (archive, JSON, or XML).
type WordNetInput struct {
	Name   string
	Reader io.Reader
}

// WordNetPhonetic is a pronunciation recorded in OEWN.
type WordNetPhonetic struct {
	Region string `json:"region,omitempty"`
	Symbol string `json:"symbol"`
}

// WordNetSense is one sense of a WordNet entry: POS and meanings (OMW
// Chinese lemmas followed by the English definition).
type WordNetSense struct {
	POS   string   `json:"pos,omitempty"`
	Means []string `json:"means"`
	OMW   bool     `json:"omw,omitempty"`
}

// Relation is a semantic relation of a word (synonym, antonym, hypernym, hyponym).
type Relation struct {
	Type  string   `json:"type"`
	Words []string `json:"words"`
}

// WordNetEntry is a looked-up WordNet entry as returned by WordNetStore.Look.
type WordNetEntry struct {
	Kind      Kind              `json:"kind"`
	Headword  string            `json:"headword"`
	Lemma     string            `json:"lemma,omitempty"`
	Phonetics []WordNetPhonetic `json:"phonetics,omitempty"`
	Senses    []WordNetSense    `json:"senses"`
	Forms     []string          `json:"forms,omitempty"`
	Relations []Relation        `json:"relations,omitempty"`
	HasOMW    bool              `json:"hasOmw,omitempty"`
}

// ParsedWordNetEntry is one normalized entry produced by ParseWordNet for import.
type ParsedWordNetEntry struct {
	Word      string
	Phonetics []WordNetPhonetic
	Senses    []WordNetSense
	Forms     []string
	Relations map[string][]string
	HasOMW    bool
}

// WordNetData holds the parsed OEWN + optional OMW Chinese dataset ready for import.
type WordNetData struct {
	Entries       []ParsedWordNetEntry
	Forms         map[string]string // lower(inflected) -> lower(lemma)
	HasOMW        bool
	RelationCount int
}

type oewnSynset struct {
	Definition       textList `json:"definition"`
	Hypernym         []string `json:"hypernym"`
	InstanceHypernym []string `json:"instance_hypernym"`
	ILI              string   `json:"ili"`
	Members          []string `json:"members"`
	PartOfSpeech     string   `json:"partOfSpeech"`
}

type oewnSense struct {
	ID      string   `json:"id"`
	Synset  string   `json:"synset"`
	Antonym []string `json:"antonym"`
}

type oewnPron struct {
	Value   string `json:"value"`
	Variety string `json:"variety"`
}

type oewnEntry struct {
	Form          textList    `json:"form"`
	Pronunciation pronList    `json:"pronunciation"`
	Sense         []oewnSense `json:"sense"`
}

// textList unmarshals either a single JSON string, []string, or []{value/writtenForm}.
type textList []string

func (t *textList) UnmarshalJSON(data []byte) error {
	var single string
	if json.Unmarshal(data, &single) == nil {
		if single = strings.TrimSpace(single); single != "" {
			*t = []string{single}
		}
		return nil
	}
	var list []string
	if json.Unmarshal(data, &list) == nil {
		for _, s := range list {
			if s = strings.TrimSpace(s); s != "" {
				*t = append(*t, s)
			}
		}
		return nil
	}
	var objs []struct {
		Value       string `json:"value"`
		WrittenForm string `json:"writtenForm"`
	}
	if err := json.Unmarshal(data, &objs); err != nil {
		return err
	}
	for _, o := range objs {
		s := strings.TrimSpace(o.Value)
		if s == "" {
			s = strings.TrimSpace(o.WrittenForm)
		}
		if s != "" {
			*t = append(*t, s)
		}
	}
	return nil
}

// pronList unmarshals either []oewnPron or []string.
type pronList []oewnPron

func (p *pronList) UnmarshalJSON(data []byte) error {
	var objs []oewnPron
	if json.Unmarshal(data, &objs) == nil {
		*p = objs
		return nil
	}
	var strs []string
	if err := json.Unmarshal(data, &strs); err != nil {
		return err
	}
	for _, s := range strs {
		*p = append(*p, oewnPron{Value: s})
	}
	return nil
}

type orderedEntry struct {
	lemma string
	poses []posEntry
}

type posEntry struct {
	pos   string
	entry oewnEntry
}

// ParseWordNet parses OEWN inputs (archive or JSON files) and optional OMW
// Chinese input (archive or XML), enforcing maxUnpacked across all extracted bytes.
func ParseWordNet(oewn []WordNetInput, omw *WordNetInput, maxUnpacked int64) (*WordNetData, error) {
	if len(oewn) == 0 {
		return nil, ErrNotWordNet
	}
	if maxUnpacked <= 0 {
		maxUnpacked = MaxWordNetUnpacked
	}

	var omwByILI map[string][]string
	if omw != nil && omw.Reader != nil {
		var err error
		omwByILI, err = ParseOMW(omw.Reader, omw.Name, maxUnpacked)
		if err != nil {
			return nil, err
		}
	}

	synsets := map[string]oewnSynset{}
	var entries []orderedEntry
	seenEntries := map[string]int{} // lemma -> index in entries

	var budget unpackBudget
	budget.limit = maxUnpacked

	consumeOEWNFile := func(name string, _ bool, r io.Reader) error {
		base := path.Base(strings.ReplaceAll(name, "\\", "/"))
		if !strings.HasSuffix(strings.ToLower(base), ".json") {
			return nil
		}
		if strings.HasPrefix(base, "entries-") {
			parsed, err := decodeEntriesJSON(r)
			if err != nil {
				return fmt.Errorf("%w: %s: %v", ErrNotWordNet, base, err)
			}
			for _, item := range parsed {
				if idx, ok := seenEntries[item.lemma]; ok {
					entries[idx].poses = append(entries[idx].poses, item.poses...)
				} else {
					seenEntries[item.lemma] = len(entries)
					entries = append(entries, item)
				}
			}
			return nil
		}
		if isSynsetFile(base) {
			var m map[string]oewnSynset
			if err := json.NewDecoder(r).Decode(&m); err != nil {
				return fmt.Errorf("%w: %s: %v", ErrNotWordNet, base, err)
			}
			for id, syn := range m {
				if syn.PartOfSpeech != "" || len(syn.Members) > 0 || len(syn.Definition) > 0 {
					synsets[id] = syn
				}
			}
		}
		return nil
	}

	for _, in := range oewn {
		if in.Reader == nil {
			continue
		}
		if err := extractFiles(in.Reader, in.Name, &budget, consumeOEWNFile); err != nil {
			if errors.Is(err, ErrArchiveTooLarge) {
				return nil, err
			}
			return nil, fmt.Errorf("%w: %v", ErrNotWordNet, err)
		}
	}

	if len(synsets) == 0 || len(entries) == 0 {
		return nil, ErrNotWordNet
	}

	// Build sense ID -> lemma map and inverted hyponym map.
	senseLemma := map[string]string{}
	for _, ent := range entries {
		for _, pe := range ent.poses {
			for _, s := range pe.entry.Sense {
				if s.ID != "" {
					senseLemma[s.ID] = ent.lemma
				}
			}
		}
	}
	hyponyms := map[string][]string{}
	// Deterministic parent iteration order over synsets.
	synIDs := make([]string, 0, len(synsets))
	for id := range synsets {
		synIDs = append(synIDs, id)
	}
	slices.Sort(synIDs)
	for _, childID := range synIDs {
		syn := synsets[childID]
		for _, p := range syn.Hypernym {
			hyponyms[p] = append(hyponyms[p], childID)
		}
		for _, p := range syn.InstanceHypernym {
			hyponyms[p] = append(hyponyms[p], childID)
		}
	}

	out := &WordNetData{
		Forms:  map[string]string{},
		HasOMW: len(omwByILI) > 0,
	}
	for _, ent := range entries {
		parsed := buildWordNetEntry(ent, synsets, hyponyms, senseLemma, omwByILI)
		out.Entries = append(out.Entries, parsed)
		for _, rels := range parsed.Relations {
			if len(rels) > 0 {
				out.RelationCount++
			}
		}
		lowerLemma := strings.ToLower(ent.lemma)
		for _, f := range parsed.Forms {
			lf := strings.ToLower(f)
			if lf != "" && lf != lowerLemma {
				if _, exists := out.Forms[lf]; !exists {
					out.Forms[lf] = lowerLemma
				}
			}
		}
	}
	return out, nil
}

// ParseOMW parses a WN-LMF XML file (or .tar.xz / .tar.gz / .zip containing one)
// and returns ILI -> deduplicated Chinese writtenForms.
func ParseOMW(r io.Reader, name string, maxUnpacked int64) (map[string][]string, error) {
	if maxUnpacked <= 0 {
		maxUnpacked = MaxWordNetUnpacked
	}
	var budget unpackBudget
	budget.limit = maxUnpacked

	synsetWords := map[string][]string{}
	synsetILI := map[string]string{}
	var synsetOrder []string
	var sawLexicon bool

	err := extractFiles(r, name, &budget, func(fname string, fromArchive bool, fr io.Reader) error {
		base := strings.ToLower(path.Base(strings.ReplaceAll(fname, "\\", "/")))
		if fromArchive && !strings.HasSuffix(base, ".xml") {
			return nil
		}
		if !fromArchive && !looksLikeXMLName(fname) {
			return nil
		}
		found, err := decodeOMWXML(fr, synsetWords, synsetILI, &synsetOrder)
		if err != nil {
			return err
		}
		if found {
			sawLexicon = true
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrArchiveTooLarge) || errors.Is(err, ErrNotOMW) {
			return nil, err
		}
		return nil, fmt.Errorf("%w: %v", ErrNotOMW, err)
	}
	if !sawLexicon || len(synsetILI) == 0 {
		return nil, ErrNotOMW
	}

	out := map[string][]string{}
	seenByILI := map[string]map[string]bool{}
	for _, sid := range synsetOrder {
		ili := synsetILI[sid]
		if ili == "" {
			continue
		}
		words := synsetWords[sid]
		if len(words) == 0 {
			continue
		}
		seen := seenByILI[ili]
		if seen == nil {
			seen = map[string]bool{}
			seenByILI[ili] = seen
		}
		for _, w := range words {
			if !seen[w] {
				seen[w] = true
				out[ili] = append(out[ili], w)
			}
		}
	}
	return out, nil
}

func looksLikeXMLName(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == "" || ext == ".xml"
}

func decodeOMWXML(r io.Reader, synsetWords map[string][]string, synsetILI map[string]string, synsetOrder *[]string) (bool, error) {
	dec := xml.NewDecoder(r)
	var sawLexicon bool
	var curLemma string

	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return false, fmt.Errorf("%w: %v", ErrNotOMW, err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		switch se.Name.Local {
		case "Lexicon":
			sawLexicon = true
		case "LexicalEntry":
			curLemma = ""
		case "Lemma":
			curLemma = attrValue(se.Attr, "writtenForm")
		case "Sense":
			if curLemma != "" {
				if syn := attrValue(se.Attr, "synset"); syn != "" {
					synsetWords[syn] = append(synsetWords[syn], curLemma)
				}
			}
		case "Synset":
			id := attrValue(se.Attr, "id")
			ili := attrValue(se.Attr, "ili")
			if id != "" && ili != "" {
				if _, seen := synsetILI[id]; !seen {
					*synsetOrder = append(*synsetOrder, id)
				}
				synsetILI[id] = ili
			}
		}
	}
	return sawLexicon, nil
}

func attrValue(attrs []xml.Attr, key string) string {
	for _, a := range attrs {
		if a.Name.Local == key {
			return strings.TrimSpace(a.Value)
		}
	}
	return ""
}

func isSynsetFile(base string) bool {
	for _, prefix := range []string{"noun.", "verb.", "adj.", "adv."} {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	return false
}

// decodeEntriesJSON decodes OEWN's entries-*.json preserving lemma and POS order.
func decodeEntriesJSON(r io.Reader) ([]orderedEntry, error) {
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("expected JSON object")
	}
	var out []orderedEntry
	for dec.More() {
		kTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		lemma, ok := kTok.(string)
		if !ok {
			return nil, errors.New("expected string key")
		}
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		if delim, ok := tok.(json.Delim); !ok || delim != '{' {
			return nil, errors.New("expected POS object")
		}
		ent := orderedEntry{lemma: strings.TrimSpace(lemma)}
		for dec.More() {
			pTok, err := dec.Token()
			if err != nil {
				return nil, err
			}
			pos, ok := pTok.(string)
			if !ok {
				return nil, errors.New("expected POS string")
			}
			var pe oewnEntry
			if err := dec.Decode(&pe); err != nil {
				return nil, err
			}
			ent.poses = append(ent.poses, posEntry{pos: pos, entry: pe})
		}
		if _, err := dec.Token(); err != nil { // closing '}' of POS map
			return nil, err
		}
		if ent.lemma != "" && len(ent.poses) > 0 {
			out = append(out, ent)
		}
	}
	if _, err := dec.Token(); err != nil { // closing '}' of root
		return nil, err
	}
	return out, nil
}

func buildWordNetEntry(ent orderedEntry, synsets map[string]oewnSynset, hyponyms map[string][]string, senseLemma map[string]string, omwByILI map[string][]string) ParsedWordNetEntry {
	out := ParsedWordNetEntry{
		Word:      ent.lemma,
		Relations: map[string][]string{},
	}

	seenPhon := map[string]bool{}
	seenForm := map[string]bool{}
	relBuckets := map[string][]string{}
	seenRel := map[string]map[string]bool{}
	for _, rt := range wordNetRelationOrder {
		seenRel[rt] = map[string]bool{}
	}
	addRel := func(relType, word string) {
		word = strings.TrimSpace(word)
		if word == "" || strings.EqualFold(word, ent.lemma) {
			return
		}
		if len(relBuckets[relType]) >= maxRelationWords {
			return
		}
		low := strings.ToLower(word)
		if seenRel[relType][low] {
			return
		}
		seenRel[relType][low] = true
		relBuckets[relType] = append(relBuckets[relType], word)
	}

	var sensesByPOS [][]WordNetSense

	for _, pe := range ent.poses {
		for _, p := range pe.entry.Pronunciation {
			sym := strings.Trim(strings.TrimSpace(p.Value), "/")
			if sym == "" {
				continue
			}
			reg := normalizeVariety(p.Variety)
			key := reg + "\x00" + sym
			if !seenPhon[key] {
				seenPhon[key] = true
				out.Phonetics = append(out.Phonetics, WordNetPhonetic{Region: reg, Symbol: sym})
			}
		}
		for _, f := range pe.entry.Form {
			f = strings.TrimSpace(f)
			if f == "" || strings.EqualFold(f, ent.lemma) {
				continue
			}
			low := strings.ToLower(f)
			if !seenForm[low] {
				seenForm[low] = true
				out.Forms = append(out.Forms, f)
			}
		}

		posLabel := mapWordNetPOS(pe.pos)
		var omwSenses, engSenses []WordNetSense
		seenSenseKey := map[string]bool{}

		for _, s := range pe.entry.Sense {
			syn, hasSyn := synsets[s.Synset]
			if hasSyn {
				// Synonym: other members in the same synset.
				for _, m := range syn.Members {
					addRel("synonym", m)
				}
				// Hypernym: hypernym + instance_hypernym synsets' members.
				for _, hID := range syn.Hypernym {
					for _, m := range synsets[hID].Members {
						addRel("hypernym", m)
					}
				}
				for _, hID := range syn.InstanceHypernym {
					for _, m := range synsets[hID].Members {
						addRel("hypernym", m)
					}
				}
				// Hyponym: inverted hypernym synsets' members.
				for _, cID := range hyponyms[s.Synset] {
					for _, m := range synsets[cID].Members {
						addRel("hyponym", m)
					}
				}
			}
			// Antonym: from sense.antonym sense IDs.
			for _, antID := range s.Antonym {
				target := senseLemma[antID]
				if target == "" {
					target = lemmaFromSenseID(antID)
				}
				addRel("antonym", target)
			}

			if !hasSyn {
				continue
			}
			var means []string
			zh := omwByILI[syn.ILI]
			if len(zh) > maxOMWMeansPerSense {
				zh = zh[:maxOMWMeansPerSense]
			}
			means = append(means, zh...)
			if len(syn.Definition) > 0 {
				means = append(means, syn.Definition[0])
			}
			if len(means) == 0 {
				continue
			}
			key := posLabel + "\x00" + strings.Join(means, "\x00")
			if seenSenseKey[key] {
				continue
			}
			seenSenseKey[key] = true
			ws := WordNetSense{POS: posLabel, Means: means, OMW: len(zh) > 0}
			if ws.OMW {
				out.HasOMW = true
				omwSenses = append(omwSenses, ws)
			} else {
				engSenses = append(engSenses, ws)
			}
		}
		bucket := append(omwSenses, engSenses...)
		if len(bucket) > 0 {
			sensesByPOS = append(sensesByPOS, bucket)
		}
	}

	// Round-robin across POS buckets so multi-POS words show each POS.
	for round := 0; len(out.Senses) < maxSensesPerEntry; round++ {
		added := false
		for _, b := range sensesByPOS {
			if round < len(b) {
				out.Senses = append(out.Senses, b[round])
				added = true
				if len(out.Senses) >= maxSensesPerEntry {
					break
				}
			}
		}
		if !added {
			break
		}
	}

	for _, rt := range wordNetRelationOrder {
		if len(relBuckets[rt]) > 0 {
			out.Relations[rt] = relBuckets[rt]
		}
	}
	return out
}

func normalizeVariety(v string) string {
	low := strings.ToLower(strings.TrimSpace(v))
	switch {
	case low == "gb" || low == "uk" || strings.HasPrefix(low, "en-gb"):
		return "uk"
	case low == "us" || strings.HasPrefix(low, "en-us"):
		return "us"
	default:
		return ""
	}
}

func mapWordNetPOS(pos string) string {
	base, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(pos)), "-")
	switch base {
	case "n":
		return "n."
	case "v":
		return "v."
	case "a", "s":
		return "adj."
	case "r":
		return "adv."
	case "":
		return ""
	default:
		return base + "."
	}
}

func lemmaFromSenseID(id string) string {
	before, _, ok := strings.Cut(id, "%")
	if !ok {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(before, "_", " "))
}

type unpackBudget struct {
	limit int64
	used  int64
}

func (b *unpackBudget) reader(r io.Reader) io.Reader {
	return &budgetReader{r: r, b: b}
}

type budgetReader struct {
	r io.Reader
	b *unpackBudget
}

func (br *budgetReader) Read(p []byte) (int, error) {
	rem := br.b.limit - br.b.used
	if rem < 0 {
		return 0, ErrArchiveTooLarge
	}
	if int64(len(p)) > rem+1 {
		p = p[:rem+1]
	}
	n, err := br.r.Read(p)
	br.b.used += int64(n)
	if br.b.used > br.b.limit {
		return 0, ErrArchiveTooLarge
	}
	return n, err
}

func extractFiles(r io.Reader, name string, budget *unpackBudget, handle func(fileName string, fromArchive bool, fr io.Reader) error) error {
	var peek [6]byte
	if rs, ok := r.(io.ReadSeeker); ok {
		if rAt, ok := r.(io.ReaderAt); ok {
			if n, err := rs.Seek(0, io.SeekEnd); err == nil {
				if _, err := rs.Seek(0, io.SeekStart); err == nil {
					rn, _ := rAt.ReadAt(peek[:], 0)
					if bytes.HasPrefix(peek[:rn], []byte("PK\x03\x04")) || bytes.HasPrefix(peek[:rn], []byte("PK\x05\x06")) {
						return extractZipReaderAt(rAt, n, budget, handle)
					}
				}
			}
		}
	}

	br := bufio.NewReaderSize(r, 4096)
	p, err := br.Peek(6)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return err
	}

	switch {
	case bytes.HasPrefix(p, []byte("PK\x03\x04")) || bytes.HasPrefix(p, []byte("PK\x05\x06")):
		tmp, err := os.CreateTemp("", "keine-wordnet-zip-*")
		if err != nil {
			return err
		}
		os.Remove(tmp.Name())
		defer tmp.Close()
		rem := budget.limit - budget.used
		n, err := io.Copy(tmp, io.LimitReader(br, rem+1))
		if err != nil {
			return err
		}
		if n > rem {
			return ErrArchiveTooLarge
		}
		return extractZipReaderAt(tmp, n, budget, handle)
	case bytes.HasPrefix(p, []byte("\x1f\x8b")):
		gz, err := gzip.NewReader(br)
		if err != nil {
			return err
		}
		defer gz.Close()
		return extractTarOrSingle(budget.reader(gz), name, budget, handle)
	case bytes.HasPrefix(p, []byte("\xfd7zXZ\x00")):
		xr, err := xz.NewReader(br)
		if err != nil {
			return err
		}
		return extractTarOrSingle(budget.reader(xr), name, budget, handle)
	default:
		return handle(name, false, budget.reader(br))
	}
}

func extractZipReaderAt(ra io.ReaderAt, size int64, budget *unpackBudget, handle func(fileName string, fromArchive bool, fr io.Reader) error) error {
	zr, err := zip.NewReader(ra, size)
	if err != nil {
		return err
	}
	if !zipWithin(zr, budget.limit-budget.used) {
		return ErrArchiveTooLarge
	}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || strings.HasPrefix(f.Name, "__MACOSX/") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		err = handle(f.Name, true, budget.reader(rc))
		_ = rc.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func zipWithin(zr *zip.Reader, limit int64) bool {
	if limit <= 0 {
		return false
	}
	var total uint64
	for _, f := range zr.File {
		if total += f.UncompressedSize64; total > uint64(limit) || total < f.UncompressedSize64 {
			return false
		}
	}
	return true
}

func extractTarOrSingle(r io.Reader, name string, budget *unpackBudget, handle func(fileName string, fromArchive bool, fr io.Reader) error) error {
	br := bufio.NewReaderSize(r, 4096)
	hdr, err := br.Peek(512)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return err
	}
	if isTarBlock(hdr) {
		tr := tar.NewReader(br)
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeRegA {
				continue
			}
			if h.Size < 0 || h.Size > budget.limit-budget.used {
				return ErrArchiveTooLarge
			}
			if strings.HasPrefix(h.Name, "__MACOSX/") {
				continue
			}
			if err := handle(h.Name, true, tr); err != nil {
				return err
			}
		}
	}
	trimmed := strings.TrimSuffix(strings.TrimSuffix(name, ".gz"), ".xz")
	return handle(trimmed, false, br)
}

// isTarBlock verifies the 512-byte POSIX/V7 tar header checksum.
func isTarBlock(b []byte) bool {
	if len(b) < 512 {
		return false
	}
	var want int64
	for _, c := range bytes.Trim(b[148:156], "\x00 ") {
		if c < '0' || c > '7' {
			return false
		}
		want = want*8 + int64(c-'0')
	}
	var sum int64
	for i, c := range b[:512] {
		if i >= 148 && i < 156 {
			sum += ' '
		} else {
			sum += int64(c)
		}
	}
	return sum == want && b[0] != 0
}

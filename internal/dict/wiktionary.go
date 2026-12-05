package dict

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
)

// ErrNotWiktionary: what was given is not Wiktionary's JSONL (or .jsonl.gz).
var ErrNotWiktionary = errors.New("not Wiktionary JSONL")

// ErrWiktionaryTooLarge: the decompressed Wiktionary stream exceeded its unpacked limit.
var ErrWiktionaryTooLarge = errors.New("wiktionary unpacked size exceeds limit")

// Phonetic is a pronunciation symbol with optional UK/US region.
type Phonetic struct {
	Region string `json:"region,omitempty"`
	Symbol string `json:"symbol"`
}

// WiktionaryForm is an inflection label ("过去式") and its inflected word forms.
type WiktionaryForm struct {
	Label string   `json:"label"`
	Words []string `json:"words"`
}

// WiktionarySense holds a part-of-speech's Chinese translations and English glosses.
type WiktionarySense struct {
	POS          string   `json:"pos,omitempty"`
	Glosses      []string `json:"glosses,omitempty"`
	Translations []string `json:"translations,omitempty"`
}

// WiktionaryEntry is a lookup result from Wiktionary.
type WiktionaryEntry struct {
	Kind      Kind              `json:"kind"`
	Headword  string            `json:"headword"`
	Lemma     string            `json:"lemma,omitempty"`
	Phonetics []Phonetic        `json:"phonetics,omitempty"`
	Senses    []WiktionarySense `json:"senses"`
	Forms     []WiktionaryForm  `json:"forms"`
}

// WiktionaryRecord is one pruned English Wiktionary JSONL line ready for storage.
type WiktionaryRecord struct {
	Word         string
	SW           string
	POS          string
	Phonetics    []Phonetic
	Glosses      []string
	Translations []string
	Forms        []WiktionaryForm
	FormOnly     bool
	FormOfLemmas []string
	FormLinks    []string
}

type rawWiktEntry struct {
	Word         string               `json:"word"`
	LangCode     string               `json:"lang_code"`
	POS          string               `json:"pos"`
	Redirect     string               `json:"redirect"`
	Sounds       []rawWiktSound       `json:"sounds"`
	Forms        []rawWiktForm        `json:"forms"`
	Senses       []rawWiktSense       `json:"senses"`
	Translations []rawWiktTranslation `json:"translations"`
}

type rawWiktSound struct {
	IPA  string   `json:"ipa"`
	Tags []string `json:"tags"`
}

type rawWiktForm struct {
	Form string   `json:"form"`
	Tags []string `json:"tags"`
}

type rawWiktSense struct {
	Glosses      []string             `json:"glosses"`
	Tags         []string             `json:"tags"`
	FormOf       []rawWiktFormOf      `json:"form_of"`
	Translations []rawWiktTranslation `json:"translations"`
}

type rawWiktFormOf struct {
	Word string `json:"word"`
}

type rawWiktTranslation struct {
	Lang     string   `json:"lang"`
	Code     string   `json:"code"`
	LangCode string   `json:"lang_code"`
	Word     string   `json:"word"`
	Tags     []string `json:"tags"`
}

// openWiktionaryStream opens r, uncompressing gzip when magic bytes match,
// and bounds total unpacked bytes by unpackedLimit when > 0.
func openWiktionaryStream(r io.Reader, unpackedLimit int64) (io.Reader, func(), error) {
	br := bufio.NewReaderSize(r, 256*1024)
	magic, err := br.Peek(2)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, bufio.ErrBufferFull) {
		return nil, func() {}, fmt.Errorf("%w: %v", ErrNotWiktionary, err)
	}
	var src io.Reader = br
	cleanup := func() {}
	if len(magic) == 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return nil, func() {}, fmt.Errorf("%w: gzip: %v", ErrNotWiktionary, err)
		}
		cleanup = func() { _ = gz.Close() }
		src = gz
	}
	if unpackedLimit > 0 {
		src = &cappedReader{r: src, left: unpackedLimit}
	}
	return src, cleanup, nil
}

type cappedReader struct {
	r    io.Reader
	left int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.left <= 0 {
		var one [1]byte
		n, err := c.r.Read(one[:])
		if n > 0 {
			return 0, ErrWiktionaryTooLarge
		}
		if err == nil {
			return 0, ErrWiktionaryTooLarge
		}
		return 0, err
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}

// readJSONLine reads the next non-empty trimmed JSONL line, supporting lines
// well above bufio.Scanner's default token limit.
func readJSONLine(br *bufio.Reader) ([]byte, error) {
	for {
		line, err := br.ReadBytes('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			return line, nil
		}
		if err != nil {
			return nil, err
		}
	}
}

// CheckWiktionary checks that r starts like a Wiktionary JSONL (or .jsonl.gz)
// file and stays within unpackedLimit for what is read.
func CheckWiktionary(r io.Reader, unpackedLimit int64) error {
	src, closeStream, err := openWiktionaryStream(r, unpackedLimit)
	if err != nil {
		return err
	}
	defer closeStream()

	br := bufio.NewReaderSize(src, 64*1024)
	for checked := 0; checked < 50; checked++ {
		line, err := readJSONLine(br)
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%w: empty", ErrNotWiktionary)
		}
		if errors.Is(err, ErrWiktionaryTooLarge) {
			return ErrWiktionaryTooLarge
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrNotWiktionary, err)
		}
		if line[0] != '{' {
			return ErrNotWiktionary
		}
		var e rawWiktEntry
		if err := json.Unmarshal(line, &e); err != nil {
			return fmt.Errorf("%w: %v", ErrNotWiktionary, err)
		}
		if strings.TrimSpace(e.Word) != "" {
			return nil
		}
		if strings.TrimSpace(e.Redirect) == "" {
			return ErrNotWiktionary
		}
	}
	return ErrNotWiktionary
}

// ReadWiktionary streams a Wiktionary JSONL (or .jsonl.gz) source, filters for
// lang_code == "en", prunes to the fields Keine uses, and invokes visit.
func ReadWiktionary(r io.Reader, unpackedLimit int64, visit func(WiktionaryRecord) error) error {
	src, closeStream, err := openWiktionaryStream(r, unpackedLimit)
	if err != nil {
		return err
	}
	defer closeStream()

	br := bufio.NewReaderSize(src, 256*1024)
	for {
		line, err := readJSONLine(br)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if errors.Is(err, ErrWiktionaryTooLarge) {
			return ErrWiktionaryTooLarge
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrNotWiktionary, err)
		}
		if line[0] != '{' {
			return ErrNotWiktionary
		}
		var raw rawWiktEntry
		if err := json.Unmarshal(line, &raw); err != nil {
			return fmt.Errorf("%w: %v", ErrNotWiktionary, err)
		}
		rec, keep := pruneWiktionary(raw)
		if !keep {
			continue
		}
		if err := visit(rec); err != nil {
			return err
		}
	}
}

func pruneWiktionary(raw rawWiktEntry) (WiktionaryRecord, bool) {
	if raw.LangCode != "en" {
		return WiktionaryRecord{}, false
	}
	word := strings.TrimSpace(raw.Word)
	if word == "" || raw.POS == "hard-redirect" || raw.POS == "soft-redirect" {
		return WiktionaryRecord{}, false
	}
	rec := WiktionaryRecord{
		Word:      word,
		SW:        strip(word),
		POS:       normalizeWiktPOS(raw.POS),
		Phonetics: extractWiktPhonetics(raw.Sounds),
	}
	var formTargets []string
	rec.Forms, formTargets = extractWiktForms(word, raw.Forms)
	rec.FormLinks = formTargets

	var translations []string
	seenTr := map[string]bool{}
	addTr := func(trs []rawWiktTranslation) {
		for _, tr := range trs {
			if w, ok := parseMandarinTranslation(tr); ok && !seenTr[w] {
				seenTr[w] = true
				translations = append(translations, w)
			}
		}
	}
	addTr(raw.Translations)

	seenGloss := map[string]bool{}
	formOnlyCount := 0
	realSenseCount := 0
	var formOfLemmas []string
	seenLemma := map[string]bool{}
	for _, s := range raw.Senses {
		addTr(s.Translations)
		isFormOf := len(s.FormOf) > 0 || hasTagFold(s.Tags, "form-of")
		if isFormOf {
			formOnlyCount++
			for _, fo := range s.FormOf {
				if lw := Normal(fo.Word); lw != "" && lw != strings.ToLower(word) && !seenLemma[lw] {
					seenLemma[lw] = true
					formOfLemmas = append(formOfLemmas, lw)
				}
			}
		} else {
			realSenseCount++
		}
		if len(s.Glosses) > 0 {
			g := strings.TrimSpace(s.Glosses[len(s.Glosses)-1])
			if g != "" && !seenGloss[g] {
				seenGloss[g] = true
				rec.Glosses = append(rec.Glosses, g)
			}
		}
	}
	rec.Translations = translations
	rec.FormOfLemmas = formOfLemmas
	rec.FormOnly = realSenseCount == 0 && formOnlyCount > 0

	if len(rec.Glosses) == 0 && len(rec.Translations) == 0 {
		return WiktionaryRecord{}, false
	}
	return rec, true
}

var wiktPOSMap = map[string]string{
	"noun":        "n.",
	"verb":        "v.",
	"adj":         "adj.",
	"adv":         "adv.",
	"prep":        "prep.",
	"conj":        "conj.",
	"pron":        "pron.",
	"det":         "det.",
	"article":     "art.",
	"intj":        "int.",
	"num":         "num.",
	"name":        "prop.",
	"phrase":      "",
	"prep_phrase": "",
}

func normalizeWiktPOS(pos string) string {
	p := strings.ToLower(strings.TrimSpace(pos))
	if mapped, ok := wiktPOSMap[p]; ok {
		return mapped
	}
	return p
}

func extractWiktPhonetics(sounds []rawWiktSound) []Phonetic {
	var out []Phonetic
	seen := map[Phonetic]bool{}
	for _, s := range sounds {
		sym := cleanIPA(s.IPA)
		if sym == "" {
			continue
		}
		uk := hasAnyTagFold(s.Tags, "uk", "received-pronunciation", "british", "england")
		us := hasAnyTagFold(s.Tags, "us", "general-american", "american", "ga")
		region := ""
		switch {
		case uk && !us:
			region = "uk"
		case us && !uk:
			region = "us"
		case !uk && !us && hasNonRegionDialectTag(s.Tags):
			continue
		}
		p := Phonetic{Region: region, Symbol: sym}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}

func cleanIPA(ipa string) string {
	s := strings.TrimSpace(ipa)
	s = strings.Trim(s, "/")
	if len(s) >= 2 && s[0] == '[' && s[len(s)-1] == ']' {
		s = s[1 : len(s)-1]
	}
	return strings.TrimSpace(s)
}

func hasNonRegionDialectTag(tags []string) bool {
	for _, t := range tags {
		switch strings.ToLower(t) {
		case "australia", "new-zealand", "canada", "scotland", "ireland", "south-africa", "india", "singapore", "wales", "mle", "cockney":
			return true
		}
	}
	return false
}

var skipFormTags = map[string]bool{
	"obsolete":                true,
	"alternative":             true,
	"archaic":                 true,
	"table-tags":              true,
	"no-table-tags":           true,
	"inflection-template":     true,
	"canonical":               true,
	"error-unrecognized-form": true,
}

var wiktFormOrder = []string{"过去式", "过去分词", "现在分词", "第三人称单数", "复数", "比较级", "最高级"}

func extractWiktForms(word string, forms []rawWiktForm) ([]WiktionaryForm, []string) {
	byLabel := map[string][]string{}
	seenWord := map[string]map[string]bool{}
	var links []string
	seenLinks := map[string]bool{}
	lowerWord := strings.ToLower(word)

	for _, f := range forms {
		fw := strings.TrimSpace(f.Form)
		if fw == "" || fw == "-" || fw == "—" || strings.HasPrefix(fw, "*") || strings.HasPrefix(fw, "+") || strings.ContainsAny(fw, "\n\r") {
			continue
		}
		if strings.EqualFold(fw, word) {
			continue
		}
		if hasSkippedFormTag(f.Tags) {
			continue
		}
		label := wiktFormLabel(f.Tags)
		if label == "" {
			continue
		}
		if seenWord[label] == nil {
			seenWord[label] = map[string]bool{}
		}
		if !seenWord[label][fw] {
			seenWord[label][fw] = true
			byLabel[label] = append(byLabel[label], fw)
		}
		nf := Normal(fw)
		if nf != "" && nf != lowerWord && !strings.Contains(nf, " ") && !seenLinks[nf] {
			seenLinks[nf] = true
			links = append(links, nf)
		}
	}

	var out []WiktionaryForm
	for _, label := range wiktFormOrder {
		if ws := byLabel[label]; len(ws) > 0 {
			out = append(out, WiktionaryForm{Label: label, Words: ws})
		}
	}
	return out, links
}

func hasSkippedFormTag(tags []string) bool {
	for _, t := range tags {
		if skipFormTags[strings.ToLower(t)] {
			return true
		}
	}
	return false
}

func wiktFormLabel(tags []string) string {
	has := func(want string) bool { return hasTagFold(tags, want) }
	switch {
	case has("past-participle") || (has("past") && has("participle")):
		return "过去分词"
	case has("past"):
		return "过去式"
	case has("present-participle") || (has("present") && has("participle")):
		return "现在分词"
	case has("third-person") && has("singular"):
		return "第三人称单数"
	case has("plural"):
		return "复数"
	case has("comparative"):
		return "比较级"
	case has("superlative"):
		return "最高级"
	default:
		return ""
	}
}

var acceptedChineseCodes = map[string]bool{
	"zh":       true,
	"cmn":      true,
	"zh-cn":    true,
	"zh-hans":  true,
	"cmn-hans": true,
	"zh-sg":    true,
}

var blockedChineseMarkers = []string{
	"dungan", "cantonese", "yue", "hokkien", "min-nan", "min nan",
	"min-dong", "min dong", "min-bei", "min-zhong", "pu-xian",
	"teochew", "taiwanese", "hainanese", "hakka", "wu", "shanghainese",
	"gan", "xiang", "jin", "huizhou", "pinghua", "sichuanese",
	"classical-chinese", "classical chinese", "literary-chinese", "literary chinese",
	"taishanese", "amoy", "xiamen", "zhangzhou", "quanzhou", "fuzhou",
	"suzhou", "hangzhou", "wenzhou", "changsha", "nanchang", "meixian",
	"northeastern-mandarin", "southwestern-mandarin", "central-plains-mandarin",
	"jianghuai-mandarin", "jiao-liao-mandarin", "lan-yin-mandarin",
}

func parseMandarinTranslation(tr rawWiktTranslation) (string, bool) {
	code := strings.ToLower(strings.TrimSpace(tr.LangCode))
	if code == "" {
		code = strings.ToLower(strings.TrimSpace(tr.Code))
	}
	if !acceptedChineseCodes[code] {
		return "", false
	}
	lang := strings.ToLower(strings.TrimSpace(tr.Lang))
	for _, bad := range blockedChineseMarkers {
		if lang != "" && strings.Contains(lang, bad) {
			return "", false
		}
	}
	for _, t := range tr.Tags {
		lt := strings.ToLower(strings.TrimSpace(t))
		for _, bad := range blockedChineseMarkers {
			if lt == bad || strings.Contains(lt, "dungan") {
				return "", false
			}
		}
	}
	w := strings.TrimSpace(tr.Word)
	if w == "" || containsCyrillic(w) {
		return "", false
	}
	if left, right, ok := strings.Cut(w, "/"); ok {
		left, right = strings.TrimSpace(left), strings.TrimSpace(right)
		if right != "" && (strings.Contains(w, " /") || strings.Contains(w, "/ ") || (containsHan(left) && containsHan(right))) {
			w = right
		}
	}
	w = strings.TrimSpace(w)
	if w == "" || w == "-" {
		return "", false
	}
	return w, true
}

func containsCyrillic(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return true
		}
	}
	return false
}

func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func hasTagFold(tags []string, want string) bool {
	return slices.ContainsFunc(tags, func(t string) bool {
		return strings.EqualFold(t, want)
	})
}

func hasAnyTagFold(tags []string, wants ...string) bool {
	for _, w := range wants {
		if hasTagFold(tags, w) {
			return true
		}
	}
	return false
}

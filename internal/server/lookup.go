package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/credits"
	"github.com/Bank5y/keine/internal/dict"
	"github.com/Bank5y/keine/internal/lookup"
)

// Selection translation (#258), on the path the reader chose (#276): the
// local dictionaries (ECDICT first, then Wiktionary #279), free; or the
// translation model, at the reader's cost, falling back to the local
// dictionaries when it cannot answer.

// defaultDictionaryURL is where ECDICT's CSV and lemma list are fetched
// from: the repository at its 1.0.28 release.
const defaultDictionaryURL = "https://raw.githubusercontent.com/skywind3000/ECDICT/1.0.28/"

// defaultWiktionaryURL is where English Wiktionary's JSONL dump is fetched
// from: kaikki.org's wiktextract raw data (.jsonl.gz).
const defaultWiktionaryURL = "https://kaikki.org/dictionary/raw-wiktextract-data.jsonl.gz"

// maxSelection caps what a selection sent to be looked up may be.
const maxSelection = 2000

// maxDictionaryUpload caps an uploaded ECDICT file (ecdict.csv is 63 MB).
const maxDictionaryUpload = 512 << 20

const (
	defaultWiktionaryUpload   int64 = 4 << 30
	defaultWiktionaryUnpacked int64 = 32 << 30
)

type wiktionaryFillTarget struct{ store *dict.Store }

func (t wiktionaryFillTarget) Begin(ctx context.Context) error {
	return t.store.BeginWiktionary(ctx)
}

func (t wiktionaryFillTarget) Fail(ctx context.Context, why string) error {
	return t.store.FailWiktionary(ctx, why)
}

func (s *Server) wiktionaryUploadLimit() int64 {
	if s.opts.MaxWiktionaryUploadBytes > 0 {
		return s.opts.MaxWiktionaryUploadBytes
	}
	return defaultWiktionaryUpload
}

func (s *Server) wiktionaryUnpackedLimit() int64 {
	if s.opts.MaxWiktionaryUnpackedBytes > 0 {
		return s.opts.MaxWiktionaryUnpackedBytes
	}
	return defaultWiktionaryUnpacked
}

func (s *Server) dictionaryState(w http.ResponseWriter, r *http.Request) {
	s.writeDictState(w, r, s.dict.State)
}

func (s *Server) wiktionaryState(w http.ResponseWriter, r *http.Request) {
	s.writeDictState(w, r, s.dict.WiktionaryState)
}

func (s *Server) writeDictState(w http.ResponseWriter, r *http.Request, get func(context.Context) (dict.State, error)) {
	st, err := get(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

// downloadDictionary fetches ECDICT and imports it, in the background.
func (s *Server) downloadDictionary(w http.ResponseWriter, r *http.Request) {
	s.fillDictionary(w, r, "下载或导入词典时出错", s.fetchDictionary)
}

// downloadWiktionary fetches English Wiktionary and imports it, in the background.
func (s *Server) downloadWiktionary(w http.ResponseWriter, r *http.Request) {
	s.fillWiktionary(w, r, "下载或导入 Wiktionary 时出错", s.fetchWiktionary)
}

func (s *Server) dictionaryLimit() int64 {
	if s.opts.MaxUploadBytes > 0 && s.opts.MaxUploadBytes < maxDictionaryUpload {
		return s.opts.MaxUploadBytes
	}
	return maxDictionaryUpload
}

// uploadDictionary imports ECDICT uploaded by hand, where the server
// cannot reach GitHub: ecdict.csv (or a .zip / .tar.gz source archive
// containing it) as the form's "entries" file, and lemma.en.txt, if at
// hand, as its "lemmas".
func (s *Server) uploadDictionary(w http.ResponseWriter, r *http.Request) {
	limit := s.dictionaryLimit()
	r.Body = http.MaxBytesReader(w, r.Body, limit+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "请以 multipart 表单上传词典")
		return
	}
	files := map[string]*os.File{}
	owned := false // the import, once begun, closes the files
	defer func() {
		if !owned {
			for _, f := range files {
				f.Close()
			}
		}
	}()
	var entriesFilename string
	var uploaded int64
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if !writeDictionaryUploadError(w, r, err) {
			return
		}
		name := part.FormName()
		if (name != "entries" && name != "lemmas") || files[name] != nil {
			continue
		}
		f, err := os.CreateTemp("", "keine-ecdict-*")
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		os.Remove(f.Name())
		files[name] = f
		n, err := io.Copy(f, io.LimitReader(part, limit+1-uploaded))
		if !writeDictionaryUploadError(w, r, err) {
			return
		}
		uploaded += n
		if uploaded > limit {
			writeError(w, http.StatusRequestEntityTooLarge, "dictionary_too_large", "词典文件超过了大小上限")
			return
		}
		if name == "entries" {
			entriesFilename = part.FileName()
		}
	}
	if files["entries"] == nil {
		writeError(w, http.StatusBadRequest, "bad_dictionary", "缺少词典文件 ecdict.csv")
		return
	}
	extEntries, extLemmas, unpacked, err := dict.UnpackUpload(files["entries"], entriesFilename, limit)
	if !writeDictionaryUploadError(w, r, err) {
		return
	}
	if unpacked {
		_ = files["entries"].Close()
		files["entries"] = extEntries
		if extLemmas != nil {
			if files["lemmas"] == nil {
				files["lemmas"] = extLemmas
			} else {
				_ = extLemmas.Close()
			}
		}
	}
	entries := files["entries"]
	for _, f := range files {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			writeInternal(w, r, err)
			return
		}
	}
	if !writeDictionaryUploadError(w, r, dict.CheckEntries(entries)) {
		return
	}
	if _, err := entries.Seek(0, io.SeekStart); err != nil {
		writeInternal(w, r, err)
		return
	}
	owned = s.fillDictionary(w, r, "导入词典时出错", func(ctx context.Context) error {
		for _, f := range files {
			defer f.Close()
		}
		var lemmas io.Reader = strings.NewReader("")
		if f := files["lemmas"]; f != nil {
			lemmas = f
		}
		return s.importDictionary(ctx, entries, lemmas)
	})
}

// uploadWiktionary imports Wiktionary JSONL (or .jsonl.gz) uploaded by hand.
func (s *Server) uploadWiktionary(w http.ResponseWriter, r *http.Request) {
	limit := s.wiktionaryUploadLimit()
	r.Body = http.MaxBytesReader(w, r.Body, limit+1<<20)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "请以 multipart 表单上传词典")
		return
	}
	var file *os.File
	fileName := "wiktionary.jsonl"
	owned := false
	defer func() {
		if !owned && file != nil {
			file.Close()
		}
	}()
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if !writeDictionaryUploadError(w, r, err) {
			return
		}
		name := part.FormName()
		if (name != "file" && name != "entries") || file != nil {
			continue
		}
		if fn := strings.TrimSpace(part.FileName()); fn != "" {
			fileName = path.Base(fn)
		}
		f, err := os.CreateTemp("", "keine-wikt-*")
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		os.Remove(f.Name())
		file = f
		n, err := io.Copy(f, io.LimitReader(part, limit+1))
		if !writeDictionaryUploadError(w, r, err) {
			return
		}
		if n > limit {
			writeError(w, http.StatusRequestEntityTooLarge, "dictionary_too_large", "词典文件超过了大小上限")
			return
		}
	}
	if file == nil {
		writeError(w, http.StatusBadRequest, "bad_dictionary", "缺少 Wiktionary 词典文件（.jsonl 或 .jsonl.gz）")
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		writeInternal(w, r, err)
		return
	}
	if !writeDictionaryUploadError(w, r, dict.CheckWiktionary(file, s.wiktionaryUnpackedLimit())) {
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		writeInternal(w, r, err)
		return
	}
	owned = s.fillWiktionary(w, r, "导入 Wiktionary 时出错", func(ctx context.Context) error {
		defer file.Close()
		return s.importWiktionary(ctx, fileName, file)
	})
}

// writeDictionaryUploadError answers the errors of receiving an
// uploaded dictionary; true when there was none.
func writeDictionaryUploadError(w http.ResponseWriter, r *http.Request, err error) bool {
	var tooBig *http.MaxBytesError
	switch {
	case err == nil:
		return true
	case errors.Is(err, dict.ErrNotECDICT):
		writeError(w, http.StatusBadRequest, "bad_dictionary", "这不是 ECDICT 的 ecdict.csv：表头缺少 word、phonetic、translation、exchange、tag 等列")
	case errors.Is(err, dict.ErrNotWiktionary):
		writeError(w, http.StatusBadRequest, "bad_dictionary", "这不是有效的 Wiktionary JSONL 词典文件（支持 .jsonl 或 .jsonl.gz）")
	case errors.Is(err, dict.ErrWiktionaryTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "dictionary_too_large", "词典文件解压后超过了大小上限")
	case errors.Is(err, dict.ErrMissingECDICTCSV):
		writeError(w, http.StatusBadRequest, "bad_dictionary", "压缩包中缺少 ecdict.csv，请上传 ECDICT GitHub Release 页面的 Source code (zip) 或 Source code (tar.gz) 源码包")
	case errors.Is(err, dict.ErrBadArchive):
		writeError(w, http.StatusBadRequest, "bad_dictionary", "无法读取词典压缩包，请确认上传的是有效的 .zip 或 .tar.gz 源码包")
	case errors.Is(err, dict.ErrArchiveTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "dictionary_too_large", "词典压缩包解压后超过了大小上限")
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "dictionary_too_large", "词典文件超过了大小上限")
	default:
		slog.Warn("dictionary upload interrupted", "err", err)
		writeError(w, http.StatusBadRequest, "upload_failed", "上传中断，请重试")
	}
	return false
}

// fillDictionary marks the dictionary busy and fills it by fill, in the
// background, answering with its state; false (answered) when it could
// not begin. A failure is told by why.
func (s *Server) fillDictionary(w http.ResponseWriter, r *http.Request, why string, fill func(context.Context) error) bool {
	return s.fillAsync(w, r, dictFillTarget{
		target:   s.dict,
		busyCode: "dictionary_busy",
		busyMsg:  "词典正在下载或导入",
		logLabel: "dictionary not filled",
		why:      why,
		respond:  s.dictionaryState,
	}, fill)
}

func (s *Server) fillWiktionary(w http.ResponseWriter, r *http.Request, why string, fill func(context.Context) error) bool {
	return s.fillAsync(w, r, dictFillTarget{
		target:   wiktionaryFillTarget{s.dict},
		busyCode: "dictionary_busy",
		busyMsg:  "词典正在下载或导入",
		logLabel: "dictionary not filled",
		why:      why,
		respond:  s.wiktionaryState,
	}, fill)
}

type asyncFillTarget interface {
	Begin(context.Context) error
	Fail(context.Context, string) error
}

type dictFillTarget struct {
	target   asyncFillTarget
	busyCode string
	busyMsg  string
	logLabel string
	why      string
	respond  http.HandlerFunc
}

func (s *Server) fillAsync(
	w http.ResponseWriter,
	r *http.Request,
	spec dictFillTarget,
	fill func(context.Context) error,
) bool {
	switch err := spec.target.Begin(r.Context()); {
	case errors.Is(err, dict.ErrBusy):
		writeError(w, http.StatusConflict, spec.busyCode, spec.busyMsg)
		return false
	case err != nil:
		writeInternal(w, r, err)
		return false
	}
	s.building.Add(1)
	go func() {
		defer s.building.Done()
		ctx := s.buildCtx
		if err := fill(ctx); err != nil {
			slog.Warn(spec.logLabel, "err", err)
			msg := spec.why
			switch {
			case ctx.Err() != nil:
				msg = "被服务重启打断了"
			case errors.Is(err, dict.ErrWiktionaryTooLarge):
				msg = "词典文件解压后超过了大小上限"
			case errors.Is(err, dict.ErrNotWiktionary):
				msg = "文件不是有效的 Wiktionary JSONL 词典"
			}
			_ = spec.target.Fail(context.WithoutCancel(ctx), msg)
		}
	}()
	spec.respond(w, r)
	return true
}

// tempFile copies r to a temporary file, gone once closed, and rewinds it.
func tempFile(r io.Reader) (*os.File, error) {
	f, err := os.CreateTemp("", "keine-dict-*")
	if err != nil {
		return nil, err
	}
	os.Remove(f.Name())
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// importDictionary imports entries (ECDICT's CSV) and lemmas, telling
// how far the import has read.
func (s *Server) importDictionary(ctx context.Context, entries *os.File, lemmas io.Reader) error {
	fi, err := entries.Stat()
	if err != nil {
		return err
	}
	return s.dict.Import(ctx, s.dict.Track("import", "ecdict.csv", fi.Size(), entries), lemmas)
}

func (s *Server) importWiktionary(ctx context.Context, fileName string, entries *os.File) error {
	fi, err := entries.Stat()
	if err != nil {
		return err
	}
	return s.dict.ImportWiktionary(ctx, s.dict.TrackWiktionary("import", fileName, fi.Size(), entries), s.wiktionaryUnpackedLimit())
}

// fetchTrackedTemp downloads url into an unlinked temp file, reporting byte
// progress through track and capping the response body at limit bytes.
func fetchTrackedTemp(ctx context.Context, url, name string, limit int64, track func(total int64, r io.Reader) io.Reader) (*os.File, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	// uncompressed, so the response tells its length for the progress
	// (Go drops it when it unzips a gzipped body)
	req.Header.Set("Accept-Encoding", "identity")
	client := &http.Client{Transport: &http.Transport{ResponseHeaderTimeout: 60 * time.Second}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", name, resp.Status)
	}
	body := io.Reader(resp.Body)
	if track != nil {
		body = track(resp.ContentLength, body)
	}
	if limit > 0 {
		body = io.LimitReader(body, limit+1)
	}
	f, err := tempFile(body)
	if err != nil {
		return nil, err
	}
	if limit > 0 {
		if fi, err := f.Stat(); err == nil && fi.Size() > limit {
			f.Close()
			return nil, dict.ErrArchiveTooLarge
		}
	}
	return f, nil
}

func (s *Server) fetchDictionary(ctx context.Context) error {
	base := s.opts.DictionaryURL
	if base == "" {
		base = defaultDictionaryURL
	}
	// each file is downloaded whole before the import, which then holds
	// the dictionary's tables only as long as it reads local files
	get := func(name string) (*os.File, error) {
		return fetchTrackedTemp(ctx, base+name, name, 0, func(total int64, r io.Reader) io.Reader {
			return s.dict.Track("download", name, total, r)
		})
	}
	lemmas, err := get("lemma.en.txt")
	if err != nil {
		return err
	}
	defer lemmas.Close()
	entries, err := get("ecdict.csv")
	if err != nil {
		return err
	}
	defer entries.Close()
	return s.importDictionary(ctx, entries, lemmas)
}

func (s *Server) fetchWiktionary(ctx context.Context) error {
	rawURL := s.opts.WiktionaryURL
	if rawURL == "" {
		rawURL = defaultWiktionaryURL
	}
	if strings.HasSuffix(rawURL, "/") {
		rawURL += "raw-wiktextract-data.jsonl.gz"
	}
	name := "wiktionary.jsonl.gz"
	if u, err := url.Parse(rawURL); err == nil {
		if base := path.Base(u.Path); base != "" && base != "/" && base != "." {
			name = base
		}
	}
	entries, err := fetchTrackedTemp(ctx, rawURL, name, 0, func(total int64, r io.Reader) io.Reader {
		return s.dict.TrackWiktionary("download", name, total, r)
	})
	if err != nil {
		return err
	}
	defer entries.Close()
	return s.importWiktionary(ctx, name, entries)
}

type lookupRequest struct {
	Text     string `json:"text"`
	Sentence string `json:"sentence"`
}

func (s *Server) readLookup(w http.ResponseWriter, r *http.Request) (string, lookupRequest, bool) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return "", lookupRequest{}, false
	}
	var in lookupRequest
	if !readJSON(w, r, &in) {
		return "", in, false
	}
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" || len([]rune(in.Text)) > maxSelection || len([]rune(in.Sentence)) > 4*maxSelection {
		writeError(w, http.StatusBadRequest, "bad_selection", "选中的文字太长或为空")
		return "", in, false
	}
	d, err := s.papers.Get(r.Context(), currentUser(r).ID, id)
	if !writePaperError(w, r, err) {
		return "", in, false
	}
	return d.Title, in, true
}

// lookUp tells a selection on the reader's path (#276, #278): a word or
// phrase explained by the model on the AI path, at the reader's cost, or
// translated directly via the reader's external API on the API path, in
// either case falling back to the dictionary's entry when it cannot
// answer (and why); on the dictionary path, the dictionary's alone, free.
// A sentence is only classified: its translation is asked for apart, once
// the card knows the full translation lacks it.
func (s *Server) lookUp(w http.ResponseWriter, r *http.Request) {
	title, in, ok := s.readLookup(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	mode, err := s.lookupModes.Of(ctx, viewer.ID)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	kind := dict.Classify(in.Text)
	if kind == dict.Sentence {
		writeJSON(w, http.StatusOK, s.untold(ctx, kind, nil))
		return
	}
	var fallback *lookup.Fallback
	switch mode {
	case lookup.ModeAI:
		var told lookup.Result
		sel := assistant.SelectionInput{PaperTitle: title, Text: in.Text, Sentence: in.Sentence}
		fallback, err = s.onTranslationModel(ctx, viewer.ID, sel.Messages(assistant.SelectionExplanationPrompt), func(run assistant.Run) (assistant.Meta, error) {
			res, meta, err := assistant.ExplainSelection(ctx, run, sel, string(kind))
			told = res
			return meta, err
		})
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		if fallback == nil {
			writeJSON(w, http.StatusOK, told)
			return
		}
	case lookup.ModeAPI:
		told, fb, err := s.translateSelectionAPI(ctx, viewer.ID, kind, dict.Shown(in.Text))
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		if fb == nil {
			writeJSON(w, http.StatusOK, told)
			return
		}
		fallback = fb
	}
	ecdictReady := s.dict.Ready(ctx)
	wiktReady := s.dict.WiktionaryReady(ctx)
	wordnetReady := s.wordnet.Ready(ctx)
	res := lookup.Result{
		Source:          lookup.SourceDict,
		Kind:            string(kind),
		DictionaryReady: ecdictReady || wiktReady || wordnetReady,
		Fallback:        fallback,
	}
	if ecdictReady {
		e, found, err := s.dict.Look(ctx, in.Text)
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		if found {
			res = lookup.FromEntry(e)
			res.DictionaryReady = true
			res.Fallback = fallback
		}
	}
	if !res.Found && wiktReady {
		we, found, err := s.dict.LookWiktionary(ctx, in.Text)
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		if found {
			res = lookup.FromWiktionary(we)
			res.DictionaryReady = true
			res.Fallback = fallback
		}
	}
	if wordnetReady {
		if res.Found {
			target := res.Lemma
			if target == "" {
				target = res.Headword
			}
			rels, err := s.wordnet.Relations(ctx, target)
			if err != nil {
				writeInternal(w, r, err)
				return
			}
			res = lookup.WithWordNetRelations(res, rels)
		} else {
			we, found, err := s.wordnet.Look(ctx, in.Text)
			if err != nil {
				writeInternal(w, r, err)
				return
			}
			if found {
				res = lookup.FromWordNet(we)
				res.Fallback = fallback
			}
		}
	}
	writeJSON(w, http.StatusOK, res)
}

// untold is a selection of the kind with nothing told of it, on the
// dictionary path or fallen back to it.
func (s *Server) untold(ctx context.Context, kind dict.Kind, fallback *lookup.Fallback) lookup.Result {
	return lookup.Result{Source: lookup.SourceDict, Kind: string(kind), DictionaryReady: s.dictionaryReady(ctx), Fallback: fallback}
}

func (s *Server) dictionaryReady(ctx context.Context) bool {
	return s.dict.Ready(ctx) || s.dict.WiktionaryReady(ctx) || s.wordnet.Ready(ctx)
}

// onTranslationModel makes call on the reader's translation model (their
// own, else the site's), once they can afford the messages, and records
// its run. A fallback says why the model could not answer; an error is
// the server's own failure.
func (s *Server) onTranslationModel(ctx context.Context, user int64, msgs []assistant.Message, call func(assistant.Run) (assistant.Meta, error)) (*lookup.Fallback, error) {
	fallBack := func(reason lookup.Reason) (*lookup.Fallback, error) {
		return &lookup.Fallback{From: lookup.SourceAI, Reason: reason}, nil
	}
	turn, err := s.translationTurn(ctx, &user)
	switch {
	case errors.Is(err, assistant.ErrAssistantUnavailable):
		return fallBack(lookup.ReasonUnavailable)
	case errors.Is(err, assistant.ErrOwnKeyUnreadable):
		return fallBack(lookup.ReasonOwnError)
	case err != nil:
		return nil, err
	}
	if assistant.EstimateMessages(msgs) > assistant.LimitsOf(turn).Input {
		return fallBack(lookup.ReasonError)
	}
	if !turn.Own {
		var short *credits.InsufficientError
		err := s.credits.Afford(ctx, user, credits.Estimate(assistant.EstimateMessages(msgs), turn))
		if errors.As(err, &short) {
			return fallBack(lookup.ReasonCredits)
		}
		if err != nil {
			return nil, err
		}
	}
	meta, err := call(assistant.Run{Turn: turn, Now: s.opts.Now, Deadline: s.opts.RunDeadline})
	s.recordRun(ctx, user, assistant.TurnTranslation, turn, meta)
	if err != nil {
		runFailure(ctx, "selection translation", err)
		if turn.Own {
			// the reader's own model failed: never the site's instead
			return fallBack(lookup.ReasonOwnError)
		}
		return fallBack(lookup.ReasonError)
	}
	return nil, nil
}

// translateSelection translates a sentence, or the sentence of a word, on
// the AI or external API path; when it cannot, the result says why and
// holds no translation.
func (s *Server) translateSelection(w http.ResponseWriter, r *http.Request) {
	title, in, ok := s.readLookup(w, r)
	if !ok {
		return
	}
	ctx, viewer := r.Context(), currentUser(r)
	mode, err := s.canTranslatePath(ctx, viewer.ID)
	if !writeLookupError(w, r, err) {
		return
	}
	if mode == lookup.ModeAPI {
		res, fb, err := s.translateSelectionAPI(ctx, viewer.ID, dict.Sentence, in.Text)
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		if fb != nil {
			res = s.untold(ctx, dict.Sentence, fb)
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	res := lookup.Result{Source: lookup.SourceAI, Credit: lookup.CreditAI, Kind: string(dict.Sentence), Found: true}
	sel := assistant.SelectionInput{PaperTitle: title, Text: in.Text, Sentence: in.Sentence}
	fallback, err := s.onTranslationModel(ctx, viewer.ID, sel.Messages(assistant.SelectionTranslationPrompt), func(run assistant.Run) (assistant.Meta, error) {
		text, meta, err := assistant.TranslateSelection(ctx, run, sel)
		res.Translation = text
		return meta, err
	})
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	if fallback != nil {
		res = s.untold(ctx, dict.Sentence, fallback)
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) translateSelectionAPI(ctx context.Context, userID int64, kind dict.Kind, text string) (lookup.Result, *lookup.Fallback, error) {
	tr, err := s.translationAPIs.TranslatorFor(ctx, userID)
	if err != nil {
		var te *lookup.TranslateError
		if errors.As(err, &te) {
			return lookup.Result{}, &lookup.Fallback{From: lookup.SourceAPI, Reason: te.Reason}, nil
		}
		return lookup.Result{}, nil, err
	}
	translated, err := tr.Translate(ctx, text)
	if err != nil {
		slog.Warn("api selection translation failed", "provider", tr.Provider(), "err", err)
		return lookup.Result{}, &lookup.Fallback{From: lookup.SourceAPI, Reason: lookup.ErrorReason(err)}, nil
	}
	if strings.TrimSpace(translated) == "" {
		return lookup.Result{}, &lookup.Fallback{From: lookup.SourceAPI, Reason: lookup.ReasonError}, nil
	}
	res := lookup.Result{
		Source:          lookup.SourceAPI,
		Credit:          tr.Provider().DisplayName(),
		Kind:            string(kind),
		Found:           true,
		DictionaryReady: s.dictionaryReady(ctx),
		Translation:     translated,
	}
	if kind != dict.Sentence {
		res.Headword = text
	}
	return res, nil, nil
}

// canTranslatePath allows ModeAI and ModeAPI (#276, #278), rejecting
// ModeDict with lookup.ErrDictPath.
func (s *Server) canTranslatePath(ctx context.Context, user int64) (lookup.Mode, error) {
	mode, err := s.lookupModes.Of(ctx, user)
	if err == nil && mode == lookup.ModeDict {
		err = lookup.ErrDictPath
	}
	return mode, err
}

// writeLookupError answers a lookup path error; it returns true for none.
func writeLookupError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, lookup.ErrBadMode):
		writeError(w, http.StatusBadRequest, "bad_lookup_mode", "没有这种划词与翻译方式")
	case errors.Is(err, lookup.ErrDictPath):
		writeError(w, http.StatusConflict, "lookup_ai_off", "这在普通路径下不可用：在「我的」里把划词与翻译切到 AI 释义或外接翻译 API 后可用")
	default:
		writeInternal(w, r, err)
	}
	return false
}

// setLookupMode switches the reader's selection translation path.
func (s *Server) setLookupMode(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Mode lookup.Mode `json:"mode"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !writeLookupError(w, r, s.lookupModes.Set(r.Context(), currentUser(r).ID, in.Mode)) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"mode": in.Mode})
}

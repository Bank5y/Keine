package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/credits"
	"github.com/Bank5y/keine/internal/dict"
	"github.com/Bank5y/keine/internal/lookup"
)

// Selection translation (#258), on the path the reader chose (#276): the
// local dictionary (ECDICT), free; or the translation model, at the
// reader's cost, falling back to the dictionary when it cannot answer.

// defaultDictionaryURL is where ECDICT's CSV and lemma list are fetched
// from: the repository at its 1.0.28 release.
const defaultDictionaryURL = "https://raw.githubusercontent.com/skywind3000/ECDICT/1.0.28/"

// maxSelection caps what a selection sent to be looked up may be.
const maxSelection = 2000

func (s *Server) dictionaryState(w http.ResponseWriter, r *http.Request) {
	st, err := s.dict.State(r.Context())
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

// maxDictionaryUpload caps an uploaded dictionary (ecdict.csv is 63 MB).
const maxDictionaryUpload = 512 << 20

// uploadDictionary imports ECDICT uploaded by hand, where the server
// cannot reach GitHub: ecdict.csv as the form's "entries" file, and
// lemma.en.txt, if at hand, as its "lemmas".
func (s *Server) uploadDictionary(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxDictionaryUpload)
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
		if _, err := io.Copy(f, part); !writeDictionaryUploadError(w, r, err) {
			return
		}
	}
	entries := files["entries"]
	if entries == nil {
		writeError(w, http.StatusBadRequest, "bad_dictionary", "缺少词典文件 ecdict.csv")
		return
	}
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

// writeDictionaryUploadError answers the errors of receiving an
// uploaded dictionary; true when there was none.
func writeDictionaryUploadError(w http.ResponseWriter, r *http.Request, err error) bool {
	var tooBig *http.MaxBytesError
	switch {
	case err == nil:
		return true
	case errors.Is(err, dict.ErrNotECDICT):
		writeError(w, http.StatusBadRequest, "bad_dictionary", "这不是 ECDICT 的 ecdict.csv：表头缺少 word、phonetic、translation、exchange、tag 等列")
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
	switch err := s.dict.Begin(r.Context()); {
	case errors.Is(err, dict.ErrBusy):
		writeError(w, http.StatusConflict, "dictionary_busy", "词典正在下载或导入")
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
			slog.Warn("dictionary not filled", "err", err)
			why := why
			if ctx.Err() != nil {
				why = "被服务重启打断了"
			}
			_ = s.dict.Fail(context.WithoutCancel(ctx), why)
		}
	}()
	s.dictionaryState(w, r)
	return true
}

// tempFile copies r to a temporary file, gone once closed, and rewinds it.
func tempFile(r io.Reader) (*os.File, error) {
	f, err := os.CreateTemp("", "keine-ecdict-*")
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

func (s *Server) fetchDictionary(ctx context.Context) error {
	base := s.opts.DictionaryURL
	if base == "" {
		base = defaultDictionaryURL
	}
	// each file is downloaded whole before the import, which then holds
	// the dictionary's tables only as long as it reads local files
	get := func(name string) (*os.File, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+name, nil)
		if err != nil {
			return nil, err
		}
		// uncompressed, so the response tells its length for the progress
		// (Go drops it when it unzips a gzipped body)
		req.Header.Set("Accept-Encoding", "identity")
		resp, err := (&http.Client{Timeout: 30 * time.Minute}).Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: %s", name, resp.Status)
		}
		return tempFile(s.dict.Track("download", name, resp.ContentLength, resp.Body))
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
	res := s.untold(ctx, kind, fallback)
	if res.DictionaryReady {
		e, found, err := s.dict.Look(ctx, in.Text)
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		if found {
			res = lookup.FromEntry(e)
			res.Fallback = fallback
		}
	}
	writeJSON(w, http.StatusOK, res)
}

// untold is a selection of the kind with nothing told of it, on the
// dictionary path or fallen back to it.
func (s *Server) untold(ctx context.Context, kind dict.Kind, fallback *lookup.Fallback) lookup.Result {
	return lookup.Result{Source: lookup.SourceDict, Kind: string(kind), DictionaryReady: s.dict.Ready(ctx), Fallback: fallback}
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
		DictionaryReady: s.dict.Ready(ctx),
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

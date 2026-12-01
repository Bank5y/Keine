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
)

// Selection translation (#258): a word or phrase looked up in ECDICT,
// locally and free; a sentence, or what the dictionary lacks, on the
// translation model at the reader's cost.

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
	switch err := s.dict.Begin(r.Context()); {
	case errors.Is(err, dict.ErrBusy):
		writeError(w, http.StatusConflict, "dictionary_busy", "词典正在下载")
		return
	case err != nil:
		writeInternal(w, r, err)
		return
	}
	s.building.Add(1)
	go func() {
		defer s.building.Done()
		ctx := s.buildCtx
		if err := s.fetchDictionary(ctx); err != nil {
			slog.Warn("dictionary not downloaded", "err", err)
			why := "下载或导入词典时出错"
			if ctx.Err() != nil {
				why = "下载被服务重启打断了"
			}
			_ = s.dict.Fail(context.WithoutCancel(ctx), why)
		}
	}()
	s.dictionaryState(w, r)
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
		resp, err := (&http.Client{Timeout: 30 * time.Minute}).Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("%s: %s", name, resp.Status)
		}
		f, err := os.CreateTemp("", "keine-ecdict-*")
		if err != nil {
			return nil, err
		}
		os.Remove(f.Name()) // gone once closed
		if _, err := io.Copy(f, resp.Body); err != nil {
			f.Close()
			return nil, err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			f.Close()
			return nil, err
		}
		return f, nil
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
	return s.dict.Import(ctx, entries, lemmas)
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

// lookUp tells what a selection is and, for a word or phrase, its
// dictionary entry: no model, no credits. found false: not in the
// dictionary (or none downloaded), which the model may tell.
func (s *Server) lookUp(w http.ResponseWriter, r *http.Request) {
	_, in, ok := s.readLookup(w, r)
	if !ok {
		return
	}
	kind := dict.Classify(in.Text)
	out := map[string]any{"kind": kind, "found": false, "dictionary": s.dict.Ready(r.Context())}
	if kind != dict.Sentence && out["dictionary"] == true {
		e, found, err := s.dict.Look(r.Context(), in.Text)
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		if found {
			out["found"], out["entry"] = true, e
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// selectionTurn is the model a reader's selection is told on, once they
// can afford what the call is expected to cost.
func (s *Server) selectionTurn(w http.ResponseWriter, r *http.Request, msgs []assistant.Message) (assistant.Turn, bool) {
	viewer := currentUser(r)
	turn, err := s.translationTurn(r.Context(), &viewer.ID)
	if !writeTranslationModelError(w, r, err) {
		return turn, false
	}
	if assistant.EstimateMessages(msgs) > assistant.LimitsOf(turn).Input {
		writeRunError(w, r, assistant.ErrContextTooLong)
		return turn, false
	}
	if !turn.Own && !writeRunCreditsError(w, r, s.credits.Afford(r.Context(), viewer.ID, credits.Estimate(assistant.EstimateMessages(msgs), turn)), "翻译") {
		return turn, false
	}
	return turn, true
}

// translateSelection translates a sentence, or the sentence of a word.
func (s *Server) translateSelection(w http.ResponseWriter, r *http.Request) {
	title, in, ok := s.readLookup(w, r)
	if !ok {
		return
	}
	sel := assistant.SelectionInput{PaperTitle: title, Text: in.Text, Sentence: in.Sentence}
	turn, ok := s.selectionTurn(w, r, sel.Messages(assistant.SelectionTranslationPrompt))
	if !ok {
		return
	}
	text, meta, err := assistant.TranslateSelection(r.Context(), assistant.Run{Turn: turn, Now: s.opts.Now, Deadline: s.opts.RunDeadline}, sel)
	s.recordRun(r.Context(), currentUser(r).ID, assistant.TurnTranslation, turn, meta)
	if err != nil {
		s.writeSelectionFailure(w, r, turn, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"translation": text})
}

// tellEntity tells a term the dictionary lacks as a proper noun or not.
func (s *Server) tellEntity(w http.ResponseWriter, r *http.Request) {
	title, in, ok := s.readLookup(w, r)
	if !ok {
		return
	}
	sel := assistant.SelectionInput{PaperTitle: title, Text: in.Text, Sentence: in.Sentence}
	turn, ok := s.selectionTurn(w, r, sel.Messages(assistant.SelectionEntityPrompt))
	if !ok {
		return
	}
	e, meta, err := assistant.TellEntity(r.Context(), assistant.Run{Turn: turn, Now: s.opts.Now, Deadline: s.opts.RunDeadline}, sel)
	s.recordRun(r.Context(), currentUser(r).ID, assistant.TurnTranslation, turn, meta)
	if err != nil {
		s.writeSelectionFailure(w, r, turn, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) writeSelectionFailure(w http.ResponseWriter, r *http.Request, turn assistant.Turn, err error) {
	code, _ := runFailure(r.Context(), "selection translation", err)
	code = ownFailure(turn, code)
	msg := "翻译没有完成，请稍后再试"
	if code == assistant.CodeOwnModelError {
		msg = "你的自带模型出错了，没有改用站点的模型。"
	}
	writeError(w, http.StatusBadGateway, code, msg)
}

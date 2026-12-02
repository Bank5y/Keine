package server

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"path"
	"strconv"

	"github.com/Bank5y/keine/internal/anchor"
	"github.com/Bank5y/keine/internal/course"
	"github.com/Bank5y/keine/internal/paper"
)

func paperIDParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return idParam(w, r, "paper_not_found", "论文不存在")
}

// writePaperError answers a paper library error; true means there was none.
func writePaperError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, paper.ErrBadID):
		writeError(w, http.StatusBadRequest, "bad_arxiv_id", "这不是有效的 arXiv 编号或链接")
	case errors.Is(err, paper.ErrNotOnArxiv):
		writeError(w, http.StatusNotFound, "not_on_arxiv", "arXiv 上没有这篇论文")
	case errors.Is(err, paper.ErrNotFound):
		writeError(w, http.StatusNotFound, "paper_not_found", "论文不存在")
	case errors.Is(err, paper.ErrBadPosition):
		writeError(w, http.StatusBadRequest, "bad_request", "阅读位置不正确")
	case errors.Is(err, paper.ErrNoText):
		writeError(w, http.StatusNotFound, "no_paper_text", "正文还不能阅读")
	case errors.Is(err, paper.ErrUnavailable):
		writeError(w, http.StatusBadGateway, "arxiv_unavailable", "暂时连不上 arXiv，请稍后再试")
	default:
		writeInternal(w, r, err)
	}
	return false
}

func (s *Server) addPaper(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Input string `json:"input"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	u := currentUser(r)
	id, created, err := s.papers.Add(r.Context(), u.ID, body.Input)
	if !writePaperError(w, r, err) {
		return
	}
	d, err := s.papers.Get(r.Context(), u.ID, id)
	if !writePaperError(w, r, err) {
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
		s.fetchSoon()
		s.titleSoon()
		s.assessSoon()
	}
	text, err := s.papers.TextStatus(r.Context(), u.ID, id)
	if !writePaperError(w, r, err) {
		return
	}
	assessment, err := s.assessmentOf(r.Context(), u, id)
	if !writePaperError(w, r, err) {
		return
	}
	writeJSON(w, status, map[string]any{"paper": d, "text": text, "assessment": assessment, "created": created})
}

func (s *Server) listPapers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, total, err := s.papers.List(r.Context(), currentUser(r).ID, paper.Filter{Q: q.Get("q"), Category: q.Get("category"), Sort: q.Get("sort")}, windowParam(r))
	if !writePaperError(w, r, err) {
		return
	}
	categories, err := s.papers.Categories(r.Context())
	if !writePaperError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"papers": list, "total": total, "categories": categories})
}

func (s *Server) myPapers(w http.ResponseWriter, r *http.Request) {
	list, total, err := s.papers.Mine(r.Context(), currentUser(r).ID, windowParam(r))
	if !writePaperError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"papers": list, "total": total})
}

// windowParam reads a page of a paper list from ?limit=&offset=; without
// a limit, the whole list.
func windowParam(r *http.Request) paper.Window {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	return paper.Window{Limit: limit, Offset: offset}
}

func (s *Server) getPaper(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	u := currentUser(r)
	d, err := s.papers.Get(r.Context(), u.ID, id)
	if !writePaperError(w, r, err) {
		return
	}
	text, err := s.papers.TextStatus(r.Context(), u.ID, id)
	if !writePaperError(w, r, err) {
		return
	}
	assessment, err := s.assessmentOf(r.Context(), u, id)
	if !writePaperError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"paper": d, "text": text, "assessment": assessment})
}

// requestPaperText asks for the reader's text: their personal copy, or the
// shared text again after it failed.
func (s *Server) requestPaperText(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	u := currentUser(r)
	queued, err := s.papers.RequestText(r.Context(), u.ID, id)
	if !writePaperError(w, r, err) {
		return
	}
	if queued {
		s.fetchSoon()
	}
	text, err := s.papers.TextStatus(r.Context(), u.ID, id)
	if !writePaperError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": text})
}

func (s *Server) readPaperText(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	t, err := s.papers.ReadText(r.Context(), currentUser(r).ID, id)
	if !writePaperError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": t})
}

func (s *Server) paperFile(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	textID, err := strconv.ParseInt(r.PathValue("text"), 10, 64)
	if err != nil {
		writeError(w, http.StatusNotFound, "no_paper_text", "正文还不能阅读")
		return
	}
	name := r.PathValue("name")
	rc, err := s.papers.File(r.Context(), s.files, currentUser(r).ID, id, textID, name)
	if !writePaperError(w, r, err) {
		return
	}
	defer rc.Close()
	if ct := mime.TypeByExtension(path.Ext(name)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	setUserFileHeaders(w)
	w.Header().Set("Cache-Control", "private, max-age=86400")
	_, _ = io.Copy(w, rc)
}

// setPaperReading keeps where the reader got to, or marks the paper read
// or not; a body may carry either or both.
func (s *Server) setPaperReading(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	var body struct {
		Position *string `json:"position"`
		Read     *bool   `json:"read"`
	}
	if !readJSON(w, r, &body) {
		return
	}
	u := currentUser(r)
	if body.Position != nil {
		if !writePaperError(w, r, s.papers.SetPosition(r.Context(), u.ID, id, *body.Position)) {
			return
		}
	}
	if body.Read != nil {
		if !writePaperError(w, r, s.papers.SetRead(r.Context(), u.ID, id, *body.Read)) {
			return
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

// paperText is the paper's text the reader reads, as annotations are
// found in it.
func (s *Server) paperText(w http.ResponseWriter, r *http.Request) (int64, anchor.Text, bool) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return 0, anchor.Text{}, false
	}
	t, err := s.papers.ReadText(r.Context(), currentUser(r).ID, id)
	if !writePaperError(w, r, err) {
		return 0, anchor.Text{}, false
	}
	return id, anchor.NewText(paper.TextOf(t.HTML)), true
}

func (s *Server) listPaperAnnotations(w http.ResponseWriter, r *http.Request) {
	id, text, ok := s.paperText(w, r)
	if !ok {
		return
	}
	list, err := s.courses.PaperAnnotations(r.Context(), currentUser(r), id, text)
	if !writeAnnotationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"annotations": list})
}

func (s *Server) createPaperAnnotation(w http.ResponseWriter, r *http.Request) {
	id, text, ok := s.paperText(w, r)
	if !ok {
		return
	}
	var in course.NewAnnotation
	if !readJSON(w, r, &in) {
		return
	}
	a, err := s.courses.AnnotatePaper(r.Context(), currentUser(r), id, text, in)
	if !writeAnnotationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, a)
}

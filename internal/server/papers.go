package server

import (
	"errors"
	"net/http"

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
	}
	writeJSON(w, status, map[string]any{"paper": d, "created": created})
}

func (s *Server) listPapers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.papers.List(r.Context(), paper.Filter{Q: q.Get("q"), Category: q.Get("category"), Sort: q.Get("sort")})
	if !writePaperError(w, r, err) {
		return
	}
	categories, err := s.papers.Categories(r.Context())
	if !writePaperError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"papers": list, "categories": categories})
}

func (s *Server) myPapers(w http.ResponseWriter, r *http.Request) {
	list, err := s.papers.Mine(r.Context(), currentUser(r).ID)
	if !writePaperError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"papers": list})
}

func (s *Server) getPaper(w http.ResponseWriter, r *http.Request) {
	id, ok := paperIDParam(w, r)
	if !ok {
		return
	}
	d, err := s.papers.Get(r.Context(), currentUser(r).ID, id)
	if !writePaperError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"paper": d})
}

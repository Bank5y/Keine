package server

import (
	"net/http"

	"github.com/Bank5y/keine/internal/course"
)

func projectIDParam(w http.ResponseWriter, r *http.Request) (int64, bool) {
	return idParam(w, r, "project_not_found", "探索项目不存在。")
}

// explorationSidebar returns viewer's free projects, read-only course tree, and
// read-only paper tree for the 「探索」 sidebar (#310).
func (s *Server) explorationSidebar(w http.ResponseWriter, r *http.Request) {
	tree, err := s.courses.ExplorationSidebar(r.Context(), currentUser(r))
	if !writeExplorationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, tree)
}

// showExplorationProject returns one free, course, or paper project homepage
// with optional in-project search (?q=) and course lesson filter (?lessonKey=) (#310).
func (s *Server) showExplorationProject(w http.ResponseWriter, r *http.Request) {
	kind := course.ExplorationSource(r.PathValue("kind"))
	if kind != course.SourceFree && kind != course.SourceCourse && kind != course.SourcePaper {
		writeExplorationError(w, r, course.ErrBadInput)
		return
	}
	id, ok := projectIDParam(w, r)
	if !ok {
		return
	}
	ov, err := s.courses.ProjectOverview(
		r.Context(),
		currentUser(r),
		kind,
		id,
		r.URL.Query().Get("q"),
		r.URL.Query().Get("lessonKey"),
	)
	if !writeExplorationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, ov)
}

// createExplorationProject creates a new custom free-exploration project (#310).
func (s *Server) createExplorationProject(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	p, err := s.courses.CreateExplorationProject(r.Context(), currentUser(r), in.Name)
	if !writeExplorationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

// renameExplorationProject renames one of viewer's custom projects (#310).
func (s *Server) renameExplorationProject(w http.ResponseWriter, r *http.Request) {
	id, ok := projectIDParam(w, r)
	if !ok {
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	p, err := s.courses.RenameExplorationProject(r.Context(), currentUser(r), id, in.Name)
	if !writeExplorationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, p)
}

// deleteExplorationProject deletes a custom project and moves all of its free
// explorations back to viewer's built-in 「默认」 project (#310).
func (s *Server) deleteExplorationProject(w http.ResponseWriter, r *http.Request) {
	id, ok := projectIDParam(w, r)
	if !ok {
		return
	}
	res, err := s.courses.DeleteExplorationProject(r.Context(), currentUser(r), id)
	if !writeExplorationError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, res)
}

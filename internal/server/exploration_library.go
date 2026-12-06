package server

import (
	"net/http"
	"strconv"

	"github.com/Bank5y/keine/internal/course"
)

// listExplorationLibraryFiles lists all exploration files generated across the
// reader's explorations, aggregated by (exploration, path) with quota usage (#311).
func (s *Server) listExplorationLibraryFiles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	ft := course.LibraryFileType(q.Get("type"))
	if ft != "" && ft != course.FileTypeHTML && ft != course.FileTypeSVG && ft != course.FileTypeCode {
		writeDialogueError(w, r, course.ErrBadInput)
		return
	}
	src := course.ExplorationSource(q.Get("source"))
	if src != "" && src != course.SourceFree && src != course.SourceCourse && src != course.SourcePaper {
		writeDialogueError(w, r, course.ErrBadInput)
		return
	}
	res, err := s.courses.ExplorationLibraryFiles(r.Context(), currentUser(r), course.LibraryFilesFilter{
		Query:    q.Get("q"),
		FileType: ft,
		Source:   src,
	})
	if !writeDialogueError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// deleteExplorationFileSnapshot deletes a single persisted file snapshot and
// returns updated quota stats (#311).
func (s *Server) deleteExplorationFileSnapshot(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	fileID, err := strconv.ParseInt(r.PathValue("file"), 10, 64)
	if err != nil || fileID <= 0 {
		writeDialogueError(w, r, course.ErrFileNotFound)
		return
	}
	res, err := s.courses.DeleteExplorationFileSnapshot(r.Context(), currentUser(r), id, fileID)
	if !writeDialogueError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// deleteExplorationFilePath deletes all snapshots of one file path inside an
// exploration and returns updated quota stats (#311).
func (s *Server) deleteExplorationFilePath(w http.ResponseWriter, r *http.Request) {
	id, ok := explorationIDParam(w, r)
	if !ok {
		return
	}
	res, err := s.courses.DeleteExplorationFilePath(r.Context(), currentUser(r), id, r.URL.Query().Get("path"))
	if !writeDialogueError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, res)
}

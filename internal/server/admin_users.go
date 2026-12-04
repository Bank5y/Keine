package server

import (
	"cmp"
	"errors"
	"net/http"
	"slices"

	"github.com/Bank5y/keine/internal/auth"
	"github.com/Bank5y/keine/internal/course"
	"github.com/Bank5y/keine/internal/credits"
)

// listedUser is an account on the admin's list, with its plan, today's
// credit usage, and exploration workspace file storage usage (#299).
type listedUser struct {
	auth.User
	Credits credits.Account           `json:"credits"`
	Storage course.ExplorationStorage `json:"storage"`
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.auth.Users(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	accounts, err := s.credits.Accounts(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	storages, err := s.courses.UsersExplorationStorage(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	out := make([]listedUser, len(users))
	for i, u := range users {
		out[i] = listedUser{u, accounts[u.ID], storages[u.ID]}
	}
	switch r.URL.Query().Get("sort") {
	case "storage", "storage_desc":
		slices.SortFunc(out, func(a, b listedUser) int {
			if c := cmp.Compare(b.Storage.UsedBytes, a.Storage.UsedBytes); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
	case "storage_asc":
		slices.SortFunc(out, func(a, b listedUser) int {
			if c := cmp.Compare(a.Storage.UsedBytes, b.Storage.UsedBytes); c != 0 {
				return c
			}
			return cmp.Compare(a.ID, b.ID)
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := userIDParam(w, r)
	if !ok {
		return
	}
	var in struct {
		Disabled *bool `json:"disabled"`
		// PlanID moves the user to another plan, at once (#130).
		PlanID *int64 `json:"planId"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if in.Disabled == nil && in.PlanID == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "没有要修改的内容")
		return
	}
	if in.Disabled != nil && *in.Disabled && id == currentUser(r).ID {
		writeError(w, http.StatusBadRequest, "cannot_disable_self", "不能禁用自己的账号")
		return
	}
	ctx := r.Context()
	if in.PlanID != nil {
		if !writeCreditsError(w, r, s.credits.Assign(ctx, id, *in.PlanID)) {
			return
		}
	}
	u, err := s.auth.User(ctx, id)
	if in.Disabled != nil {
		u, err = s.auth.SetDisabled(ctx, id, *in.Disabled)
	}
	if !writeAccountError(w, r, err) {
		return
	}
	account, err := s.credits.Account(ctx, id)
	if !writeCreditsError(w, r, err) {
		return
	}
	storage, err := s.courses.UserExplorationStorage(ctx, id)
	if !writeAccountError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, listedUser{u, account, storage})
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := userIDParam(w, r)
	if !ok {
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if _, err := s.auth.User(r.Context(), id); !writeAccountError(w, r, err) {
		return
	}
	if err := s.auth.SetPassword(r.Context(), id, in.Password); !writeAccountError(w, r, err) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setUserExplorationQuota(w http.ResponseWriter, r *http.Request) {
	id, ok := userIDParam(w, r)
	if !ok {
		return
	}
	var in struct {
		QuotaBytes *int64 `json:"quotaBytes"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	storage, err := s.courses.SetUserExplorationFileQuota(r.Context(), id, in.QuotaBytes)
	if !writeExplorationStorageError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, storage)
}

func (s *Server) clearUserExplorationFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := userIDParam(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	if _, err := s.auth.User(ctx, id); !writeAccountError(w, r, err) {
		return
	}
	deleted, freed, err := s.courses.ClearUserExplorationFiles(ctx, id)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	storage, err := s.courses.UserExplorationStorage(ctx, id)
	if !writeExplorationStorageError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deletedFiles": deleted,
		"freedBytes":   freed,
		"storage":      storage,
	})
}

func writeExplorationStorageError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, course.ErrInvalidQuota):
		writeError(w, http.StatusBadRequest, "invalid_quota", "配额不能为负数")
	case errors.Is(err, auth.ErrNotFound):
		writeError(w, http.StatusNotFound, "user_not_found", "用户不存在")
	default:
		writeInternal(w, r, err)
	}
	return false
}

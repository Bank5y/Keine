package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/Bank5y/keine/internal/assistant"
	"github.com/Bank5y/keine/internal/auth"
	"github.com/Bank5y/keine/internal/credits"
	"github.com/Bank5y/keine/internal/lookup"
)

const sessionCookie = "keine_session"

func sessionToken(r *http.Request) string {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return ""
	}
	return c.Value
}

func (s *Server) setSessionCookie(w http.ResponseWriter, token string, maxAge time.Duration) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    token,
		Path:     "/",
		MaxAge:   int(maxAge.Seconds()),
		HttpOnly: true,
		Secure:   s.opts.SecureCookies,
		SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var payload json.RawMessage
	if !readJSON(w, r, &payload) {
		return
	}
	var head struct {
		Provider string `json:"provider"`
	}
	_ = json.Unmarshal(payload, &head)
	token, u, err := s.auth.Login(r.Context(), head.Provider, payload)
	switch {
	case errors.Is(err, auth.ErrUnknownProvider):
		writeError(w, http.StatusBadRequest, "unknown_provider", "不支持的登录方式")
		return
	case errors.Is(err, auth.ErrInvalidCredentials):
		writeError(w, http.StatusUnauthorized, "invalid_credentials", "用户名或密码错误")
		return
	case errors.Is(err, auth.ErrDisabled):
		writeError(w, http.StatusForbidden, "account_disabled", "该账号已被禁用, 请联系管理员")
		return
	case err != nil:
		writeInternal(w, r, err)
		return
	}
	s.setSessionCookie(w, token, 30*24*time.Hour)
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if t := sessionToken(r); t != "" {
		if err := s.auth.Logout(r.Context(), t); err != nil {
			writeInternal(w, r, err)
			return
		}
	}
	s.setSessionCookie(w, "", -time.Second)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	problem, err := s.models.Problem(r.Context())
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	notice, err := s.models.Notice(r.Context(), u.ID)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	account, err := s.credits.Account(r.Context(), u.ID)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	own, inUse, err := s.own.InUse(r.Context(), u.ID)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	mode, err := s.lookupModes.Of(r.Context(), u.ID)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	apiSummary, err := s.translationAPIs.Summary(r.Context(), u.ID)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	analysisPrefs, err := s.models.AnalysisSettings(r.Context(), u.ID)
	if err != nil {
		writeInternal(w, r, err)
		return
	}
	var caps assistant.AICapabilities
	available := problem == nil
	if inUse {
		// the reader's runs go to their own model, set up or not the site's
		available = true
		notice.Provider, notice.Search = own.Label()+"（自带模型）", own.SearchName()
		ownCap := own.Capability()
		caps = assistant.AICapabilities{Analysis: ownCap, Followup: ownCap}
	} else {
		anaCap, err := s.models.TurnCapability(r.Context(), assistant.TurnAnalysis)
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		folCap, err := s.models.TurnCapability(r.Context(), assistant.TurnFollowup)
		if err != nil {
			writeInternal(w, r, err)
			return
		}
		caps = assistant.AICapabilities{Analysis: anaCap, Followup: folCap}
	}
	writeJSON(w, http.StatusOK, struct {
		auth.User
		// AIAvailable: every turn kind has a model whose search route
		// resolves, so readers get analysis and exploration.
		AIAvailable bool `json:"aiAvailable"`
		// AIProblem says why not, to the admin only, who can fix it; a
		// reader is only told it is not set up.
		AIProblem *assistant.Problem `json:"aiProblem"`
		assistant.Notice
		// Credits are the reader's credits today (ADR 0010).
		Credits credits.Account `json:"credits"`
		// OwnModels: whether the deployer opened own models, and whether
		// the reader runs on theirs (ADR 0010)
		OwnModels ownModelsState `json:"ownModels"`
		// LookupMode is the reader's selection translation path (#276)
		LookupMode lookup.Mode `json:"lookupMode"`
		// TranslationAPI is the reader's active external translation API summary (#278)
		TranslationAPI lookup.TranslationAPISummary `json:"translationApi"`
		// AnalysisSettings are the reader's personal web/thinking defaults (#308)
		AnalysisSettings assistant.AnalysisSettings `json:"analysisSettings"`
		// AICapabilities describe what the active models support for analysis & followup (#308)
		AICapabilities assistant.AICapabilities `json:"aiCapabilities"`
	}{u, available, adminOnly(u, problem), notice, account, ownModelsState{Enabled: s.own.Open(), InUse: inUse, Offline: inUse && own.Search == assistant.RouteOff}, mode, apiSummary, analysisPrefs, caps})
}

func (s *Server) setAnalysisSettings(w http.ResponseWriter, r *http.Request) {
	var in assistant.AnalysisSettings
	if !readJSON(w, r, &in) {
		return
	}
	if err := s.models.SetAnalysisSettings(r.Context(), currentUser(r).ID, in); err != nil {
		writeInternal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, in)
}

// ownModelsState is what /api/me says of own models: Offline when the
// reader's runs reach no web, which the page tells them.
type ownModelsState struct {
	Enabled bool `json:"enabled"`
	InUse   bool `json:"inUse"`
	Offline bool `json:"offline"`
}

// adminOnly is p for the admin, nil for anyone else.
func adminOnly(u auth.User, p *assistant.Problem) *assistant.Problem {
	if u.IsAdmin() {
		return p
	}
	return nil
}

// readNotice notes that the reader read the notice of what goes to
// third-party services (#132), which then shows on no device again.
func (s *Server) readNotice(w http.ResponseWriter, r *http.Request) {
	if err := s.models.ReadNotice(r.Context(), currentUser(r).ID); err != nil {
		writeInternal(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

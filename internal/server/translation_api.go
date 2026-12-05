package server

import (
	"errors"
	"net/http"

	"github.com/Bank5y/keine/internal/lookup"
)

// writeTranslationAPIError answers a reader external translation API error;
// it returns true when there was none.
func writeTranslationAPIError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return true
	case errors.Is(err, lookup.ErrBadAPIProvider):
		writeError(w, http.StatusBadRequest, "bad_translation_provider", "不支持这个外接翻译服务商")
	case errors.Is(err, lookup.ErrBadDeepLTier):
		writeError(w, http.StatusBadRequest, "bad_deepl_tier", "DeepL 接口类型只能选 free 或 pro")
	case errors.Is(err, lookup.ErrAPIKeyRequired):
		writeError(w, http.StatusBadRequest, "translation_api_key_required", "请填写 API key")
	case errors.Is(err, lookup.ErrAPISecretRequired):
		writeError(w, http.StatusBadRequest, "translation_api_secret_required", "有道智云需要填写应用密钥")
	case errors.Is(err, lookup.ErrMasterKeyMissing):
		writeError(w, http.StatusBadRequest, "master_key_missing", "服务器没有配置加密主密钥 (KEINE_MASTER_KEY), 不能保存 key")
	case errors.Is(err, lookup.ErrAPINotConfigured):
		writeError(w, http.StatusNotFound, "translation_api_not_found", "还没有配置这个外接翻译服务商")
	case errors.Is(err, lookup.ErrAPIKeyUnreadable):
		writeError(w, http.StatusConflict, "translation_api_key_unreadable", "已保存的翻译 API key 无法用当前主密钥解开，请在「我的」页面重新填写")
	case errors.Is(err, lookup.ErrNoAPIKey):
		writeError(w, http.StatusConflict, "translation_api_unavailable", "还没有配置外接翻译 API 的 key，请在「我的」页面填写后使用")
	default:
		writeInternal(w, r, err)
	}
	return false
}

func (s *Server) getTranslationAPI(w http.ResponseWriter, r *http.Request) {
	st, err := s.translationAPIs.State(r.Context(), currentUser(r).ID)
	if !writeTranslationAPIError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) saveTranslationAPI(w http.ResponseWriter, r *http.Request) {
	var in lookup.TranslationAPIInput
	if !readJSON(w, r, &in) {
		return
	}
	st, err := s.translationAPIs.Save(r.Context(), currentUser(r).ID, in)
	if !writeTranslationAPIError(w, r, err) {
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) deleteTranslationAPI(w http.ResponseWriter, r *http.Request) {
	p := lookup.Provider(r.PathValue("provider"))
	if !writeTranslationAPIError(w, r, s.translationAPIs.Delete(r.Context(), currentUser(r).ID, p)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

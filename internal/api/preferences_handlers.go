package api

import (
	"encoding/json"
	"net/http"

	"webterm/internal/auth"
)

const maxPreferencesPayloadBytes = 64 * 1024

func (s *Server) handleGetPreferences(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	raw, err := s.store.GetUserPreferences(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取偏好設定失敗")
		return
	}
	if raw == "" {
		writeJSON(w, http.StatusOK, map[string]any{"preferences": nil})
		return
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"preferences": nil})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"preferences": parsed})
}

func (s *Server) handleSavePreferences(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	r.Body = http.MaxBytesReader(nil, r.Body, maxPreferencesPayloadBytes)

	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "偏好設定格式錯誤或內容過大")
		return
	}
	encoded, err := json.Marshal(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "無法序列化偏好設定")
		return
	}
	if err := s.store.SaveUserPreferences(u.ID, string(encoded)); err != nil {
		writeError(w, http.StatusInternalServerError, "儲存偏好設定失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":          true,
		"preferences": body,
	})
}

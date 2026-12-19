package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"webterm/internal/auth"
	"webterm/internal/store"
)

type snippetPayload struct {
	Title     string `json:"title"`
	GroupName string `json:"group_name"`
	Command   string `json:"command"`
	AutoEnter bool   `json:"auto_enter"`
}

func (s *Server) handleListSnippets(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	list, err := s.store.ListSnippets(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取指令片段失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snippets": list})
}

func (s *Server) handleCreateSnippet(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var p snippetPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	p.Title = strings.TrimSpace(p.Title)
	p.GroupName = strings.TrimSpace(p.GroupName)
	p.Command = strings.TrimSpace(p.Command)
	if p.Title == "" || p.Command == "" {
		writeError(w, http.StatusBadRequest, "請輸入指令名稱與指令內容")
		return
	}
	if p.GroupName == "" {
		p.GroupName = "常用指令"
	}

	created, err := s.store.CreateSnippet(&store.Snippet{
		UserID:    u.ID,
		Title:     p.Title,
		GroupName: p.GroupName,
		Command:   p.Command,
		AutoEnter: p.AutoEnter,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "新增指令片段失敗")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"snippet": created})
}

func (s *Server) handleUpdateSnippet(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的指令 ID")
		return
	}
	var p snippetPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	p.Title = strings.TrimSpace(p.Title)
	p.GroupName = strings.TrimSpace(p.GroupName)
	p.Command = strings.TrimSpace(p.Command)
	if p.Title == "" || p.Command == "" {
		writeError(w, http.StatusBadRequest, "請輸入指令名稱與指令內容")
		return
	}
	if p.GroupName == "" {
		p.GroupName = "常用指令"
	}

	updated, err := s.store.UpdateSnippet(&store.Snippet{
		ID:        id,
		UserID:    u.ID,
		Title:     p.Title,
		GroupName: p.GroupName,
		Command:   p.Command,
		AutoEnter: p.AutoEnter,
	})
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該指令片段")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "更新指令片段失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"snippet": updated})
}

func (s *Server) handleDeleteSnippet(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的指令 ID")
		return
	}
	err = s.store.DeleteSnippet(u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該指令片段")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "刪除指令片段失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

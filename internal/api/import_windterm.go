package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"webterm/internal/auth"
	"webterm/internal/crypto"
	"webterm/internal/store"
)

type windTermImportRequest struct {
	Content        string `json:"content"`
	Preview        bool   `json:"preview"`
	SkipDuplicates bool   `json:"skip_duplicates"`
}

type windTermParsedHost struct {
	Name      string `json:"name"`
	GroupName string `json:"group_name"`
	Hostname  string `json:"hostname"`
	Port      int    `json:"port"`
	Username  string `json:"username"`
	Notes     string `json:"notes"`
	Password  string `json:"-"`
	Duplicate bool   `json:"duplicate"`
}

type windTermImportResponse struct {
	Preview      bool                 `json:"preview"`
	TotalEntries int                  `json:"total_entries"`
	SSHCount     int                  `json:"ssh_count"`
	SkippedOther int                  `json:"skipped_other"`
	DuplicateCnt int                  `json:"duplicate_count"`
	ImportedCnt  int                  `json:"imported_count"`
	Hosts        []windTermParsedHost `json:"hosts"`
}

func (s *Server) handleImportWindTerm(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())

	// Allow larger session files up to 5 MB.
	r.Body = http.MaxBytesReader(nil, r.Body, 5<<20)
	var req windTermImportRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeError(w, http.StatusBadRequest, "請選擇 WindTerm 設定檔或貼上內容")
		return
	}

	rawItems, err := parseWindTermJSON(req.Content)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("無法解析 WindTerm 設定檔：%v", err))
		return
	}

	existingHosts, err := s.store.ListHosts(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取現有主機清單失敗")
		return
	}
	existingSet := make(map[string]struct{}, len(existingHosts))
	for _, h := range existingHosts {
		key := dupKey(h.Hostname, h.Port, h.Username)
		existingSet[key] = struct{}{}
	}

	parsed := make([]windTermParsedHost, 0)
	skippedOther := 0
	dupCount := 0

	for _, item := range rawItems {
		h, ok := extractWindTermSSH(item)
		if !ok {
			skippedOther++
			continue
		}
		key := dupKey(h.Hostname, h.Port, h.Username)
		if _, exists := existingSet[key]; exists {
			h.Duplicate = true
			dupCount++
		}
		parsed = append(parsed, h)
	}

	importedCount := 0
	if !req.Preview {
		for _, h := range parsed {
			if h.Duplicate && req.SkipDuplicates {
				continue
			}
			pwdEnc, err := crypto.EncryptString(s.cfg.MasterKey, h.Password)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "密碼加密失敗")
				return
			}
			_, err = s.store.CreateHost(&store.Host{
				UserID:      u.ID,
				Name:        h.Name,
				GroupName:   h.GroupName,
				Hostname:    h.Hostname,
				Port:        h.Port,
				Username:    h.Username,
				AuthType:    "password",
				PasswordEnc: pwdEnc,
				Notes:       h.Notes,
			})
			if err != nil {
				writeError(w, http.StatusInternalServerError, fmt.Sprintf("匯入主機「%s」失敗", h.Name))
				return
			}
			importedCount++
			existingSet[dupKey(h.Hostname, h.Port, h.Username)] = struct{}{}
		}
	}

	writeJSON(w, http.StatusOK, windTermImportResponse{
		Preview:      req.Preview,
		TotalEntries: len(rawItems),
		SSHCount:     len(parsed),
		SkippedOther: skippedOther,
		DuplicateCnt: dupCount,
		ImportedCnt:  importedCount,
		Hosts:        parsed,
	})
}

func dupKey(hostname string, port int, username string) string {
	return strings.ToLower(strings.TrimSpace(hostname)) + ":" + strconv.Itoa(port) + ":" + strings.ToLower(strings.TrimSpace(username))
}

func parseWindTermJSON(content string) ([]map[string]any, error) {
	// Strip UTF-8 BOM if present.
	trimmed := strings.TrimSpace(strings.TrimPrefix(content, "\uFEFF"))
	if trimmed == "" {
		return nil, errors.New("檔案內容為空")
	}

	var list []map[string]any
	if err := json.Unmarshal([]byte(trimmed), &list); err == nil {
		return list, nil
	}

	// Fallback: single JSON object or object with sessions array.
	var single map[string]any
	if err := json.Unmarshal([]byte(trimmed), &single); err != nil {
		return nil, errors.New("不是有效的 JSON 格式（請確認選擇的是 WindTerm 的 user.sessions）")
	}
	if arr, ok := single["sessions"].([]any); ok {
		out := make([]map[string]any, 0, len(arr))
		for _, el := range arr {
			if m, ok := el.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out, nil
	}
	return []map[string]any{single}, nil
}

func extractWindTermSSH(item map[string]any) (windTermParsedHost, bool) {
	proto := strings.ToUpper(getStr(item, "session.protocol", "protocol"))
	// Skip non-SSH protocols (Shell, Local, Telnet, Serial, etc.).
	if proto != "" && proto != "SSH" && proto != "SSH2" {
		return windTermParsedHost{}, false
	}

	target := getStr(item, "session.target", "target", "hostname", "host")
	if target == "" {
		return windTermParsedHost{}, false
	}

	// Strip optional ssh:// prefix.
	target = strings.TrimPrefix(target, "ssh://")

	username := getStr(item, "session.user", "ssh.user", "username", "user")
	hostname := target
	port := getPort(item, "session.port", "ssh.port", "port")

	// Parse user@host or user@host:port from session.target.
	if atIdx := strings.LastIndex(hostname, "@"); atIdx != -1 {
		if username == "" {
			username = strings.TrimSpace(hostname[:atIdx])
		}
		hostname = strings.TrimSpace(hostname[atIdx+1:])
	}

	// Parse optional host:port (avoid IPv6 bracket ambiguity).
	if strings.Count(hostname, ":") == 1 {
		parts := strings.SplitN(hostname, ":", 2)
		if p, err := strconv.Atoi(strings.TrimSpace(parts[1])); err == nil && p > 0 && p <= 65535 {
			hostname = strings.TrimSpace(parts[0])
			if port == 0 {
				port = p
			}
		}
	}

	if hostname == "" {
		return windTermParsedHost{}, false
	}
	if port <= 0 || port > 65535 {
		port = 22
	}
	if username == "" {
		username = "root"
	}

	label := getStr(item, "session.label", "label", "name")
	if label == "" {
		label = fmt.Sprintf("%s@%s", username, hostname)
	}

	group := getStr(item, "session.group", "group", "group_name")
	// Normalize WindTerm group separator ">" to " / " for readability.
	group = strings.TrimSpace(strings.ReplaceAll(group, ">", " / "))
	if group == "" {
		group = "預設分組"
	}

	notes := getStr(item, "session.description", "description", "notes", "note")
	password := getStr(item, "session.password", "ssh.password", "password")

	return windTermParsedHost{
		Name:      label,
		GroupName: group,
		Hostname:  hostname,
		Port:      port,
		Username:  username,
		Notes:     notes,
		Password:  password,
	}, true
}

func getStr(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok && v != nil {
			if s, ok := v.(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					return trimmed
				}
			}
		}
	}
	return ""
}

func getPort(m map[string]any, keys ...string) int {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch t := v.(type) {
		case float64:
			if p := int(t); p > 0 && p <= 65535 {
				return p
			}
		case string:
			if p, err := strconv.Atoi(strings.TrimSpace(t)); err == nil && p > 0 && p <= 65535 {
				return p
			}
		}
	}
	return 0
}

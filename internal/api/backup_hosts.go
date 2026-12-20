package api

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/pbkdf2"
	"webterm/internal/auth"
	"webterm/internal/crypto"
	"webterm/internal/store"
)

const (
	backupFormatVersion = 1
	backupKDFParamsIter = 200000
)

type backupHostItem struct {
	Name       string              `json:"name"`
	GroupName  string              `json:"group_name"`
	Hostname   string              `json:"hostname"`
	Port       int                 `json:"port"`
	Username   string              `json:"username"`
	AuthType   string              `json:"auth_type"`
	Password   string              `json:"password,omitempty"`
	PrivateKey string              `json:"private_key,omitempty"`
	Passphrase string              `json:"passphrase,omitempty"`
	LocalDir   string              `json:"local_dir,omitempty"`
	RemoteDir  string              `json:"remote_dir,omitempty"`
	Notes      string              `json:"notes,omitempty"`
	Tags       []string            `json:"tags,omitempty"`
	Metadata   *store.HostMetadata `json:"metadata,omitempty"`
}

type backupPlainPayload struct {
	ExportedAt string           `json:"exported_at"`
	Hosts      []backupHostItem `json:"hosts"`
}

type backupEnvelope struct {
	Format     string              `json:"format"` // "webterm-backup"
	Version    int                 `json:"version"`
	Encrypted  bool                `json:"encrypted"`
	Salt       string              `json:"salt,omitempty"`
	Iterations int                 `json:"iterations,omitempty"`
	Ciphertext string              `json:"ciphertext,omitempty"`
	Plain      *backupPlainPayload `json:"plain,omitempty"`
}

func (s *Server) handleExportHosts(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var body struct {
		Passphrase string `json:"passphrase"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	passphrase := strings.TrimSpace(body.Passphrase)
	if len(passphrase) < 4 {
		writeError(w, http.StatusBadRequest, "請輸入至少 4 個字元的備份保護密碼")
		return
	}

	hosts, err := s.store.ListHosts(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取主機清單失敗")
		return
	}

	items := make([]backupHostItem, 0, len(hosts))
	for _, h := range hosts {
		pwd, err := crypto.DecryptString(s.cfg.MasterKey, h.PasswordEnc)
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("解密主機「%s」密碼失敗", h.Name))
			return
		}
		privKey, err := crypto.DecryptString(s.cfg.MasterKey, h.PrivateKeyEnc)
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("解密主機「%s」私鑰失敗", h.Name))
			return
		}
		keyPass, err := crypto.DecryptString(s.cfg.MasterKey, h.PassphraseEnc)
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("解密主機「%s」私鑰密碼失敗", h.Name))
			return
		}
		items = append(items, backupHostItem{
			Name:       h.Name,
			GroupName:  h.GroupName,
			Hostname:   h.Hostname,
			Port:       h.Port,
			Username:   h.Username,
			AuthType:   h.AuthType,
			Password:   pwd,
			PrivateKey: privKey,
			Passphrase: keyPass,
			LocalDir:   h.LocalDir,
			RemoteDir:  h.RemoteDir,
			Notes:      h.Notes,
			Tags:       h.Tags,
			Metadata:   exportMeta(h.Metadata),
		})
	}

	payload := backupPlainPayload{
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
		Hosts:      items,
	}
	rawJSON, err := json.Marshal(payload)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "序列化備份資料失敗")
		return
	}

	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		writeError(w, http.StatusInternalServerError, "產生加密鹽值失敗")
		return
	}
	derivedKey := pbkdf2.Key([]byte(passphrase), salt, backupKDFParamsIter, 32, sha256.New)
	ciphertext, err := crypto.EncryptString(derivedKey, string(rawJSON))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "加密備份檔失敗")
		return
	}

	env := backupEnvelope{
		Format:     "webterm-backup",
		Version:    backupFormatVersion,
		Encrypted:  true,
		Salt:       base64.StdEncoding.EncodeToString(salt),
		Iterations: backupKDFParamsIter,
		Ciphertext: ciphertext,
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"count":  len(items),
		"backup": env,
	})
}

type webtermImportRequest struct {
	Content           string `json:"content"`
	Passphrase        string `json:"passphrase"`
	Preview           bool   `json:"preview"`
	OverwriteExisting bool   `json:"overwrite_existing"`
}

type webtermImportPreviewItem struct {
	Name          string `json:"name"`
	GroupName     string `json:"group_name"`
	Hostname      string `json:"hostname"`
	Port          int    `json:"port"`
	Username      string `json:"username"`
	HasPassword   bool   `json:"has_password"`
	HasPrivateKey bool   `json:"has_private_key"`
	LocalDir      string `json:"local_dir"`
	RemoteDir     string `json:"remote_dir"`
	Action        string `json:"action"` // "create" | "update" | "skip"
}

func (s *Server) handleImportWebTermBackup(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())

	r.Body = http.MaxBytesReader(nil, r.Body, 10<<20)
	var req webtermImportRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeError(w, http.StatusBadRequest, "請選擇 WebTerm 備份檔")
		return
	}

	payload, err := decodeWebTermBackup(req.Content, strings.TrimSpace(req.Passphrase))
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	existingHosts, err := s.store.ListHosts(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取現有主機失敗")
		return
	}
	existingByKey := make(map[string]store.Host, len(existingHosts))
	for _, h := range existingHosts {
		existingByKey[dupKey(h.Hostname, h.Port, h.Username)] = h
	}

	items := make([]webtermImportPreviewItem, 0, len(payload.Hosts))
	createCount := 0
	updateCount := 0
	skipCount := 0

	for _, bh := range payload.Hosts {
		hostname := strings.TrimSpace(bh.Hostname)
		username := strings.TrimSpace(bh.Username)
		if hostname == "" || username == "" {
			continue
		}
		port := bh.Port
		if port <= 0 || port > 65535 {
			port = 22
		}
		groupName := strings.TrimSpace(bh.GroupName)
		if groupName == "" {
			groupName = "預設分組"
		}
		name := strings.TrimSpace(bh.Name)
		if name == "" {
			name = fmt.Sprintf("%s@%s", username, hostname)
		}
		authType := bh.AuthType
		if authType != "key" {
			authType = "password"
		}

		key := dupKey(hostname, port, username)
		existing, exists := existingByKey[key]

		var action string
		if !exists {
			action = "create"
			createCount++
		} else if req.OverwriteExisting {
			action = "update"
			updateCount++
		} else {
			action = "skip"
			skipCount++
		}

		if !req.Preview && action != "skip" {
			pwdEnc, err := crypto.EncryptString(s.cfg.MasterKey, bh.Password)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "加密密碼失敗")
				return
			}
			keyEnc, err := crypto.EncryptString(s.cfg.MasterKey, bh.PrivateKey)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "加密私鑰失敗")
				return
			}
			passEnc, err := crypto.EncryptString(s.cfg.MasterKey, bh.Passphrase)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "加密私鑰密碼失敗")
				return
			}

			if action == "create" {
				created, err := s.store.CreateHost(&store.Host{
					UserID:        u.ID,
					Name:          name,
					GroupName:     groupName,
					Hostname:      hostname,
					Port:          port,
					Username:      username,
					AuthType:      authType,
					PasswordEnc:   pwdEnc,
					PrivateKeyEnc: keyEnc,
					PassphraseEnc: passEnc,
					LocalDir:      strings.TrimSpace(bh.LocalDir),
					RemoteDir:     strings.TrimSpace(bh.RemoteDir),
					Notes:         bh.Notes,
				})
				if err != nil {
					writeError(w, http.StatusInternalServerError, fmt.Sprintf("新增主機「%s」失敗", name))
					return
				}
				if bh.Metadata != nil || len(bh.Tags) > 0 {
					if m, err := s.store.UpdateHostMetadata(u.ID, created.ID, bh.Tags, metaOrEmpty(bh.Metadata)); err == nil {
						created = m
					}
				}
				existingByKey[key] = *created
			} else if action == "update" {
				updated, err := s.store.UpdateHost(&store.Host{
					ID:            existing.ID,
					UserID:        u.ID,
					Name:          name,
					GroupName:     groupName,
					Hostname:      hostname,
					Port:          port,
					Username:      username,
					AuthType:      authType,
					PasswordEnc:   pwdEnc,
					PrivateKeyEnc: keyEnc,
					PassphraseEnc: passEnc,
					LocalDir:      strings.TrimSpace(bh.LocalDir),
					RemoteDir:     strings.TrimSpace(bh.RemoteDir),
					Notes:         bh.Notes,
				})
				if err != nil {
					writeError(w, http.StatusInternalServerError, fmt.Sprintf("更新主機「%s」失敗", name))
					return
				}
				if bh.Metadata != nil || len(bh.Tags) > 0 {
					if m, err := s.store.UpdateHostMetadata(u.ID, existing.ID, bh.Tags, metaOrEmpty(bh.Metadata)); err == nil {
						updated = m
					}
				}
				s.sftp.Invalidate(u.ID, existing.ID)
				existingByKey[key] = *updated
			}
		}

		items = append(items, webtermImportPreviewItem{
			Name:          name,
			GroupName:     groupName,
			Hostname:      hostname,
			Port:          port,
			Username:      username,
			HasPassword:   bh.Password != "",
			HasPrivateKey: bh.PrivateKey != "",
			LocalDir:      strings.TrimSpace(bh.LocalDir),
			RemoteDir:     strings.TrimSpace(bh.RemoteDir),
			Action:        action,
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"preview":      req.Preview,
		"exported_at":  payload.ExportedAt,
		"total_count":  len(items),
		"create_count": createCount,
		"update_count": updateCount,
		"skip_count":   skipCount,
		"hosts":        items,
	})
}

func decodeWebTermBackup(content, passphrase string) (*backupPlainPayload, error) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(content, "\uFEFF"))
	var env backupEnvelope
	if err := json.Unmarshal([]byte(trimmed), &env); err != nil {
		return nil, errors.New("備份檔不是有效的 JSON 格式")
	}
	if env.Format != "webterm-backup" {
		return nil, errors.New("這不是 WebTerm 備份檔（format 欄位不符）")
	}

	if !env.Encrypted {
		if env.Plain == nil {
			return nil, errors.New("備份檔內容不完整")
		}
		return env.Plain, nil
	}

	if passphrase == "" {
		return nil, errors.New("此備份檔已加密，請輸入備份保護密碼")
	}
	salt, err := base64.StdEncoding.DecodeString(env.Salt)
	if err != nil || len(salt) == 0 {
		return nil, errors.New("備份檔加密參數無效")
	}
	iter := env.Iterations
	if iter <= 0 {
		iter = backupKDFParamsIter
	}
	derivedKey := pbkdf2.Key([]byte(passphrase), salt, iter, 32, sha256.New)
	plainStr, err := crypto.DecryptString(derivedKey, env.Ciphertext)
	if err != nil {
		return nil, errors.New("備份保護密碼錯誤，無法解密")
	}

	var payload backupPlainPayload
	if err := json.Unmarshal([]byte(plainStr), &payload); err != nil {
		return nil, errors.New("解密後的備份內容損毀")
	}
	return &payload, nil
}

func exportMeta(m store.HostMetadata) *store.HostMetadata {
	if m.Role == "" && m.Cluster == "" && m.InternalIP == "" && m.SharedStorageID == "" && len(m.DependsOn) == 0 {
		return nil
	}
	return &m
}

func metaOrEmpty(m *store.HostMetadata) store.HostMetadata {
	if m == nil {
		return store.HostMetadata{}
	}
	return *m
}

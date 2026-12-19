package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	pkgsftp "github.com/pkg/sftp"
	"webterm/internal/auth"
	"webterm/internal/sftp"
	"webterm/internal/store"
)

func (s *Server) acquireSFTP(r *http.Request) (*pkgsftp.Client, int, error) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		return nil, http.StatusBadRequest, errors.New("無效的主機 ID")
	}

	host, err := s.store.GetHost(u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		return nil, http.StatusNotFound, errors.New("找不到該主機")
	}
	if err != nil {
		return nil, http.StatusInternalServerError, errors.New("讀取主機資料失敗")
	}

	params, err := s.buildHostConnectParams(u.ID, host)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}

	client, err := s.sftp.Acquire(u.ID, host.ID, params)
	if err != nil {
		return nil, http.StatusBadGateway, err
	}
	return client, http.StatusOK, nil
}

func (s *Server) handleSFTPList(w http.ResponseWriter, r *http.Request) {
	client, code, err := s.acquireSFTP(r)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}

	reqPath := r.URL.Query().Get("path")
	cwd, entries, err := sftp.ListDir(client, reqPath)
	if err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("讀取目錄失敗: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"cwd":     cwd,
		"entries": entries,
	})
}

func (s *Server) handleSFTPDownload(w http.ResponseWriter, r *http.Request) {
	client, code, err := s.acquireSFTP(r)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}

	remotePath := strings.TrimSpace(r.URL.Query().Get("path"))
	if remotePath == "" {
		writeError(w, http.StatusBadRequest, "缺少檔案路徑")
		return
	}
	cleanPath := path.Clean(remotePath)

	info, err := client.Stat(cleanPath)
	if err != nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("找不到檔案: %v", err))
		return
	}
	if info.IsDir() {
		writeError(w, http.StatusBadRequest, "目前僅支援單一檔案下載")
		return
	}

	f, err := client.Open(cleanPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("開啟遠端檔案失敗: %v", err))
		return
	}
	defer f.Close()

	baseName := path.Base(cleanPath)
	escaped := url.PathEscape(baseName)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q; filename*=UTF-8''%s", baseName, escaped))
	if info.Size() >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(info.Size(), 10))
	}
	_, _ = io.Copy(w, f)
}

func (s *Server) handleSFTPUpload(w http.ResponseWriter, r *http.Request) {
	client, code, err := s.acquireSFTP(r)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}

	targetDir := strings.TrimSpace(r.URL.Query().Get("path"))
	if targetDir == "" {
		writeError(w, http.StatusBadRequest, "缺少上傳目標目錄")
		return
	}
	targetDir = path.Clean(targetDir)

	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "請以 multipart/form-data 格式上傳檔案")
		return
	}

	uploaded := make([]map[string]any, 0)
	pendingRelPath := ""
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("讀取上傳資料失敗: %v", err))
			return
		}
		if part.FormName() == "relpath" && part.FileName() == "" {
			b, _ := io.ReadAll(io.LimitReader(part, 4096))
			_ = part.Close()
			pendingRelPath = strings.TrimSpace(string(b))
			continue
		}
		rawName := part.FileName()
		if rawName == "" {
			_ = part.Close()
			continue
		}

		rel := pendingRelPath
		pendingRelPath = ""
		if rel == "" {
			rel = filepath.Base(strings.ReplaceAll(rawName, "\\", "/"))
		} else {
			rel = sanitizeRelativePosixPath(rel)
		}
		if rel == "" || rel == "." || rel == ".." {
			_ = part.Close()
			continue
		}

		destPath := path.Join(targetDir, rel)
		if parentDir := path.Dir(destPath); parentDir != targetDir && parentDir != "." && parentDir != "/" {
			if err := client.MkdirAll(parentDir); err != nil {
				_ = part.Close()
				writeError(w, http.StatusInternalServerError, fmt.Sprintf("建立遠端目錄「%s」失敗: %v", parentDir, err))
				return
			}
		}

		n, err := sftp.SaveStream(client, destPath, part)
		_ = part.Close()
		if err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Sprintf("上傳檔案「%s」失敗: %v", rel, err))
			return
		}
		uploaded = append(uploaded, map[string]any{
			"name": rel,
			"path": destPath,
			"size": n,
		})
	}

	if len(uploaded) == 0 {
		writeError(w, http.StatusBadRequest, "沒有收到任何檔案")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"uploaded": uploaded,
		"count":    len(uploaded),
	})
}

func (s *Server) handleSFTPMkdir(w http.ResponseWriter, r *http.Request) {
	client, code, err := s.acquireSFTP(r)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}

	var body struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	cleanPath := path.Clean(strings.TrimSpace(body.Path))
	if cleanPath == "" || cleanPath == "/" || cleanPath == "." {
		writeError(w, http.StatusBadRequest, "請輸入有效的資料夾路徑")
		return
	}

	if err := client.MkdirAll(cleanPath); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("建立資料夾失敗: %v", err))
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"ok": true, "path": cleanPath})
}

func (s *Server) handleSFTPRename(w http.ResponseWriter, r *http.Request) {
	client, code, err := s.acquireSFTP(r)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}

	var body struct {
		OldPath string `json:"old_path"`
		NewPath string `json:"new_path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	oldClean := path.Clean(strings.TrimSpace(body.OldPath))
	newClean := path.Clean(strings.TrimSpace(body.NewPath))
	if oldClean == "" || oldClean == "/" || newClean == "" || newClean == "/" {
		writeError(w, http.StatusBadRequest, "請提供有效的來源與目標路徑")
		return
	}

	if err := client.Rename(oldClean, newClean); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("重新命名失敗: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": newClean})
}

func (s *Server) handleSFTPDelete(w http.ResponseWriter, r *http.Request) {
	client, code, err := s.acquireSFTP(r)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}

	var body struct {
		Path string `json:"path"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}

	if err := sftp.RemoveRecursive(client, body.Path); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("刪除失敗: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func sanitizeRelativePosixPath(raw string) string {
	norm := strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	norm = strings.TrimLeft(norm, "/")
	if norm == "" {
		return ""
	}
	parts := strings.Split(norm, "/")
	clean := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || p == "." {
			continue
		}
		if p == ".." {
			return ""
		}
		clean = append(clean, p)
	}
	return strings.Join(clean, "/")
}

type sftpWalkFile struct {
	RelPath    string `json:"rel_path"`
	RemotePath string `json:"remote_path"`
	Size       int64  `json:"size"`
	ModTimeMs  int64  `json:"mod_time_ms"`
}

func (s *Server) handleSFTPWalk(w http.ResponseWriter, r *http.Request) {
	client, code, err := s.acquireSFTP(r)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}

	rootPath := path.Clean(strings.TrimSpace(r.URL.Query().Get("path")))
	if rootPath == "" || rootPath == "." {
		writeError(w, http.StatusBadRequest, "缺少資料夾路徑")
		return
	}

	// Optional comma-separated exclude glob patterns (e.g. ".git,node_modules,*.log")
	excludePatterns := make([]string, 0)
	if rawEx := strings.TrimSpace(r.URL.Query().Get("exclude")); rawEx != "" {
		for _, part := range strings.Split(rawEx, ",") {
			if p := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(part, "\\", "/"))); p != "" {
				excludePatterns = append(excludePatterns, p)
			}
		}
	}

	dirs := make([]string, 0)
	files := make([]sftpWalkFile, 0)
	const maxItems = 10000

	var walk func(curAbs, curRel string) error
	walk = func(curAbs, curRel string) error {
		if len(dirs)+len(files) >= maxItems {
			return fmt.Errorf("資料夾項目超過單次遞迴上限 (%d)", maxItems)
		}
		entries, err := client.ReadDir(curAbs)
		if err != nil {
			return err
		}
		for _, info := range entries {
			name := info.Name()
			childAbs := path.Join(curAbs, name)
			childRel := name
			if curRel != "" {
				childRel = curRel + "/" + name
			}
			if matchAnyExclude(excludePatterns, name, childRel) {
				continue
			}
			if info.IsDir() {
				dirs = append(dirs, childRel)
				if err := walk(childAbs, childRel); err != nil {
					return err
				}
			} else {
				files = append(files, sftpWalkFile{
					RelPath:    childRel,
					RemotePath: childAbs,
					Size:       info.Size(),
					ModTimeMs:  info.ModTime().UTC().UnixMilli(),
				})
			}
		}
		return nil
	}

	if err := walk(rootPath, ""); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("掃描遠端資料夾失敗: %v", err))
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"root":  rootPath,
		"dirs":  dirs,
		"files": files,
	})
}

func matchAnyExclude(patterns []string, name, relPath string) bool {
	if len(patterns) == 0 {
		return false
	}
	nameLower := strings.ToLower(name)
	relLower := strings.ToLower(relPath)
	for _, pat := range patterns {
		if ok, _ := path.Match(pat, nameLower); ok {
			return true
		}
		if strings.Contains(pat, "/") {
			if ok, _ := path.Match(pat, relLower); ok {
				return true
			}
		}
	}
	return false
}

const maxEditableFileSize = 2 << 20 // 2 MB

func (s *Server) handleSFTPReadText(w http.ResponseWriter, r *http.Request) {
	client, code, err := s.acquireSFTP(r)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}

	remotePath := strings.TrimSpace(r.URL.Query().Get("path"))
	if remotePath == "" {
		writeError(w, http.StatusBadRequest, "缺少檔案路徑")
		return
	}
	cleanPath := path.Clean(remotePath)

	info, err := client.Stat(cleanPath)
	if err != nil {
		writeError(w, http.StatusNotFound, fmt.Sprintf("找不到檔案: %v", err))
		return
	}
	if info.IsDir() {
		writeError(w, http.StatusBadRequest, "無法以文字編輯器開啟資料夾")
		return
	}
	if info.Size() > maxEditableFileSize {
		writeError(w, http.StatusBadRequest, "檔案超過 2 MB 上限，請改用下載方式處理")
		return
	}

	f, err := client.Open(cleanPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("開啟遠端檔案失敗: %v", err))
		return
	}
	defer f.Close()

	data, err := io.ReadAll(io.LimitReader(f, maxEditableFileSize+1))
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("讀取檔案內容失敗: %v", err))
		return
	}
	if len(data) > maxEditableFileSize {
		writeError(w, http.StatusBadRequest, "檔案超過 2 MB 上限")
		return
	}
	// Reject binary files containing NUL bytes in first 8 KB.
	checkLen := len(data)
	if checkLen > 8192 {
		checkLen = 8192
	}
	if bytes.IndexByte(data[:checkLen], 0) != -1 {
		writeError(w, http.StatusBadRequest, "此檔案為二進位格式（如圖片、壓縮檔或執行檔），無法以文字編輯器開啟")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"path":     cleanPath,
		"name":     path.Base(cleanPath),
		"content":  string(data),
		"size":     len(data),
		"mod_time": info.ModTime().UTC(),
	})
}

func (s *Server) handleSFTPWriteText(w http.ResponseWriter, r *http.Request) {
	client, code, err := s.acquireSFTP(r)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}

	r.Body = http.MaxBytesReader(nil, r.Body, maxEditableFileSize+64*1024)
	var body struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤或內容過大")
		return
	}

	cleanPath := path.Clean(strings.TrimSpace(body.Path))
	if cleanPath == "" || cleanPath == "/" || cleanPath == "." {
		writeError(w, http.StatusBadRequest, "無效的檔案路徑")
		return
	}

	n, err := sftp.SaveStream(client, cleanPath, strings.NewReader(body.Content))
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Sprintf("儲存遠端檔案失敗: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"path":    cleanPath,
		"size":    n,
		"message": "已儲存至遠端伺服器",
	})
}

const maxChmodItems = 20000

func (s *Server) handleSFTPChmod(w http.ResponseWriter, r *http.Request) {
	client, code, err := s.acquireSFTP(r)
	if err != nil {
		writeError(w, code, err.Error())
		return
	}

	var body struct {
		Paths          []string `json:"paths"`
		Mode           string   `json:"mode"`
		Recursive      bool     `json:"recursive"`
		RecursiveScope string   `json:"recursive_scope"` // "all" | "files" | "dirs"
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	if len(body.Paths) == 0 {
		writeError(w, http.StatusBadRequest, "請至少選擇一個遠端檔案或資料夾")
		return
	}

	modeStr := strings.TrimSpace(body.Mode)
	if len(modeStr) < 3 || len(modeStr) > 4 {
		writeError(w, http.StatusBadRequest, "權限格式錯誤，請輸入 3 或 4 位八進位數字（例如 755 或 644）")
		return
	}
	parsed, err := strconv.ParseUint(modeStr, 8, 32)
	if err != nil || parsed > 07777 {
		writeError(w, http.StatusBadRequest, "權限數值無效，僅允許 000～7777 的八進位數字")
		return
	}
	fileMode := os.FileMode(parsed)

	scope := strings.TrimSpace(body.RecursiveScope)
	if scope == "" {
		scope = "all"
	}
	if scope != "all" && scope != "files" && scope != "dirs" {
		writeError(w, http.StatusBadRequest, "無效的遞迴套用範圍")
		return
	}

	changed := 0
	var errs []string
	hitLimit := false

	applyOne := func(p string, isDir bool) {
		if body.Recursive {
			if scope == "files" && isDir {
				return
			}
			if scope == "dirs" && !isDir {
				return
			}
		}
		if err := client.Chmod(p, fileMode); err != nil {
			if len(errs) < 10 {
				errs = append(errs, fmt.Sprintf("%s: %v", p, err))
			}
			return
		}
		changed++
	}

	var walkDir func(dir string)
	walkDir = func(dir string) {
		if changed >= maxChmodItems {
			hitLimit = true
			return
		}
		infos, err := client.ReadDir(dir)
		if err != nil {
			if len(errs) < 10 {
				errs = append(errs, fmt.Sprintf("%s: %v", dir, err))
			}
			return
		}
		for _, info := range infos {
			if changed >= maxChmodItems {
				hitLimit = true
				return
			}
			if info.Mode()&os.ModeSymlink != 0 {
				continue
			}
			child := path.Join(dir, info.Name())
			isDir := info.IsDir()
			applyOne(child, isDir)
			if isDir {
				walkDir(child)
			}
		}
	}

	for _, raw := range body.Paths {
		cleanPath := path.Clean(strings.TrimSpace(raw))
		if cleanPath == "" || cleanPath == "." {
			continue
		}
		if cleanPath == "/" {
			writeError(w, http.StatusBadRequest, "基於安全考量，禁止直接修改根目錄 / 的權限")
			return
		}
		info, err := client.Lstat(cleanPath)
		if err != nil {
			if len(errs) < 10 {
				errs = append(errs, fmt.Sprintf("%s: %v", cleanPath, err))
			}
			continue
		}
		isDir := info.IsDir()
		applyOne(cleanPath, isDir)
		if body.Recursive && isDir && info.Mode()&os.ModeSymlink == 0 {
			walkDir(cleanPath)
		}
	}

	if changed == 0 && len(errs) > 0 {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("修改權限失敗: %s", errs[0]))
		return
	}

	msg := fmt.Sprintf("已將 %d 個項目的權限設為 %03o", changed, parsed)
	if hitLimit {
		msg += fmt.Sprintf("（已達單次上限 %d 個項目）", maxChmodItems)
	}
	if len(errs) > 0 {
		msg += fmt.Sprintf("，另有 %d 個項目發生錯誤", len(errs))
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"changed": changed,
		"mode":    fmt.Sprintf("%03o", parsed),
		"errors":  errs,
		"message": msg,
	})
}

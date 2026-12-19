package api

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"time"

	"webterm/internal/auth"
	"webterm/internal/store"
)

const ProxyTargetCookieName = "webterm_proxy_target"

type bookmarkPayload struct {
	Name      string `json:"name"`
	GroupName string `json:"group_name"`
	URL       string `json:"url"`
	Notes     string `json:"notes"`
}

func validateBookmarkPayload(p *bookmarkPayload) error {
	p.Name = strings.TrimSpace(p.Name)
	p.GroupName = strings.TrimSpace(p.GroupName)
	p.URL = strings.TrimSpace(p.URL)
	if p.Name == "" {
		return errors.New("請輸入網站名稱")
	}
	if p.GroupName == "" {
		p.GroupName = "內網管理"
	}
	u, err := url.Parse(p.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("請輸入完整的 http:// 或 https:// 網址")
	}
	return nil
}

func (s *Server) handleListBookmarks(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	list, err := s.store.ListWebBookmarks(u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取內網書籤失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bookmarks": list})
}

func (s *Server) handleCreateBookmark(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	var p bookmarkPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	if err := validateBookmarkPayload(&p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	created, err := s.store.CreateWebBookmark(&store.WebBookmark{
		UserID:    u.ID,
		Name:      p.Name,
		GroupName: p.GroupName,
		URL:       p.URL,
		Notes:     p.Notes,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "新增書籤失敗")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"bookmark": created})
}

func (s *Server) handleUpdateBookmark(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的書籤 ID")
		return
	}
	var p bookmarkPayload
	if err := decodeJSON(r, &p); err != nil {
		writeError(w, http.StatusBadRequest, "請求格式錯誤")
		return
	}
	if err := validateBookmarkPayload(&p); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	updated, err := s.store.UpdateWebBookmark(&store.WebBookmark{
		ID:        id,
		UserID:    u.ID,
		Name:      p.Name,
		GroupName: p.GroupName,
		URL:       p.URL,
		Notes:     p.Notes,
	})
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該書籤")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "更新書籤失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"bookmark": updated})
}

func (s *Server) handleDeleteBookmark(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的書籤 ID")
		return
	}
	err = s.store.DeleteWebBookmark(u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該書籤")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "刪除書籤失敗")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

var proxyTransport = &http.Transport{
	TLSClientConfig: &tls.Config{
		InsecureSkipVerify: true, // Allow self-signed HTTPS certs common on aaPanel / internal admin panels
	},
	MaxIdleConns:          100,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
}

// handleWebProxyLaunch sets the active proxy target cookie and redirects to the target's entry path
// so root-relative assets (/static/...) and AJAX calls work seamlessly on panels like aaPanel.
func (s *Server) handleWebProxyLaunch(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的書籤 ID")
		return
	}
	bm, err := s.store.GetWebBookmark(u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該內網書籤")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取書籤失敗")
		return
	}

	targetURL, err := url.Parse(bm.URL)
	if err != nil || targetURL.Host == "" {
		writeError(w, http.StatusBadRequest, "無效的目標網址")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     ProxyTargetCookieName,
		Value:    strconv.FormatInt(bm.ID, 10),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   12 * 3600,
	})

	// Proxy the initial entry URL directly at /webproxy/{id}/...
	entryPath := targetURL.Path
	if entryPath == "" {
		entryPath = "/"
	}
	dest := fmt.Sprintf("/webproxy/%d%s", bm.ID, entryPath)
	if targetURL.RawQuery != "" {
		dest += "?" + targetURL.RawQuery
	}
	http.Redirect(w, r, dest, http.StatusFound)
}

func (s *Server) handleWebProxyPath(w http.ResponseWriter, r *http.Request) {
	u := auth.UserFromContext(r.Context())
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "無效的書籤 ID")
		return
	}
	bm, err := s.store.GetWebBookmark(u.ID, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "找不到該內網書籤")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "讀取書籤失敗")
		return
	}

	prefix := fmt.Sprintf("/webproxy/%d", bm.ID)
	upstreamPath := strings.TrimPrefix(r.URL.Path, prefix)
	if upstreamPath == "" {
		upstreamPath = "/"
	}
	s.serveReverseProxy(w, r, bm, upstreamPath)
}

// TryServeFallbackProxy intercepts root-relative requests (e.g. /static/..., /site?..., /login)
// from an active proxied panel (like aaPanel) when the user is authenticated and has an active proxy cookie.
func (s *Server) TryServeFallbackProxy(w http.ResponseWriter, r *http.Request) bool {
	p := r.URL.Path
	// Never intercept WebTerm's own root or static assets.
	if p == "/" || p == "/index.html" ||
		strings.HasPrefix(p, "/api/") ||
		strings.HasPrefix(p, "/ws/") ||
		strings.HasPrefix(p, "/assets/") ||
		strings.HasPrefix(p, "/webproxy/") ||
		p == "/manifest.webmanifest" ||
		p == "/sw.js" ||
		p == "/icon-180.png" ||
		p == "/icon-192.png" ||
		p == "/icon-512.png" {
		return false
	}

	cookie, err := r.Cookie(ProxyTargetCookieName)
	if err != nil || cookie.Value == "" {
		return false
	}
	u := s.auth.AuthenticateRequest(r)
	if u == nil {
		return false
	}
	bmID, err := strconv.ParseInt(cookie.Value, 10, 64)
	if err != nil || bmID <= 0 {
		return false
	}
	bm, err := s.store.GetWebBookmark(u.ID, bmID)
	if err != nil {
		return false
	}

	s.serveReverseProxy(w, r, bm, p)
	return true
}

func (s *Server) serveReverseProxy(w http.ResponseWriter, r *http.Request, bm *store.WebBookmark, upstreamPath string) {
	targetURL, err := url.Parse(bm.URL)
	if err != nil || targetURL.Host == "" {
		writeError(w, http.StatusBadRequest, "目標網址無效")
		return
	}

	targetOrigin := &url.URL{
		Scheme: targetURL.Scheme,
		Host:   targetURL.Host,
	}

	proxy := httputil.NewSingleHostReverseProxy(targetOrigin)
	proxy.Transport = proxyTransport
	proxy.Director = func(req *http.Request) {
		req.URL.Scheme = targetOrigin.Scheme
		req.URL.Host = targetOrigin.Host
		req.URL.Path = upstreamPath
		req.Host = targetOrigin.Host
		// Strip WebTerm's own cookies before forwarding upstream.
		if cookies := req.Cookies(); len(cookies) > 0 {
			kept := make([]string, 0, len(cookies))
			for _, c := range cookies {
				if c.Name == auth.SessionCookieName || c.Name == ProxyTargetCookieName {
					continue
				}
				kept = append(kept, c.Name+"="+c.Value)
			}
			if len(kept) > 0 {
				req.Header.Set("Cookie", strings.Join(kept, "; "))
			} else {
				req.Header.Del("Cookie")
			}
		}
		if ref := req.Header.Get("Referer"); ref != "" {
			req.Header.Set("Referer", targetOrigin.Scheme+"://"+targetOrigin.Host+"/")
		}
		if orig := req.Header.Get("Origin"); orig != "" {
			req.Header.Set("Origin", targetOrigin.Scheme+"://"+targetOrigin.Host)
		}
	}

	proxy.ModifyResponse = func(resp *http.Response) error {
		// Allow rendering inside browser tab/iframe without X-Frame-Options conflict.
		resp.Header.Del("X-Frame-Options")
		resp.Header.Del("Content-Security-Policy")

		// Rewrite absolute Redirect Location pointing to upstream host back to /webproxy/{id}/...
		if loc := resp.Header.Get("Location"); loc != "" {
			if locURL, err := url.Parse(loc); err == nil {
				if locURL.Host == "" {
					if strings.HasPrefix(locURL.Path, "/") && !strings.HasPrefix(locURL.Path, "/webproxy/") {
						resp.Header.Set("Location", fmt.Sprintf("/webproxy/%d%s", bm.ID, loc))
					}
				} else if strings.EqualFold(locURL.Host, targetOrigin.Host) {
					q := ""
					if locURL.RawQuery != "" {
						q = "?" + locURL.RawQuery
					}
					resp.Header.Set("Location", fmt.Sprintf("/webproxy/%d%s%s", bm.ID, locURL.Path, q))
				}
			}
		}

		// Sanitize upstream Set-Cookie Domain & Path so browser accepts them on WebTerm's domain.
		if rawCookies := resp.Header.Values("Set-Cookie"); len(rawCookies) > 0 {
			resp.Header.Del("Set-Cookie")
			for _, sc := range rawCookies {
				resp.Header.Add("Set-Cookie", sanitizeSetCookie(sc))
			}
		}
		return nil
	}

	proxy.ErrorHandler = func(rw http.ResponseWriter, req *http.Request, pErr error) {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		rw.WriteHeader(http.StatusBadGateway)
		_, _ = fmt.Fprintf(rw, `<!doctype html><html lang="zh-Hant"><head><meta charset="utf-8"><title>無法連線</title></head><body style="background:#0d1117;color:#e6edf3;font-family:sans-serif;padding:32px;"><h2>無法透過辦公室代理連線至 %s</h2><p style="color:#f87171;">%v</p><p><a href="/" style="color:#38bdf8;">返回 WebTerm</a></p></body></html>`, targetOrigin.String(), pErr)
	}

	proxy.ServeHTTP(w, r)
}

func sanitizeSetCookie(raw string) string {
	parts := strings.Split(raw, ";")
	out := make([]string, 0, len(parts))
	for i, part := range parts {
		if i == 0 {
			out = append(out, strings.TrimSpace(part))
			continue
		}
		trimmed := strings.TrimSpace(part)
		lower := strings.ToLower(trimmed)
		if strings.HasPrefix(lower, "domain=") {
			continue
		}
		if strings.HasPrefix(lower, "path=") {
			out = append(out, "Path=/")
			continue
		}
		out = append(out, trimmed)
	}
	return strings.Join(out, "; ")
}

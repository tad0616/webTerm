package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"webterm/internal/config"
	"webterm/internal/crypto"
	"webterm/internal/store"
)

const SessionCookieName = "webterm_session"
const SessionTTL = 7 * 24 * time.Hour

type contextKey string

const (
	userContextKey  contextKey = "webterm_user"
	tokenContextKey contextKey = "webterm_api_token"
)

type attemptRecord struct {
	failures  int
	lockedTil time.Time
	lastSeen  time.Time
}

type Manager struct {
	cfg   *config.Config
	store *store.Store

	mu       sync.Mutex
	attempts map[string]*attemptRecord
}

func NewManager(cfg *config.Config, st *store.Store) *Manager {
	return &Manager{
		cfg:      cfg,
		store:    st,
		attempts: make(map[string]*attemptRecord),
	}
}

func UserFromContext(ctx context.Context) *store.User {
	u, _ := ctx.Value(userContextKey).(*store.User)
	return u
}

func TokenFromContext(ctx context.Context) *store.APIToken {
	t, _ := ctx.Value(tokenContextKey).(*store.APIToken)
	return t
}

func WithUserAndToken(ctx context.Context, u *store.User, t *store.APIToken) context.Context {
	ctx = context.WithValue(ctx, userContextKey, u)
	if t != nil {
		ctx = context.WithValue(ctx, tokenContextKey, t)
	}
	return ctx
}

func (m *Manager) AuthenticateRequest(r *http.Request) *store.User {
	cookie, err := r.Cookie(SessionCookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return nil
	}
	u, err := m.store.GetSessionUser(cookie.Value)
	if err != nil {
		return nil
	}
	return u
}

func (m *Manager) RequireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := m.AuthenticateRequest(r)
		if u == nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"未登入或登入已過期"}`))
			return
		}
		ctx := context.WithValue(r.Context(), userContextKey, u)
		next(w, r.WithContext(ctx))
	}
}

func HashAPIToken(rawToken string) string {
	sum := sha256.Sum256([]byte(rawToken))
	return hex.EncodeToString(sum[:])
}

// RequireAuthOrToken accepts either a normal logged-in Cookie Session OR an API Bearer Token
// with sufficient scope ("readonly" allows read-only endpoints; "exec" allows read + command execution).
func (m *Manager) RequireAuthOrToken(requiredScope string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u := m.AuthenticateRequest(r); u != nil {
			ctx := context.WithValue(r.Context(), userContextKey, u)
			next(w, r.WithContext(ctx))
			return
		}

		authz := strings.TrimSpace(r.Header.Get("Authorization"))
		if strings.HasPrefix(strings.ToLower(authz), "bearer ") {
			rawToken := strings.TrimSpace(authz[7:])
			if rawToken != "" {
				u, tok, err := m.store.LookupAPITokenByHash(HashAPIToken(rawToken), ClientIP(r))
				if err == nil && u != nil && tok != nil && tok.RevokedAt == nil &&
					(tok.ExpiresAt == nil || tok.ExpiresAt.After(time.Now().UTC())) {
					if requiredScope == "exec" && !tok.HasScope("exec:readonly") && !tok.HasScope("exec:remediate") {
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusForbidden)
						_, _ = w.Write([]byte(`{"error":"此 API 金鑰僅有唯讀權限，無法執行指令"}`))
						return
					}
					ctx := WithUserAndToken(r.Context(), u, tok)
					next(w, r.WithContext(ctx))
					return
				}
			}
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"未登入或無效的 API 金鑰"}`))
	}
}

func (m *Manager) IssueSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	token, err := crypto.RandomToken(32)
	if err != nil {
		return err
	}
	expiresAt := time.Now().Add(SessionTTL)
	if err := m.store.CreateSession(token, userID, expiresAt); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   m.isHTTPS(r),
		Expires:  expiresAt,
		MaxAge:   int(SessionTTL.Seconds()),
	})
	return nil
}

func (m *Manager) ClearSession(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(SessionCookieName); err == nil && cookie.Value != "" {
		_ = m.store.DeleteSession(cookie.Value)
	}
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   m.isHTTPS(r),
		MaxAge:   -1,
		Expires:  time.Unix(0, 0),
	})
}

func (m *Manager) isHTTPS(r *http.Request) bool {
	if m.cfg.SecureCookie || r.TLS != nil {
		return true
	}
	return strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[0])
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (m *Manager) IsRateLimited(r *http.Request) (bool, time.Duration) {
	ip := ClientIP(r)
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.attempts[ip]
	if !ok {
		return false, 0
	}
	now := time.Now()
	if now.Before(rec.lockedTil) {
		return true, time.Until(rec.lockedTil)
	}
	if now.Sub(rec.lastSeen) > 10*time.Minute {
		delete(m.attempts, ip)
	}
	return false, 0
}

func (m *Manager) RecordLoginFailure(r *http.Request) {
	ip := ClientIP(r)
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	rec, ok := m.attempts[ip]
	if !ok || now.Sub(rec.lastSeen) > 10*time.Minute {
		rec = &attemptRecord{}
		m.attempts[ip] = rec
	}
	rec.failures++
	rec.lastSeen = now
	if rec.failures >= 10 {
		rec.lockedTil = now.Add(5 * time.Minute)
		rec.failures = 0
	}
}

func (m *Manager) RecordLoginSuccess(r *http.Request) {
	ip := ClientIP(r)
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.attempts, ip)
}

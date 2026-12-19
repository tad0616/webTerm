package api

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"webterm/internal/auth"
)

// API tokens (even with exec scopes) must not reach the legacy exec routes,
// which have no argv policy or group scope checks.
func TestLegacyExecRoutesRejectAPITokens(t *testing.T) {
	srv, mux, u, tnHost, clientHost := setupTestServer(t)
	readonlyTok, _ := issueTestToken(t, srv.store, u.ID, "ro tn", []string{"exec:readonly"}, []string{"tn"}, nil)
	remediateTok, _ := issueTestToken(t, srv.store, u.ID, "remediate all", []string{"exec:readonly", "exec:remediate"}, nil, nil)

	routes := []struct {
		target string
		body   any
	}{
		{fmt.Sprintf("/api/hosts/%d/exec", clientHost.ID), map[string]any{"command": "rm -rf /tmp/x"}},
		{fmt.Sprintf("/api/hosts/%d/exec", tnHost.ID), map[string]any{"command": "id"}},
		{"/api/hosts/exec-batch", map[string]any{"host_ids": []int64{tnHost.ID, clientHost.ID}, "command": "rm -rf /tmp/x"}},
	}
	for _, tok := range []string{readonlyTok, remediateTok} {
		for _, rt := range routes {
			rec := doV1Req(mux, "POST", rt.target, tok, rt.body)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("POST %s with token: expected 401, got %d: %s", rt.target, rec.Code, rec.Body.String())
			}
		}
	}
}

// A logged-in browser session must still pass authentication on the legacy routes.
func TestLegacyExecRoutesStillAcceptSession(t *testing.T) {
	srv, mux, u, _, _ := setupTestServer(t)
	sessTok := "test-session-token-0123456789abcdef"
	if err := srv.store.CreateSession(sessTok, u.ID, time.Now().Add(time.Hour)); err != nil {
		t.Fatalf("create session: %v", err)
	}
	for _, target := range []string{"/api/hosts/exec-batch", "/api/hosts/999999/exec"} {
		req := httptest.NewRequest("POST", target, strings.NewReader("{}"))
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: auth.SessionCookieName, Value: sessTok})
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code == http.StatusUnauthorized {
			t.Fatalf("POST %s with session: unexpected 401: %s", target, rec.Body.String())
		}
	}
}

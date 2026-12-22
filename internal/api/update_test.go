package api

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"webterm/internal/version"
)

const (
	shaOld    = "1111111111111111111111111111111111111111"
	shaLatest = "3333333333333333333333333333333333333333"
)

func fakeGitHub(t *testing.T, hits *int) *httptest.Server {
	t.Helper()
	commit := func(sha, msg, date string) string {
		return fmt.Sprintf(`{"sha":%q,"html_url":"https://github.com/o/r/commit/%s","commit":{"message":%q,"committer":{"date":%q}}}`, sha, sha, msg, date)
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*hits++
		if r.Header.Get("User-Agent") == "" {
			t.Error("GitHub requires a User-Agent")
		}
		switch {
		case r.URL.Path == "/repos/o/r/commits/master":
			fmt.Fprint(w, commit(shaLatest, "feat: 手機儀表板\n\n詳細說明", "2026-12-22T01:00:00Z"))
		case r.URL.Path == "/repos/o/r/compare/"+shaOld+"...master":
			fmt.Fprintf(w, `{"status":"ahead","ahead_by":2,"behind_by":0,"html_url":"https://github.com/o/r/compare/x...master","commits":[%s,%s]}`,
				commit("2222222222222222222222222222222222222222", "fix: 2FA 自動送出", "2026-12-22T00:30:00Z"),
				commit(shaLatest, "feat: 手機儀表板", "2026-12-22T01:00:00Z"))
		case strings.HasPrefix(r.URL.Path, "/repos/o/r/compare/"):
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

func TestUpdateCheck(t *testing.T) {
	hits := 0
	gh := fakeGitHub(t, &hits)
	defer gh.Close()
	defer func(c string) { version.Commit = c }(version.Commit)

	u := newUpdateChecker(true, "o/r", "master")
	u.apiBase = gh.URL
	ctx := context.Background()

	version.Commit = shaOld
	st, _ := u.Status(ctx, false)
	if st.Status != "update_available" || st.Behind != 2 || len(st.Commits) != 2 || st.Commits[0].Short != "3333333" || st.Commits[0].Message != "feat: 手機儀表板" {
		t.Fatalf("update available: %+v", st)
	}
	if st.Latest == nil || st.Latest.Message != "feat: 手機儀表板" || st.CompareURL == "" {
		t.Fatalf("latest: %+v", st.Latest)
	}
	// Cached: no new GitHub calls; manual check within a minute is refused politely.
	before := hits
	if st2, _ := u.Status(ctx, false); st2.Status != "update_available" || hits != before {
		t.Fatal("result should be cached")
	}
	if _, err := u.Status(ctx, true); err != errTooSoon || hits != before {
		t.Fatal("manual re-check within a minute should be refused")
	}

	// Up to date.
	version.Commit = shaLatest
	u.last = nil
	if st, _ = u.Status(ctx, false); st.Status != "up_to_date" || st.Behind != 0 {
		t.Fatalf("up to date: %+v", st)
	}
	// Commit not on GitHub (local build of an unpushed commit).
	version.Commit = "9999999999999999999999999999999999999999"
	u.last = nil
	if st, _ = u.Status(ctx, false); st.Status != "unknown_commit" || st.Latest == nil {
		t.Fatalf("unknown commit: %+v", st)
	}
	// GitHub unreachable / wrong repo → error, not a crash.
	u2 := newUpdateChecker(true, "o/missing", "master")
	u2.apiBase = gh.URL
	if st, _ = u2.Status(ctx, false); st.Status != "error" || st.Error == "" {
		t.Fatalf("error: %+v", st)
	}
	// Disabled, and invalid repo names are never queried.
	before = hits
	for _, c := range []*updateChecker{newUpdateChecker(false, "o/r", "master"), newUpdateChecker(true, "../evil", "master")} {
		c.apiBase = gh.URL
		if st, _ = c.Status(ctx, true); st.Status != "disabled" {
			t.Fatalf("disabled: %+v", st)
		}
	}
	if hits != before {
		t.Fatal("disabled checker must not contact GitHub")
	}
}

func TestUpdateEndpointsRequireLogin(t *testing.T) {
	srv, mux, u, _, _ := setupTestServer(t)
	srv.updates = newUpdateChecker(false, "o/r", "master")
	if rec := dashGet(mux, "/api/system/update", nil); rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous: %d", rec.Code)
	}
	c := sessionCookie(t, srv, u.ID)
	rec := dashGet(mux, "/api/system/update?cached=1", c)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"status":"disabled"`) {
		t.Fatalf("status: %d %s", rec.Code, rec.Body.String())
	}
}

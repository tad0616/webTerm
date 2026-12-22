package api

// Update check: compares the commit this binary was built from with the
// latest commit on GitHub (default tad0616/webTerm @ master). Notify only —
// nothing is downloaded or installed. Results are cached for 6 hours; a
// manual check is allowed at most once a minute. Turn off with
// WEBTERM_UPDATE_CHECK=false.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"webterm/internal/version"
)

const (
	updateCacheTTL     = 6 * time.Hour
	updateManualMinGap = time.Minute
	updateMaxCommits   = 30
)

var repoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)

type updateCommit struct {
	SHA     string `json:"sha"`
	Short   string `json:"short"`
	Message string `json:"message"` // first line
	Date    string `json:"date"`
	URL     string `json:"url"`
}

type UpdateStatus struct {
	Enabled    bool           `json:"enabled"`
	Repo       string         `json:"repo"`
	Branch     string         `json:"branch"`
	RepoURL    string         `json:"repo_url"`
	Current    version.Info   `json:"current"`
	Status     string         `json:"status"` // disabled|unchecked|up_to_date|update_available|local_newer|unknown_commit|no_version|error
	Behind     int            `json:"behind"` // commits on GitHub not in this build
	Ahead      int            `json:"ahead"`  // commits in this build not on GitHub
	Latest     *updateCommit  `json:"latest"`
	Commits    []updateCommit `json:"commits"` // newest first, at most updateMaxCommits
	CompareURL string         `json:"compare_url"`
	CheckedAt  *time.Time     `json:"checked_at"`
	Error      string         `json:"error"`
	Notice     string         `json:"notice,omitempty"`
}

type updateChecker struct {
	mu        sync.Mutex
	client    *http.Client
	apiBase   string // https://api.github.com (tests override)
	repo      string
	branch    string
	enabled   bool
	last      *UpdateStatus
	lastFetch time.Time
}

func newUpdateChecker(enabled bool, repo, branch string) *updateChecker {
	if !repoPattern.MatchString(repo) || strings.Contains(repo, "..") {
		enabled = false
	}
	return &updateChecker{
		client:  &http.Client{Timeout: 10 * time.Second},
		apiBase: "https://api.github.com",
		repo:    repo, branch: branch, enabled: enabled,
	}
}

// withAPIBase points the checker at another GitHub API (e.g. GitHub Enterprise:
// https://ghe.example.com/api/v3). Only http(s) URLs are accepted.
func (u *updateChecker) withAPIBase(base string) *updateChecker {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if pu, err := url.Parse(base); err == nil && (pu.Scheme == "https" || pu.Scheme == "http") && pu.Host != "" {
		u.apiBase = base
	}
	return u
}

func (u *updateChecker) base() UpdateStatus {
	return UpdateStatus{
		Enabled: u.enabled, Repo: u.repo, Branch: u.branch,
		RepoURL: "https://github.com/" + u.repo, Current: version.Get(), Commits: []updateCommit{},
	}
}

// Status returns the cached result, refreshing it when stale (or forced).
func (u *updateChecker) Status(ctx context.Context, force bool) (UpdateStatus, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.enabled {
		st := u.base()
		st.Status = "disabled"
		return st, nil
	}
	now := time.Now()
	if force && u.last != nil && now.Sub(u.lastFetch) < updateManualMinGap {
		return *u.last, errTooSoon
	}
	if !force && u.last != nil && now.Sub(u.lastFetch) < updateCacheTTL {
		return *u.last, nil
	}
	st := u.fetch(ctx)
	st.CheckedAt = &now
	u.last, u.lastFetch = &st, now
	return st, nil
}

// Cached returns the last result without contacting GitHub.
func (u *updateChecker) Cached() UpdateStatus {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.last != nil {
		return *u.last
	}
	st := u.base()
	st.Status = "unchecked"
	if !u.enabled {
		st.Status = "disabled"
	}
	return st
}

var errTooSoon = errors.New("too soon")

type ghCommit struct {
	SHA     string `json:"sha"`
	HTMLURL string `json:"html_url"`
	Commit  struct {
		Message string `json:"message"`
		Author  struct {
			Date string `json:"date"`
		} `json:"author"`
		Committer struct {
			Date string `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
}

func (c ghCommit) toUpdate() updateCommit {
	msg := strings.TrimSpace(strings.SplitN(c.Commit.Message, "\n", 2)[0])
	if r := []rune(msg); len(r) > 200 {
		msg = string(r[:200]) + "…"
	}
	date := c.Commit.Committer.Date
	if date == "" {
		date = c.Commit.Author.Date
	}
	short := c.SHA
	if len(short) > 7 {
		short = short[:7]
	}
	return updateCommit{SHA: c.SHA, Short: short, Message: msg, Date: date, URL: c.HTMLURL}
}

func (u *updateChecker) get(ctx context.Context, path string, out any) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.apiBase+path, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "WebTerm-update-check")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := u.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden && resp.Header.Get("X-RateLimit-Remaining") == "0" {
		return http.StatusTooManyRequests, nil
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, nil
	}
	return resp.StatusCode, json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 4<<20)).Decode(out)
}

func ghError(code int, err error) string {
	switch {
	case err != nil:
		return "無法連線 GitHub：" + err.Error()
	case code == http.StatusTooManyRequests:
		return "GitHub 查詢次數已達上限，請稍後再試"
	case code == http.StatusForbidden:
		return "GitHub 拒絕存取（HTTP 403），請確認網路或 proxy 是否允許連到 api.github.com"
	case code == http.StatusNotFound:
		return "找不到 GitHub 專案或分支"
	}
	return fmt.Sprintf("GitHub 回應 HTTP %d", code)
}

func (u *updateChecker) fetch(parent context.Context) UpdateStatus {
	ctx, cancel := context.WithTimeout(parent, 12*time.Second)
	defer cancel()
	st := u.base()
	repoPath := "/repos/" + u.repo

	var latest ghCommit
	code, err := u.get(ctx, repoPath+"/commits/"+url.PathEscape(u.branch), &latest)
	if err != nil || code != http.StatusOK {
		st.Status, st.Error = "error", ghError(code, err)
		return st
	}
	lc := latest.toUpdate()
	st.Latest = &lc

	cur := st.Current.Commit
	if cur == "" {
		st.Status = "no_version"
		return st
	}
	if strings.EqualFold(cur, latest.SHA) {
		st.Status = "up_to_date"
		return st
	}
	// base = this build, head = branch: ahead_by = updates available, behind_by = local-only commits.
	var cmp struct {
		Status   string     `json:"status"`
		AheadBy  int        `json:"ahead_by"`
		BehindBy int        `json:"behind_by"`
		HTMLURL  string     `json:"html_url"`
		Commits  []ghCommit `json:"commits"`
	}
	code, err = u.get(ctx, fmt.Sprintf("%s/compare/%s...%s", repoPath, url.PathEscape(cur), url.PathEscape(u.branch)), &cmp)
	if err != nil {
		st.Status, st.Error = "error", ghError(code, err)
		return st
	}
	if code == http.StatusNotFound || code == http.StatusUnprocessableEntity {
		st.Status = "unknown_commit" // built from a commit that is not on GitHub
		return st
	}
	if code != http.StatusOK {
		st.Status, st.Error = "error", ghError(code, nil)
		return st
	}
	st.Behind, st.Ahead, st.CompareURL = cmp.AheadBy, cmp.BehindBy, cmp.HTMLURL
	for i := len(cmp.Commits) - 1; i >= 0 && len(st.Commits) < updateMaxCommits; i-- {
		st.Commits = append(st.Commits, cmp.Commits[i].toUpdate())
	}
	switch {
	case st.Behind > 0:
		st.Status = "update_available"
	case st.Ahead > 0:
		st.Status = "local_newer"
	default:
		st.Status = "up_to_date"
	}
	return st
}

// ---------- HTTP ----------

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("cached") == "1" {
		writeJSON(w, http.StatusOK, s.updates.Cached())
		return
	}
	st, _ := s.updates.Status(r.Context(), false)
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleUpdateCheckNow(w http.ResponseWriter, r *http.Request) {
	st, err := s.updates.Status(r.Context(), true)
	if errors.Is(err, errTooSoon) {
		st.Notice = "剛剛已檢查過，請一分鐘後再試"
	}
	writeJSON(w, http.StatusOK, st)
}

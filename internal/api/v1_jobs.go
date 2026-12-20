package api

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"webterm/internal/auth"
	"webterm/internal/store"
)

// Async exec jobs (ISSUES P2: long commands need a request/job id, status,
// cancel and incremental output). Jobs live in memory; they are lost when
// WebTerm restarts (any still-running remote process is then left alone —
// its ID and PID are in the audit log).

const (
	JobRunning   = "running"
	JobSucceeded = "succeeded" // exit code 0
	JobFailed    = "failed"    // non-zero exit code
	JobTimedOut  = "timed_out"
	JobCanceled  = "canceled"
	JobError     = "error" // could not connect / start

	maxAsyncJobsPerToken = 4
	jobRetention         = time.Hour
	maxRetainedJobs      = 300

	ErrCodeJobAlreadyRunning = "job_already_running"
	ErrCodeJobNotFound       = "job_not_found"
)

type execJob struct {
	ID            string
	UserID        int64
	TokenID       int64
	TokenName     string
	HostPublicID  string
	HostName      string
	HostGroup     string
	Argv          []string
	TimeoutSec    int
	CreatedAt     time.Time
	StartedAt     time.Time
	FinishedAt    *time.Time
	Status        string
	ExitCode      *int
	RemoteProcess string
	RemotePID     int
	Error         string
	stdout        *liveBuffer
	stderr        *liveBuffer
	cancel        chan struct{}
	cancelOnce    sync.Once
	dedupeKey     string
}

type jobManager struct {
	mu   sync.Mutex
	jobs map[string]*execJob
}

func newJobManager() *jobManager { return &jobManager{jobs: make(map[string]*execJob)} }

func (m *jobManager) pruneLocked(now time.Time) {
	for id, j := range m.jobs {
		if j.FinishedAt != nil && now.Sub(*j.FinishedAt) > jobRetention {
			delete(m.jobs, id)
		}
	}
	if len(m.jobs) <= maxRetainedJobs {
		return
	}
	finished := make([]*execJob, 0)
	for _, j := range m.jobs {
		if j.FinishedAt != nil {
			finished = append(finished, j)
		}
	}
	sort.Slice(finished, func(a, b int) bool { return finished[a].FinishedAt.Before(*finished[b].FinishedAt) })
	for i := 0; i < len(finished) && len(m.jobs) > maxRetainedJobs; i++ {
		delete(m.jobs, finished[i].ID)
	}
}

func (m *jobManager) get(id string) *execJob {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.jobs[id]
}

type jobView struct {
	JobID         string   `json:"job_id"`
	RequestID     string   `json:"request_id"`
	HostID        string   `json:"host_id"`
	HostName      string   `json:"host_name"`
	Argv          []string `json:"argv"`
	Status        string   `json:"status"`
	Done          bool     `json:"done"`
	ExitCode      *int     `json:"exit_code"`
	TimeoutSec    int      `json:"timeout_sec"`
	CreatedAt     string   `json:"created_at"`
	FinishedAt    *string  `json:"finished_at"`
	DurationMs    int64    `json:"duration_ms"`
	RemoteProcess string   `json:"remote_process"`
	RemotePID     int      `json:"remote_pid,omitempty"`
	Error         string   `json:"error,omitempty"`
	Stdout        *string  `json:"stdout,omitempty"`
	Stderr        *string  `json:"stderr,omitempty"`
	Truncated     bool     `json:"truncated"`
	StatusURL     string   `json:"status_url"`
	OutputURL     string   `json:"output_url"`
	CancelURL     string   `json:"cancel_url"`
	AllowlistVer  string   `json:"allowlist_version"`
}

func (m *jobManager) view(j *execJob, withOutput bool) jobView {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := jobView{
		JobID: j.ID, RequestID: j.ID, HostID: j.HostPublicID, HostName: j.HostName, Argv: j.Argv,
		Status: j.Status, Done: j.Status != JobRunning, ExitCode: j.ExitCode, TimeoutSec: j.TimeoutSec,
		CreatedAt: j.CreatedAt.Format(time.RFC3339), RemoteProcess: j.RemoteProcess, RemotePID: j.RemotePID,
		Error: j.Error, Truncated: j.stdout.Truncated() || j.stderr.Truncated(),
		StatusURL: "/api/v1/jobs/" + j.ID, OutputURL: "/api/v1/jobs/" + j.ID + "/output",
		CancelURL: "/api/v1/jobs/" + j.ID + "/cancel", AllowlistVer: AllowlistVersion,
	}
	end := time.Now()
	if j.FinishedAt != nil {
		f := j.FinishedAt.Format(time.RFC3339)
		v.FinishedAt = &f
		end = *j.FinishedAt
	}
	v.DurationMs = end.Sub(j.StartedAt).Milliseconds()
	if withOutput {
		so, se := j.stdout.String(), j.stderr.String()
		v.Stdout, v.Stderr = &so, &se
	}
	return v
}

// startAsyncExec creates and launches a job. Returns (job, existingRunningJob, error-code).
func (s *Server) startAsyncExec(u *store.User, tok *store.APIToken, host *store.Host, argv []string, timeout time.Duration, clientIP string) (*execJob, *execJob, string) {
	m := s.jobs
	now := time.Now()
	dedupe := fmt.Sprintf("%d|%s|%s", u.ID, host.PublicID, strings.Join(argv, "\x00"))

	m.mu.Lock()
	m.pruneLocked(now)
	running := 0
	for _, j := range m.jobs {
		if j.Status != JobRunning {
			continue
		}
		if j.dedupeKey == dedupe {
			m.mu.Unlock()
			return nil, j, ErrCodeJobAlreadyRunning
		}
		if j.TokenID == tok.ID {
			running++
		}
	}
	if running >= maxAsyncJobsPerToken {
		m.mu.Unlock()
		return nil, nil, ErrCodeConcurrencyLimited
	}
	j := &execJob{
		ID: newRequestID("job_"), UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name,
		HostPublicID: host.PublicID, HostName: host.Name, HostGroup: host.GroupName, Argv: argv,
		TimeoutSec: int(timeout / time.Second), CreatedAt: now, StartedAt: now, Status: JobRunning,
		RemoteProcess: RemoteRunning, stdout: newLiveBuffer(v1MaxOutputBytes), stderr: newLiveBuffer(v1MaxOutputBytes),
		cancel: make(chan struct{}), dedupeKey: dedupe,
	}
	m.jobs[j.ID] = j
	m.mu.Unlock()

	hostCopy := *host
	go func() {
		res := s.asyncRunner()(context.Background(), u.ID, &hostCopy, remoteRunSpec{
			Command: FormatPOSIXArgv(argv), Timeout: timeout, Stdout: j.stdout, Stderr: j.stderr, Cancel: j.cancel,
		})
		fin := time.Now()
		m.mu.Lock()
		j.FinishedAt = &fin
		j.RemoteProcess = res.RemoteProcess
		j.RemotePID = res.RemotePID
		switch {
		case res.DialErr != "" && res.RemoteProcess == RemoteNotStarted:
			j.Status, j.Error = JobError, res.DialErr
		case res.Canceled:
			j.Status = JobCanceled
		case res.TimedOut:
			j.Status = JobTimedOut
		case res.DialErr != "":
			j.Status, j.Error = JobError, res.DialErr
		default:
			ec := res.ExitCode
			j.ExitCode = &ec
			if ec == 0 {
				j.Status = JobSucceeded
			} else {
				j.Status = JobFailed
			}
		}
		status := j.Status
		var exitPtr *int
		if j.ExitCode != nil {
			ec := *j.ExitCode
			exitPtr = &ec
		}
		m.mu.Unlock()
		s.store.AddAPIAuditLog(store.APIAuditLog{
			UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP,
			Method: "JOB", Endpoint: "/api/v1/jobs/" + j.ID, HostPublicID: host.PublicID, HostName: host.Name,
			ActionSummary: truncateSummary(fmt.Sprintf("async exec finished status=%s remote_process=%s pid=%d: %s", status, res.RemoteProcess, res.RemotePID, strings.Join(argv, " "))),
			Decision:      "allowed", ErrorCode: jobErrorCode(status), ExitCode: exitPtr, DurationMs: res.Duration.Milliseconds(),
		})
	}()
	return j, nil, ""
}

func jobErrorCode(status string) string {
	switch status {
	case JobTimedOut:
		return ErrCodeTimeout
	case JobError:
		return ErrCodeHostUnreachable
	case JobCanceled:
		return "canceled"
	}
	return ""
}

func truncateSummary(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}

// asyncRunner allows tests to replace remote execution.
func (s *Server) asyncRunner() func(context.Context, int64, *store.Host, remoteRunSpec) remoteRunResult {
	if s.remoteRun != nil {
		return s.remoteRun
	}
	return s.runRemote
}

// lookupJobForToken enforces ownership + host scope.
func (s *Server) lookupJobForToken(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) *execJob {
	id := strings.TrimSpace(r.PathValue("id"))
	j := s.jobs.get(id)
	if j == nil || j.UserID != u.ID || !tok.AllowsGroup(j.HostGroup) {
		writeV1Error(w, http.StatusNotFound, ErrCodeJobNotFound, "找不到此 job（可能已超過 1 小時保留期、WebTerm 已重啟，或不在金鑰授權範圍內）")
		return nil
	}
	return j
}

func (s *Server) handleV1GetJob(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	j := s.lookupJobForToken(w, r, u, tok)
	if j == nil {
		return
	}
	w.Header().Set("X-Request-ID", j.ID)
	writeJSON(w, http.StatusOK, s.jobs.view(j, true))
}

func (s *Server) handleV1JobOutput(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	j := s.lookupJobForToken(w, r, u, tok)
	if j == nil {
		return
	}
	q := r.URL.Query()
	so, _ := strconv.Atoi(q.Get("stdout_offset"))
	eo, _ := strconv.Atoi(q.Get("stderr_offset"))
	outChunk, nextOut := j.stdout.ReadAt(so)
	errChunk, nextErr := j.stderr.ReadAt(eo)
	v := s.jobs.view(j, false)
	w.Header().Set("X-Request-ID", j.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"job_id":             j.ID,
		"status":             v.Status,
		"done":               v.Done,
		"exit_code":          v.ExitCode,
		"stdout":             outChunk,
		"stderr":             errChunk,
		"next_stdout_offset": nextOut,
		"next_stderr_offset": nextErr,
		"truncated":          v.Truncated,
		"remote_process":     v.RemoteProcess,
	})
}

func (s *Server) handleV1CancelJob(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	j := s.lookupJobForToken(w, r, u, tok)
	if j == nil {
		return
	}
	s.store.AddAPIAuditLog(store.APIAuditLog{
		UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: auth.ClientIP(r),
		Method: r.Method, Endpoint: r.URL.Path, HostPublicID: j.HostPublicID, HostName: j.HostName,
		ActionSummary: "cancel job " + j.ID, Decision: "allowed",
	})
	j.cancelOnce.Do(func() { close(j.cancel) })
	// Wait briefly for termination so the caller gets a definitive remote_process.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s.jobs.view(j, false).Done {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	w.Header().Set("X-Request-ID", j.ID)
	writeJSON(w, http.StatusOK, s.jobs.view(j, true))
}

func (s *Server) handleV1ListJobs(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	s.jobs.mu.Lock()
	s.jobs.pruneLocked(time.Now())
	list := make([]*execJob, 0)
	for _, j := range s.jobs.jobs {
		if j.UserID == u.ID && tok.AllowsGroup(j.HostGroup) && (status == "" || j.Status == status) {
			list = append(list, j)
		}
	}
	s.jobs.mu.Unlock()
	sort.Slice(list, func(a, b int) bool { return list[a].CreatedAt.After(list[b].CreatedAt) })
	out := make([]jobView, 0, len(list))
	for _, j := range list {
		out = append(out, s.jobs.view(j, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"jobs": out, "count": len(out)})
}

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"webterm/internal/store"
)

// fakeRemote simulates a remote command that prints and waits until done/cancel/timeout.
func fakeRemote(runFor time.Duration, exit int) func(context.Context, int64, *store.Host, remoteRunSpec) remoteRunResult {
	return func(ctx context.Context, _ int64, _ *store.Host, spec remoteRunSpec) remoteRunResult {
		start := time.Now()
		_, _ = spec.Stdout.Write([]byte("line1\n"))
		t := time.NewTimer(runFor)
		defer t.Stop()
		to := time.NewTimer(spec.Timeout)
		defer to.Stop()
		cancel := spec.Cancel
		if cancel == nil {
			cancel = make(chan struct{})
		}
		select {
		case <-t.C:
			_, _ = spec.Stdout.Write([]byte("line2\n"))
			return remoteRunResult{ExitCode: exit, RemoteProcess: RemoteExited, Duration: time.Since(start), RemotePID: 4242}
		case <-to.C:
			return remoteRunResult{ExitCode: -1, TimedOut: true, RemoteProcess: RemoteTerminated, Duration: time.Since(start), RemotePID: 4242}
		case <-cancel:
			return remoteRunResult{ExitCode: -1, Canceled: true, RemoteProcess: RemoteTerminated, Duration: time.Since(start), RemotePID: 4242}
		}
	}
}

func waitJob(t *testing.T, mux *http.ServeMux, tok, id string) map[string]any {
	t.Helper()
	for i := 0; i < 100; i++ {
		rec := doV1Req(mux, "GET", "/api/v1/jobs/"+id, tok, nil)
		var v map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		if v["done"] == true {
			return v
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("job %s never finished", id)
	return nil
}

func TestAsyncJobLifecycleOutputAndCancel(t *testing.T) {
	srv, mux, u, tnHost, clientHost := setupTestServer(t)
	tok, _ := issueTestToken(t, srv.store, u.ID, "jobs", []string{"exec:readonly"}, []string{"tn"}, nil)
	srv.tokenLimiter = newTokenRateLimiter(1000, 10)
	srv.remoteRun = fakeRemote(150*time.Millisecond, 0)

	rec := doV1Req(mux, "POST", "/api/v1/hosts/"+tnHost.PublicID+"/exec", tok, map[string]any{"argv": []string{"certbot", "certificates"}, "async": true, "timeout_sec": 300})
	if rec.Code != http.StatusAccepted {
		t.Fatalf("async exec: %d %s", rec.Code, rec.Body.String())
	}
	var job map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	id := job["job_id"].(string)
	if !strings.HasPrefix(id, "job_") || rec.Header().Get("X-Request-ID") != id || job["status"] != JobRunning {
		t.Fatalf("job response: %s", rec.Body.String())
	}
	// Same argv on same host while running → 409 with existing job id (avoids certbot lock races).
	rec = doV1Req(mux, "POST", "/api/v1/hosts/"+tnHost.PublicID+"/exec", tok, map[string]any{"argv": []string{"certbot", "certificates"}, "async": true})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), id) {
		t.Fatalf("dedupe: %d %s", rec.Code, rec.Body.String())
	}
	// Incremental output.
	for i := 0; i < 50; i++ {
		rec = doV1Req(mux, "GET", "/api/v1/jobs/"+id+"/output?stdout_offset=0", tok, nil)
		if strings.Contains(rec.Body.String(), "line1") {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(rec.Body.String(), "line1") {
		t.Fatalf("output: %s", rec.Body.String())
	}
	done := waitJob(t, mux, tok, id)
	if done["status"] != JobSucceeded || done["exit_code"].(float64) != 0 || done["remote_process"] != RemoteExited || !strings.Contains(done["stdout"].(string), "line2") {
		t.Fatalf("finished job: %+v", done)
	}
	rec = doV1Req(mux, "GET", "/api/v1/jobs/"+id+"/output?stdout_offset=6", tok, nil)
	if !strings.Contains(rec.Body.String(), `"stdout":"line2\n"`) {
		t.Fatalf("offset read: %s", rec.Body.String())
	}

	// Cancel a long job.
	srv.remoteRun = fakeRemote(time.Hour, 0)
	rec = doV1Req(mux, "POST", "/api/v1/hosts/"+tnHost.PublicID+"/exec", tok, map[string]any{"argv": []string{"vmstat", "5", "12"}, "async": true})
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	id2 := job["job_id"].(string)
	rec = doV1Req(mux, "POST", "/api/v1/jobs/"+id2+"/cancel", tok, nil)
	var c map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &c)
	if c["status"] != JobCanceled || c["remote_process"] != RemoteTerminated {
		t.Fatalf("cancel: %s", rec.Body.String())
	}

	// Timeout.
	srv.remoteRun = func(ctx context.Context, uid int64, h *store.Host, spec remoteRunSpec) remoteRunResult {
		spec.Timeout = 50 * time.Millisecond
		return fakeRemote(time.Hour, 0)(ctx, uid, h, spec)
	}
	rec = doV1Req(mux, "POST", "/api/v1/hosts/"+tnHost.PublicID+"/exec", tok, map[string]any{"argv": []string{"uptime"}, "async": true})
	_ = json.Unmarshal(rec.Body.Bytes(), &job)
	to := waitJob(t, mux, tok, job["job_id"].(string))
	if to["status"] != JobTimedOut || to["remote_process"] != RemoteTerminated {
		t.Fatalf("timeout job: %+v", to)
	}

	// Scope: another token limited to a different group cannot see the job; list works.
	other, _ := issueTestToken(t, srv.store, u.ID, "other", []string{"exec:readonly"}, []string{"客戶"}, nil)
	if rec := doV1Req(mux, "GET", "/api/v1/jobs/"+id, other, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("cross-scope job visible: %d", rec.Code)
	}
	rec = doV1Req(mux, "GET", "/api/v1/jobs", tok, nil)
	if !strings.Contains(rec.Body.String(), `"count":3`) {
		t.Fatalf("list jobs: %s", rec.Body.String())
	}
	_ = clientHost
	// Async still enforces the readonly allowlist.
	rec = doV1Req(mux, "POST", "/api/v1/hosts/"+tnHost.PublicID+"/exec", tok, map[string]any{"argv": []string{"rm", "-rf", "/"}, "async": true})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("async must enforce policy: %d", rec.Code)
	}
}

func TestSyncExecReportsRequestIDAndRemoteProcessOnTimeout(t *testing.T) {
	srv, mux, u, tnHost, _ := setupTestServer(t)
	tok, _ := issueTestToken(t, srv.store, u.ID, "sync", []string{"exec:readonly"}, []string{"tn"}, nil)
	srv.v1Exec = func(ctx context.Context, userID int64, host *store.Host, argv []string, timeout time.Duration) v1ExecResult {
		if argv[0] == "uptime" {
			return v1ExecResult{HostID: host.PublicID, Argv: argv, Stdout: "up", RemoteProcess: RemoteExited}
		}
		return v1ExecResult{HostID: host.PublicID, Argv: argv, ExitCode: -1, TimedOut: true, RemoteProcess: RemoteTerminated, Stdout: "partial"}
	}
	rec := doV1Req(mux, "POST", "/api/v1/hosts/"+tnHost.PublicID+"/exec", tok, map[string]any{"argv": []string{"uptime"}})
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"request_id":"req_`) || !strings.Contains(body, `"allowlist_version":"`+AllowlistVersion) || rec.Header().Get("X-Request-ID") == "" {
		t.Fatalf("sync exec: %s", body)
	}
	rec = doV1Req(mux, "POST", "/api/v1/hosts/"+tnHost.PublicID+"/exec", tok, map[string]any{"argv": []string{"certbot", "certificates"}})
	body = rec.Body.String()
	if rec.Code != http.StatusGatewayTimeout || !strings.Contains(body, `"remote_process":"terminated"`) || !strings.Contains(body, `"stdout_partial":"partial"`) || !strings.Contains(body, "async") {
		t.Fatalf("504 details: %s", body)
	}
}

func TestHostMetadataExposedAndFiltered(t *testing.T) {
	srv, mux, u, tnHost, _ := setupTestServer(t)
	tok, _ := issueTestToken(t, srv.store, u.ID, "meta", []string{"hosts:read"}, []string{"tn"}, nil)
	if _, err := srv.store.UpdateHostMetadata(u.ID, tnHost.ID, []string{"schoolweb", "nfs"}, store.HostMetadata{
		Role: "web", Cluster: "schoolweb", InternalIP: "10.0.0.84", SharedStorageID: "nfs-schoolweb", DependsOn: []string{"schooldb1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.store.UpdateHostMetadata(u.ID, tnHost.ID, []string{"bad tag"}, store.HostMetadata{}); err == nil {
		t.Fatal("tag with space must be rejected")
	}
	if _, err := srv.store.UpdateHostMetadata(u.ID, tnHost.ID, nil, store.HostMetadata{InternalIP: "not-an-ip"}); err == nil {
		t.Fatal("invalid internal_ip must be rejected")
	}
	rec := doV1Req(mux, "GET", "/api/v1/hosts?cluster=schoolweb&tag=NFS&role=web", tok, nil)
	body := rec.Body.String()
	if !strings.Contains(body, `"total":1`) || !strings.Contains(body, `"shared_storage_id":"nfs-schoolweb"`) || !strings.Contains(body, `"tags":["schoolweb","nfs"]`) {
		t.Fatalf("hosts with metadata: %s", body)
	}
	if strings.Contains(body, "SUPER_SECRET") {
		t.Fatal("notes leaked")
	}
	rec = doV1Req(mux, "GET", "/api/v1/hosts?cluster=other", tok, nil)
	if !strings.Contains(rec.Body.String(), `"total":0`) {
		t.Fatalf("cluster filter: %s", rec.Body.String())
	}
	// Regular host update without metadata fields keeps metadata.
	h, _ := srv.store.GetHost(u.ID, tnHost.ID)
	h.Name = "renamed"
	if _, err := srv.store.UpdateHost(h); err != nil {
		t.Fatal(err)
	}
	h, _ = srv.store.GetHost(u.ID, tnHost.ID)
	if h.Metadata.Cluster != "schoolweb" || len(h.Tags) != 2 {
		t.Fatalf("metadata lost on update: %+v %v", h.Metadata, h.Tags)
	}
}

func TestOpenAPIDocumentsExecJobsActionsAndAllowlist(t *testing.T) {
	_, mux, _, _, _ := setupTestServer(t)
	body := doV1Req(mux, "GET", "/api/v1/openapi.json", "", nil).Body.String()
	for _, want := range []string{"/api/v1/exec/allowlist", "/api/v1/jobs/{id}/cancel", "/api/v1/hosts/{id}/actions", "idempotency_key",
		AllowlistVersion, "ufw: status", "job_already_running", "remote_process", "64 KB", "HostMetadata", "shared_storage_id", "destructive_command_blocked"} {
		if !strings.Contains(body, want) {
			t.Fatalf("openapi missing %q", want)
		}
	}
	var spec map[string]any
	if err := json.Unmarshal([]byte(body), &spec); err != nil {
		t.Fatal(err)
	}
}

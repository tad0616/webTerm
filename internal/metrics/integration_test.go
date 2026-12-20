package metrics

// Integration test against a real sshd. Skipped unless WEBTERM_IT_SSH is set:
//   WEBTERM_IT_SSH=127.0.0.1:2222 WEBTERM_IT_USER=wtmon WEBTERM_IT_PASS=... go test ./internal/metrics -run Integration -v

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"webterm/internal/ssh"
	"webterm/internal/store"
)

func TestIntegrationRealSSH(t *testing.T) {
	addr := os.Getenv("WEBTERM_IT_SSH")
	if addr == "" {
		t.Skip("WEBTERM_IT_SSH not set")
	}
	hostStr, portStr, _ := net.SplitHostPort(addr)
	port, _ := strconv.Atoi(portStr)
	user, pass := os.Getenv("WEBTERM_IT_USER"), os.Getenv("WEBTERM_IT_PASS")

	params := func(_ int64, h *store.Host) (ssh.ConnectParams, error) {
		return ssh.ConnectParams{Hostname: h.Hostname, Port: h.Port, Username: h.Username, AuthType: "password", Password: h.PasswordEnc}, nil
	}
	r := NewSSHRunner(params)
	defer r.Close()

	host := store.Host{ID: 1, PublicID: "it", Hostname: hostStr, Port: port, Username: user, PasswordEnc: pass, UpdatedAt: time.Now()}
	rt := RunTarget{Key: "it", UserID: 1, Host: host}

	var prev *procSnapshot
	var last *Metrics
	for i := 0; i < 3; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		start := time.Now()
		out, err := r.Run(ctx, rt)
		cancel()
		if err != nil {
			t.Fatalf("round %d: %v", i, err)
		}
		snap, err := parseSections(out)
		if err != nil {
			t.Fatalf("round %d parse: %v\n%s", i, err, out)
		}
		m, next := buildMetrics(snap, prev)
		prev = next
		last = m
		t.Logf("round %d took %v, output %d bytes, open conns %d", i, time.Since(start), len(out), r.OpenConnections())
		if r.OpenConnections() != 1 {
			t.Fatalf("connection should be pooled, open=%d", r.OpenConnections())
		}
		time.Sleep(1100 * time.Millisecond)
	}
	b, _ := json.MarshalIndent(last, "", "  ")
	t.Logf("metrics:\n%s", b)
	if last.CPUPct == nil || last.Load1 == nil || last.MemTotalBytes == nil || last.Hostname == nil || len(last.TopProcesses) == 0 {
		t.Fatalf("missing core fields")
	}

	// Wrong password → ssh_auth_failed.
	bad := host
	bad.PasswordEnc = "wrong"
	bad.UpdatedAt = time.Now().Add(time.Second)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	_, err := r.Run(ctx, RunTarget{Key: "bad", UserID: 1, Host: bad})
	cancel()
	if ce, ok := err.(*CollectError); !ok || ce.Code != ErrSSHAuthFailed {
		t.Fatalf("expected ssh_auth_failed, got %v", err)
	}
	// Closed port → ssh_unreachable.
	closed := host
	closed.Port = 1
	ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
	_, err = r.Run(ctx, RunTarget{Key: "closed", UserID: 1, Host: closed})
	cancel()
	if ce, ok := err.(*CollectError); !ok || ce.Code != ErrSSHUnreachable {
		t.Fatalf("expected ssh_unreachable, got %v", err)
	}
	// Silent TCP endpoint (accepts, never speaks SSH) → ssh_timeout within the deadline.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	silent := host
	silent.Port = ln.Addr().(*net.TCPAddr).Port
	start := time.Now()
	ctx, cancel = context.WithTimeout(context.Background(), 2*time.Second)
	_, err = r.Run(ctx, RunTarget{Key: "silent", UserID: 1, Host: silent})
	cancel()
	if ce, ok := err.(*CollectError); !ok || ce.Code != ErrSSHTimeout {
		t.Fatalf("expected ssh_timeout, got %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatalf("timeout not enforced: %v", time.Since(start))
	}
}

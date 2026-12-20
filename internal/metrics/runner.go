package metrics

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"webterm/internal/ssh"
	"webterm/internal/store"
)

//go:embed collector.sh
var collectorScript string

// Error codes exposed as `error_code`.
const (
	ErrSSHTimeout     = "ssh_timeout"
	ErrSSHAuthFailed  = "ssh_auth_failed"
	ErrSSHUnreachable = "ssh_unreachable"
	ErrParse          = "parse_error"
	ErrCollector      = "collector_error"
)

const maxCollectorOutput = 4 << 20 // 4 MB safety cap

// CollectError carries a classified error code.
type CollectError struct {
	Code string
	Msg  string
}

func (e *CollectError) Error() string { return e.Code + ": " + e.Msg }

// RunTarget is the immutable input of one collection run.
type RunTarget struct {
	Key    string
	UserID int64
	Host   store.Host
}

// Runner executes the collector script on a host and returns its raw output.
type Runner interface {
	Run(ctx context.Context, t RunTarget) (string, error)
	Forget(key string)
	Close()
	OpenConnections() int
}

// ParamsFunc builds decrypted SSH connection params for a host (provided by the API server,
// which owns the master key).
type ParamsFunc func(userID int64, h *store.Host) (ssh.ConnectParams, error)

type pooledConn struct {
	bundle   *ssh.ClientBundle
	sig      string
	lastUsed time.Time
}

// sshRunner keeps one persistent SSH connection per endpoint and opens a new
// session (channel) per round, so each round costs one channel instead of a
// full TCP + key exchange + auth handshake.
type sshRunner struct {
	params ParamsFunc
	mu     sync.Mutex
	conns  map[string]*pooledConn
	inUse  int // connections currently taken out of the pool by a running round
}

func NewSSHRunner(params ParamsFunc) Runner {
	return &sshRunner{params: params, conns: make(map[string]*pooledConn)}
}

func hostSig(h store.Host) string {
	return fmt.Sprintf("%d|%d|%s|%s|%d", h.ID, h.UpdatedAt.UnixNano(), h.Hostname, h.Username, h.Port)
}

func (r *sshRunner) take(key, sig string) *pooledConn {
	r.mu.Lock()
	defer r.mu.Unlock()
	pc := r.conns[key]
	if pc == nil {
		return nil
	}
	delete(r.conns, key)
	if pc.sig != sig {
		_ = pc.bundle.Close()
		return nil
	}
	r.inUse++
	return pc
}

func (r *sshRunner) adjustInUse(d int) {
	r.mu.Lock()
	r.inUse += d
	r.mu.Unlock()
}

func (r *sshRunner) put(key string, pc *pooledConn) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if old := r.conns[key]; old != nil && old != pc {
		_ = old.bundle.Close()
	}
	pc.lastUsed = time.Now()
	r.conns[key] = pc
	r.inUse--
}

func (r *sshRunner) Forget(key string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if pc := r.conns[key]; pc != nil {
		_ = pc.bundle.Close()
		delete(r.conns, key)
	}
}

func (r *sshRunner) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, pc := range r.conns {
		_ = pc.bundle.Close()
		delete(r.conns, k)
	}
}

// OpenConnections counts pooled plus currently-running SSH connections.
func (r *sshRunner) OpenConnections() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.conns) + r.inUse
}

func (r *sshRunner) dial(ctx context.Context, t RunTarget) (*pooledConn, error) {
	params, err := r.params(t.UserID, &t.Host)
	if err != nil {
		return nil, &CollectError{ErrCollector, err.Error()}
	}
	if dl, ok := ctx.Deadline(); ok {
		params.Timeout = time.Until(dl)
		for i := range params.JumpChain {
			params.JumpChain[i].Timeout = params.Timeout
		}
	}
	type res struct {
		b   *ssh.ClientBundle
		err error
	}
	ch := make(chan res, 1)
	go func() {
		b, err := ssh.Dial(params)
		ch <- res{b, err}
	}()
	select {
	case rr := <-ch:
		if rr.err != nil {
			return nil, classify(rr.err)
		}
		r.adjustInUse(1)
		return &pooledConn{bundle: rr.b, sig: hostSig(t.Host)}, nil
	case <-ctx.Done():
		// Dial still running; make sure its connection gets closed when it returns.
		go func() {
			if rr := <-ch; rr.b != nil {
				_ = rr.b.Close()
			}
		}()
		return nil, &CollectError{ErrSSHTimeout, "SSH 連線逾時"}
	}
}

func (r *sshRunner) Run(ctx context.Context, t RunTarget) (string, error) {
	sig := hostSig(t.Host)
	pc := r.take(t.Key, sig)
	reused := pc != nil
	for attempt := 0; attempt < 2; attempt++ {
		if pc == nil {
			var err error
			pc, err = r.dial(ctx, t)
			if err != nil {
				return "", err
			}
			reused = false
		}
		out, err, connBroken := runScript(ctx, pc.bundle)
		if err == nil {
			r.put(t.Key, pc)
			return out, nil
		}
		_ = pc.bundle.Close()
		r.adjustInUse(-1)
		pc = nil
		// A reused connection may simply have gone stale (server restarted,
		// NAT timeout); redial once before reporting a failure.
		if reused && connBroken && ctx.Err() == nil {
			continue
		}
		return "", err
	}
	return "", &CollectError{ErrCollector, "unexpected retry exhaustion"}
}

type capBuffer struct {
	buf bytes.Buffer
	max int
}

func (c *capBuffer) Write(p []byte) (int, error) {
	if c.buf.Len()+len(p) > c.max {
		p = p[:max(0, c.max-c.buf.Len())]
	}
	c.buf.Write(p)
	return len(p), nil
}

// runScript runs the fixed collector script via `sh -s` on a fresh session.
// connBroken reports failures before the script could start (stale connection).
func runScript(ctx context.Context, b *ssh.ClientBundle) (string, error, bool) {
	sess, err := b.Client.NewSession()
	if err != nil {
		return "", &CollectError{ErrSSHUnreachable, "建立 SSH session 失敗: " + err.Error()}, true
	}
	defer sess.Close()
	stdout := &capBuffer{max: maxCollectorOutput}
	sess.Stdout = stdout
	sess.Stderr = io.Discard
	// Strip CR in case a Windows checkout (git core.autocrlf) converted the
	// embedded script to CRLF, which /bin/sh would choke on.
	sess.Stdin = strings.NewReader(strings.ReplaceAll(collectorScript, "\r", ""))
	if err := sess.Start("/bin/sh -s"); err != nil {
		return "", &CollectError{ErrSSHUnreachable, "啟動收集腳本失敗: " + err.Error()}, true
	}
	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			var exitErr *gossh.ExitError
			if !errors.As(err, &exitErr) {
				return "", &CollectError{ErrCollector, "收集腳本中斷: " + err.Error()}, false
			}
			// Non-zero exit with usable output is fine; the parser decides.
		}
		return stdout.buf.String(), nil, false
	case <-ctx.Done():
		_ = sess.Signal(gossh.SIGKILL)
		_ = sess.Close()
		return "", &CollectError{ErrSSHTimeout, "收集腳本執行逾時"}, false
	}
}

func classify(err error) error {
	if err == nil {
		return nil
	}
	var ce *CollectError
	if errors.As(err, &ce) {
		return ce
	}
	msg := err.Error()
	low := strings.ToLower(msg)
	var nerr net.Error
	switch {
	case strings.Contains(low, "unable to authenticate"), strings.Contains(low, "no supported methods remain"),
		strings.Contains(msg, "認證失敗"), strings.Contains(msg, "私鑰解析失敗"), strings.Contains(msg, "請提供登入密碼"):
		return &CollectError{ErrSSHAuthFailed, msg}
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &nerr) && nerr.Timeout(),
		strings.Contains(low, "i/o timeout"), strings.Contains(low, "timed out"), strings.Contains(low, "deadline exceeded"):
		return &CollectError{ErrSSHTimeout, msg}
	case strings.Contains(low, "connection refused"), strings.Contains(low, "no route to host"),
		strings.Contains(low, "network is unreachable"), strings.Contains(low, "no such host"),
		strings.Contains(low, "host is down"), strings.Contains(low, "connection reset"),
		strings.Contains(low, "eof"), strings.Contains(msg, "無法連線"):
		return &CollectError{ErrSSHUnreachable, msg}
	default:
		return &CollectError{ErrCollector, msg}
	}
}

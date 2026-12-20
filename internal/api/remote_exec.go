package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"webterm/internal/ssh"
	"webterm/internal/store"
)

// Remote process disposition reported after a run ends.
const (
	RemoteExited       = "exited"        // command finished on its own
	RemoteTerminated   = "terminated"    // WebTerm killed it (timeout / cancel) and confirmed it is gone
	RemoteStillRunning = "still_running" // kill was sent but the process still exists
	RemoteUnknown      = "unknown"       // could not determine (connection lost, PID unknown)
	RemoteNotStarted   = "not_started"
	RemoteRunning      = "running" // async job still in progress
)

func newRequestID(prefix string) string {
	var b [10]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

// liveBuffer is a capped, concurrency-safe output buffer that supports
// incremental reads by offset.
type liveBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newLiveBuffer(limit int) *liveBuffer { return &liveBuffer{limit: limit} }

func (l *liveBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := len(p)
	remain := l.limit - l.buf.Len()
	if remain <= 0 {
		l.truncated = true
		return n, nil
	}
	if len(p) > remain {
		p = p[:remain]
		l.truncated = true
	}
	l.buf.Write(p)
	return n, nil
}

func (l *liveBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func (l *liveBuffer) Truncated() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.truncated
}

// ReadFrom returns the bytes after offset and the new offset.
func (l *liveBuffer) ReadAt(offset int) (string, int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.buf.Bytes()
	if offset < 0 || offset > len(b) {
		offset = len(b)
	}
	return string(b[offset:]), len(b)
}

// pidCapture strips the "@@WTPID <pid>" marker line the wrapper prints to
// stderr before exec'ing the real command.
type pidCapture struct {
	mu      sync.Mutex
	pid     int
	pending []byte
	done    bool
	out     *liveBuffer
	got     chan struct{}
}

func newPIDCapture(out *liveBuffer) *pidCapture {
	return &pidCapture{out: out, got: make(chan struct{})}
}

func (p *pidCapture) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(b)
	if p.done {
		_, _ = p.out.Write(b)
		return n, nil
	}
	p.pending = append(p.pending, b...)
	idx := bytes.IndexByte(p.pending, '\n')
	if idx < 0 {
		if len(p.pending) > 64 { // not our marker; give up
			p.finishLocked()
		}
		return n, nil
	}
	line := string(p.pending[:idx])
	rest := p.pending[idx+1:]
	if strings.HasPrefix(line, "@@WTPID ") {
		if v, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "@@WTPID "))); err == nil {
			p.pid = v
		}
		p.pending = rest
	}
	p.finishLocked()
	return n, nil
}

func (p *pidCapture) finishLocked() {
	if p.done {
		return
	}
	p.done = true
	if len(p.pending) > 0 {
		_, _ = p.out.Write(p.pending)
	}
	p.pending = nil
	close(p.got)
}

func (p *pidCapture) PID() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pid
}

// remoteRunResult is the outcome of runRemote.
type remoteRunResult struct {
	ExitCode      int
	TimedOut      bool
	Canceled      bool
	DialErr       string
	RemoteProcess string
	RemotePID     int
	Duration      time.Duration
}

// remoteRunSpec describes one remote invocation. Command is a POSIX command
// line (already quoted); it is wrapped so WebTerm learns the remote PID and can
// terminate it on timeout or cancel.
type remoteRunSpec struct {
	Command string
	Stdin   string
	Timeout time.Duration
	Stdout  *liveBuffer
	Stderr  *liveBuffer
	Cancel  <-chan struct{} // optional; closing it cancels the run
}

func wrapWithPID(cmd string) string {
	// $$ is the shell's PID; exec keeps it for the real command. The session
	// leader's PID is also its process group, so children can be killed too.
	return `echo "@@WTPID $$" >&2; exec ` + cmd
}

// dialHost opens an SSH connection for a host using its stored credentials.
func (s *Server) dialHost(userID int64, host *store.Host, timeout time.Duration) (*ssh.ClientBundle, error) {
	params, err := s.buildHostConnectParams(userID, host)
	if err != nil {
		return nil, err
	}
	if timeout > 0 && timeout < 15*time.Second {
		params.Timeout = timeout
	}
	return ssh.Dial(params)
}

// runRemote runs spec on host. It never returns before the remote process has
// been confirmed gone or a kill attempt has been made.
func (s *Server) runRemote(ctx context.Context, userID int64, host *store.Host, spec remoteRunSpec) remoteRunResult {
	start := time.Now()
	res := remoteRunResult{ExitCode: -1, RemoteProcess: RemoteNotStarted}
	bundle, err := s.dialHost(userID, host, 12*time.Second)
	if err != nil {
		res.DialErr = err.Error()
		res.Duration = time.Since(start)
		return res
	}
	defer bundle.Close()

	sess, err := bundle.Client.NewSession()
	if err != nil {
		res.DialErr = fmt.Sprintf("建立 SSH Session 失敗: %v", err)
		res.Duration = time.Since(start)
		return res
	}
	defer sess.Close()

	pc := newPIDCapture(spec.Stderr)
	sess.Stdout = spec.Stdout
	sess.Stderr = pc
	sess.Stdin = strings.NewReader(spec.Stdin)
	if err := sess.Start(wrapWithPID(spec.Command)); err != nil {
		res.DialErr = fmt.Sprintf("啟動遠端指令失敗: %v", err)
		res.Duration = time.Since(start)
		return res
	}
	res.RemoteProcess = RemoteUnknown

	done := make(chan error, 1)
	go func() { done <- sess.Wait() }()

	timer := time.NewTimer(spec.Timeout)
	defer timer.Stop()
	cancelCh := spec.Cancel
	if cancelCh == nil {
		cancelCh = make(chan struct{})
	}

	finish := func(err error) {
		if err == nil {
			res.ExitCode = 0
			return
		}
		var exitErr *gossh.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitStatus()
			return
		}
		var missing *gossh.ExitMissingError
		if errors.As(err, &missing) {
			res.ExitCode = -1
			return
		}
		res.DialErr = err.Error()
	}

	select {
	case err := <-done:
		finish(err)
		res.RemoteProcess = RemoteExited
	case <-timer.C:
		res.TimedOut = true
		res.RemoteProcess = s.terminateRemote(bundle, sess, pc)
		select {
		case err := <-done:
			finish(err)
		case <-time.After(2 * time.Second):
		}
	case <-cancelCh:
		res.Canceled = true
		res.RemoteProcess = s.terminateRemote(bundle, sess, pc)
		select {
		case err := <-done:
			finish(err)
		case <-time.After(2 * time.Second):
		}
	case <-ctx.Done():
		res.Canceled = true
		res.RemoteProcess = s.terminateRemote(bundle, sess, pc)
	}
	res.RemotePID = pc.PID()
	res.Duration = time.Since(start)
	return res
}

// terminateRemote kills the remote process group via a second session on the
// same connection (more reliable than SSH signal requests, which many sshd
// builds ignore for non-PTY sessions), then reports whether it is gone.
func (s *Server) terminateRemote(bundle *ssh.ClientBundle, sess *gossh.Session, pc *pidCapture) string {
	_ = sess.Signal(gossh.SIGTERM)
	select {
	case <-pc.got:
	case <-time.After(500 * time.Millisecond):
	}
	pid := pc.PID()
	if pid <= 1 {
		_ = sess.Signal(gossh.SIGKILL)
		return RemoteUnknown
	}
	k, err := bundle.Client.NewSession()
	if err != nil {
		_ = sess.Signal(gossh.SIGKILL)
		return RemoteUnknown
	}
	defer k.Close()
	p := strconv.Itoa(pid)
	// Fixed script; pid is an integer we parsed ourselves.
	script := "kill -TERM -" + p + " 2>/dev/null; kill -TERM " + p + " 2>/dev/null; " +
		"i=0; while [ $i -lt 20 ] && kill -0 " + p + " 2>/dev/null; do sleep 0.1; i=$((i+1)); done; " +
		"if kill -0 " + p + " 2>/dev/null; then kill -KILL -" + p + " 2>/dev/null; kill -KILL " + p + " 2>/dev/null; sleep 0.3; fi; " +
		"if kill -0 " + p + " 2>/dev/null; then echo still_running; else echo gone; fi"
	out, err := k.Output(script)
	if err != nil {
		return RemoteUnknown
	}
	switch strings.TrimSpace(string(out)) {
	case "gone":
		return RemoteTerminated
	case "still_running":
		return RemoteStillRunning
	}
	return RemoteUnknown
}

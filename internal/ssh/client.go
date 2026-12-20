package ssh

import (
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	gossh "golang.org/x/crypto/ssh"
)

// ConnectParams holds decrypted SSH connection details.
// Shared across terminal sessions (V1), SFTP (V2), and Sync (V3).
// JumpChain lists intermediate jump hosts in order from outermost to innermost.
type ConnectParams struct {
	Hostname   string
	Port       int
	Username   string
	AuthType   string // "password" or "key"
	Password   string
	PrivateKey string
	Passphrase string
	Timeout    time.Duration
	JumpChain  []ConnectParams

	// WebTerm-managed key login (optional). KeyMode "" keeps the host's own
	// auth_type behaviour. "key_preferred" offers ManagedSigners first and falls
	// back to the password; "key_only" never sends the password.
	KeyMode        string
	ManagedSigners []gossh.Signer
	// OnAuth, if set, is called once per dial of this hop with the outcome.
	OnAuth func(AuthOutcome)
}

const (
	KeyModePreferred = "key_preferred"
	KeyModeOnly      = "key_only"
)

// AuthOutcome reports how a connection authenticated (or why it failed).
type AuthOutcome struct {
	Method      string // "publickey", "password", "keyboard-interactive", "" on failure
	Fingerprint string // SHA256 fingerprint of the accepted public key
	ManagedKey  bool   // accepted key is a WebTerm-managed key
	Fallback    bool   // managed key(s) were offered and rejected, then password was used
	KeyMode     string
	Err         error
}

// authTracker records which auth method actually completed the handshake.
type authTracker struct {
	mu          sync.Mutex
	offeredKeys bool
	pwUsed      string
	signedFP    string
	managedFP   map[string]bool
}

func (t *authTracker) outcome(mode string, err error) AuthOutcome {
	t.mu.Lock()
	defer t.mu.Unlock()
	o := AuthOutcome{KeyMode: mode, Err: err}
	if err != nil {
		return o
	}
	switch {
	case t.pwUsed != "":
		o.Method = t.pwUsed
		o.Fallback = t.offeredKeys && mode != ""
	case t.signedFP != "":
		o.Method = "publickey"
		o.Fingerprint = t.signedFP
		o.ManagedKey = t.managedFP[t.signedFP]
	default:
		o.Method = "none"
	}
	return o
}

// recordingSigner notes the fingerprint when the server accepted the key
// (x/crypto only asks for a signature after the server says the key is acceptable).
type recordingSigner struct {
	gossh.Signer
	t *authTracker
}

func (r recordingSigner) Sign(rand io.Reader, data []byte) (*gossh.Signature, error) {
	r.t.mu.Lock()
	r.t.signedFP = gossh.FingerprintSHA256(r.Signer.PublicKey())
	r.t.mu.Unlock()
	return r.Signer.Sign(rand, data)
}

// recordingAlgSigner keeps RSA-SHA2 algorithm negotiation working for wrapped keys.
type recordingAlgSigner struct {
	recordingSigner
	alg gossh.AlgorithmSigner
}

func (r recordingAlgSigner) SignWithAlgorithm(rand io.Reader, data []byte, algorithm string) (*gossh.Signature, error) {
	r.t.mu.Lock()
	r.t.signedFP = gossh.FingerprintSHA256(r.Signer.PublicKey())
	r.t.mu.Unlock()
	return r.alg.SignWithAlgorithm(rand, data, algorithm)
}

func wrapSigner(s gossh.Signer, t *authTracker) gossh.Signer {
	rs := recordingSigner{Signer: s, t: t}
	if as, ok := s.(gossh.AlgorithmSigner); ok {
		if ms, ok := s.(gossh.MultiAlgorithmSigner); ok {
			ws, err := gossh.NewSignerWithAlgorithms(recordingAlgSigner{recordingSigner: rs, alg: as}, ms.Algorithms())
			if err == nil {
				return ws
			}
		}
		return recordingAlgSigner{recordingSigner: rs, alg: as}
	}
	return rs
}

// ClientBundle wraps the target SSH client along with any underlying jump host clients
// so closing it cleanly tears down the entire tunnel chain without leaks.
type ClientBundle struct {
	Client *gossh.Client
	jumps  []*gossh.Client
}

func (b *ClientBundle) Close() error {
	if b == nil {
		return nil
	}
	var firstErr error
	if b.Client != nil {
		if err := b.Client.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	for i := len(b.jumps) - 1; i >= 0; i-- {
		if b.jumps[i] != nil {
			if err := b.jumps[i].Close(); err != nil && firstErr == nil {
				firstErr = err
			}
		}
	}
	return firstErr
}

// Dial establishes an authenticated SSH client connection (supporting multi-hop ProxyJump).
func Dial(p ConnectParams) (*ClientBundle, error) {
	if len(p.JumpChain) == 0 {
		c, err := dialDirect(p)
		if err != nil {
			return nil, err
		}
		return &ClientBundle{Client: c}, nil
	}

	jumps := make([]*gossh.Client, 0, len(p.JumpChain))
	cleanup := func() {
		for i := len(jumps) - 1; i >= 0; i-- {
			_ = jumps[i].Close()
		}
	}

	// Dial first jump host directly.
	firstJump, err := dialDirect(p.JumpChain[0])
	if err != nil {
		return nil, fmt.Errorf("連線跳板機 #1 (%s) 失敗: %w", p.JumpChain[0].Hostname, err)
	}
	jumps = append(jumps, firstJump)

	// Dial subsequent jump hosts through the previous jump host.
	prev := firstJump
	for i := 1; i < len(p.JumpChain); i++ {
		nextJump, err := dialVia(prev, p.JumpChain[i])
		if err != nil {
			cleanup()
			return nil, fmt.Errorf("連線跳板機 #%d (%s) 失敗: %w", i+1, p.JumpChain[i].Hostname, err)
		}
		jumps = append(jumps, nextJump)
		prev = nextJump
	}

	// Finally dial the target host through the innermost jump host.
	target, err := dialVia(prev, p)
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("經由跳板機連線目標主機 (%s) 失敗: %w", p.Hostname, err)
	}

	return &ClientBundle{
		Client: target,
		jumps:  jumps,
	}, nil
}

func buildClientConfig(p ConnectParams) (*gossh.ClientConfig, string, *authTracker, error) {
	if strings.TrimSpace(p.Hostname) == "" {
		return nil, "", nil, fmt.Errorf("主機位址不可為空")
	}
	if strings.TrimSpace(p.Username) == "" {
		return nil, "", nil, fmt.Errorf("使用者名稱不可為空")
	}
	port := p.Port
	if port <= 0 || port > 65535 {
		port = 22
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = 12 * time.Second
	}

	var authMethods []gossh.AuthMethod
	t := &authTracker{managedFP: map[string]bool{}}
	managed := (p.KeyMode == KeyModePreferred || p.KeyMode == KeyModeOnly) && len(p.ManagedSigners) > 0

	var signers []gossh.Signer
	if managed {
		for _, ms := range p.ManagedSigners {
			t.managedFP[gossh.FingerprintSHA256(ms.PublicKey())] = true
			signers = append(signers, wrapSigner(ms, t))
		}
	}
	if p.AuthType == "key" || strings.TrimSpace(p.PrivateKey) != "" {
		signer, err := parsePrivateKey(p.PrivateKey, p.Passphrase)
		if err != nil {
			if !managed {
				return nil, "", nil, fmt.Errorf("私鑰解析失敗: %w", err)
			}
		} else {
			signers = append(signers, wrapSigner(signer, t))
		}
	}
	if len(signers) > 0 {
		authMethods = append(authMethods, gossh.PublicKeysCallback(func() ([]gossh.Signer, error) {
			t.mu.Lock()
			t.offeredKeys = true
			t.mu.Unlock()
			return signers, nil
		}))
	}

	if p.Password != "" && p.KeyMode != KeyModeOnly {
		authMethods = append(authMethods,
			gossh.PasswordCallback(func() (string, error) {
				t.mu.Lock()
				t.pwUsed = "password"
				t.mu.Unlock()
				return p.Password, nil
			}),
			gossh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
				t.mu.Lock()
				t.pwUsed = "keyboard-interactive"
				t.mu.Unlock()
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = p.Password
				}
				return answers, nil
			}),
		)
	}

	if len(authMethods) == 0 {
		if p.KeyMode == KeyModeOnly {
			return nil, "", nil, fmt.Errorf("此主機設定為「只用金鑰」，但 WebTerm 尚未建立登入金鑰")
		}
		return nil, "", nil, fmt.Errorf("請提供登入密碼或 SSH 私鑰")
	}

	cfg := &gossh.ClientConfig{
		User:            p.Username,
		Auth:            authMethods,
		HostKeyCallback: gossh.InsecureIgnoreHostKey(),
		Timeout:         timeout,
	}
	addr := net.JoinHostPort(strings.TrimSpace(p.Hostname), strconv.Itoa(port))
	return cfg, addr, t, nil
}

func report(p ConnectParams, t *authTracker, err error) {
	if p.OnAuth != nil && t != nil {
		p.OnAuth(t.outcome(p.KeyMode, err))
	}
}

func dialDirect(p ConnectParams) (*gossh.Client, error) {
	cfg, addr, t, err := buildClientConfig(p)
	if err != nil {
		return nil, err
	}
	conn, err := net.DialTimeout("tcp", addr, cfg.Timeout)
	if err != nil {
		return nil, fmt.Errorf("無法連線至 %s: %w", addr, err)
	}
	// gossh.ClientConfig.Timeout only bounds the TCP connect; bound the SSH
	// handshake + auth too so a half-open or overloaded sshd cannot hang a caller.
	_ = conn.SetDeadline(time.Now().Add(cfg.Timeout))
	ncc, chans, reqs, err := gossh.NewClientConn(conn, addr, cfg)
	if err != nil {
		_ = conn.Close()
		report(p, t, err)
		return nil, fmt.Errorf("無法連線至 %s: %w", addr, err)
	}
	_ = conn.SetDeadline(time.Time{})
	report(p, t, nil)
	return gossh.NewClient(ncc, chans, reqs), nil
}

func dialVia(jump *gossh.Client, p ConnectParams) (*gossh.Client, error) {
	cfg, addr, t, err := buildClientConfig(p)
	if err != nil {
		return nil, err
	}
	conn, err := jump.Dial("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("無法從跳板機連線至 %s: %w", addr, err)
	}
	ncc, chans, reqs, err := gossh.NewClientConn(conn, addr, cfg)
	if err != nil {
		_ = conn.Close()
		report(p, t, err)
		return nil, fmt.Errorf("目標主機 %s SSH 認證失敗: %w", addr, err)
	}
	report(p, t, nil)
	return gossh.NewClient(ncc, chans, reqs), nil
}

func parsePrivateKey(pemKey, passphrase string) (gossh.Signer, error) {
	keyBytes := []byte(strings.TrimSpace(pemKey))
	if passphrase != "" {
		return gossh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(passphrase))
	}
	return gossh.ParsePrivateKey(keyBytes)
}

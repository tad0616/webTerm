package ssh

import (
	"fmt"
	"net"
	"strconv"
	"strings"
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

func buildClientConfig(p ConnectParams) (*gossh.ClientConfig, string, error) {
	if strings.TrimSpace(p.Hostname) == "" {
		return nil, "", fmt.Errorf("主機位址不可為空")
	}
	if strings.TrimSpace(p.Username) == "" {
		return nil, "", fmt.Errorf("使用者名稱不可為空")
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

	if p.AuthType == "key" || strings.TrimSpace(p.PrivateKey) != "" {
		signer, err := parsePrivateKey(p.PrivateKey, p.Passphrase)
		if err != nil {
			return nil, "", fmt.Errorf("私鑰解析失敗: %w", err)
		}
		authMethods = append(authMethods, gossh.PublicKeys(signer))
	}

	if p.Password != "" {
		authMethods = append(authMethods,
			gossh.Password(p.Password),
			gossh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = p.Password
				}
				return answers, nil
			}),
		)
	}

	if len(authMethods) == 0 {
		return nil, "", fmt.Errorf("請提供登入密碼或 SSH 私鑰")
	}

	cfg := &gossh.ClientConfig{
		User:            p.Username,
		Auth:            authMethods,
		HostKeyCallback: gossh.InsecureIgnoreHostKey(),
		Timeout:         timeout,
	}
	addr := net.JoinHostPort(strings.TrimSpace(p.Hostname), strconv.Itoa(port))
	return cfg, addr, nil
}

func dialDirect(p ConnectParams) (*gossh.Client, error) {
	cfg, addr, err := buildClientConfig(p)
	if err != nil {
		return nil, err
	}
	client, err := gossh.Dial("tcp", addr, cfg)
	if err != nil {
		return nil, fmt.Errorf("無法連線至 %s: %w", addr, err)
	}
	return client, nil
}

func dialVia(jump *gossh.Client, p ConnectParams) (*gossh.Client, error) {
	cfg, addr, err := buildClientConfig(p)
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
		return nil, fmt.Errorf("目標主機 %s SSH 認證失敗: %w", addr, err)
	}
	return gossh.NewClient(ncc, chans, reqs), nil
}

func parsePrivateKey(pemKey, passphrase string) (gossh.Signer, error) {
	keyBytes := []byte(strings.TrimSpace(pemKey))
	if passphrase != "" {
		return gossh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(passphrase))
	}
	return gossh.ParsePrivateKey(keyBytes)
}

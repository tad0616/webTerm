package sftp

import (
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"time"

	pkgsftp "github.com/pkg/sftp"
	"webterm/internal/ssh"
)

const idleTTL = 5 * time.Minute

type FileEntry struct {
	Name      string    `json:"name"`
	Path      string    `json:"path"`
	IsDir     bool      `json:"is_dir"`
	IsSymlink bool      `json:"is_symlink"`
	Size      int64     `json:"size"`
	Mode      string    `json:"mode"`
	ModTime   time.Time `json:"mod_time"`
}

type poolKey struct {
	UserID int64
	HostID int64
}

type pooledClient struct {
	sshBundle  *ssh.ClientBundle
	sftpClient *pkgsftp.Client
	lastUsed   time.Time
}

func (p *pooledClient) close() {
	if p.sftpClient != nil {
		_ = p.sftpClient.Close()
	}
	if p.sshBundle != nil {
		_ = p.sshBundle.Close()
	}
}

// Manager caches authenticated SFTP clients per (userID, hostID) for fast browsing.
type Manager struct {
	mu      sync.Mutex
	clients map[poolKey]*pooledClient
	stopCh  chan struct{}
}

func NewManager() *Manager {
	m := &Manager{
		clients: make(map[poolKey]*pooledClient),
		stopCh:  make(chan struct{}),
	}
	go m.reapLoop()
	return m
}

func (m *Manager) Close() {
	close(m.stopCh)
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, c := range m.clients {
		c.close()
		delete(m.clients, k)
	}
}

func (m *Manager) reapLoop() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			now := time.Now()
			m.mu.Lock()
			for k, c := range m.clients {
				if now.Sub(c.lastUsed) > idleTTL {
					c.close()
					delete(m.clients, k)
				}
			}
			m.mu.Unlock()
		}
	}
}

// Invalidate closes and removes any cached SFTP client for a host (e.g., on host edit/delete).
func (m *Manager) Invalidate(userID, hostID int64) {
	key := poolKey{UserID: userID, HostID: hostID}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.clients[key]; ok {
		c.close()
		delete(m.clients, key)
	}
}

// Acquire returns an active SFTP client, reconnecting automatically if needed.
func (m *Manager) Acquire(userID, hostID int64, params ssh.ConnectParams) (*pkgsftp.Client, error) {
	key := poolKey{UserID: userID, HostID: hostID}

	m.mu.Lock()
	existing := m.clients[key]
	if existing != nil {
		existing.lastUsed = time.Now()
		client := existing.sftpClient
		m.mu.Unlock()
		if _, err := client.Getwd(); err == nil {
			return client, nil
		}
		// Connection dropped; evict and reconnect.
		m.Invalidate(userID, hostID)
	} else {
		m.mu.Unlock()
	}

	sshBundle, err := ssh.Dial(params)
	if err != nil {
		return nil, err
	}
	sftpClient, err := pkgsftp.NewClient(sshBundle.Client)
	if err != nil {
		_ = sshBundle.Close()
		return nil, fmt.Errorf("啟動 SFTP 子系統失敗: %w", err)
	}

	m.mu.Lock()
	if old, ok := m.clients[key]; ok {
		old.close()
	}
	m.clients[key] = &pooledClient{
		sshBundle:  sshBundle,
		sftpClient: sftpClient,
		lastUsed:   time.Now(),
	}
	m.mu.Unlock()

	return sftpClient, nil
}

// ListDir returns the normalized directory path and sorted file entries.
func ListDir(client *pkgsftp.Client, dirPath string) (string, []FileEntry, error) {
	target := strings.TrimSpace(dirPath)
	if target == "" || target == "~" {
		wd, err := client.Getwd()
		if err != nil {
			target = "/"
		} else {
			target = wd
		}
	}
	target = path.Clean(target)
	if !strings.HasPrefix(target, "/") {
		target = "/" + target
	}

	infos, err := client.ReadDir(target)
	if err != nil {
		return target, nil, err
	}

	entries := make([]FileEntry, 0, len(infos))
	for _, info := range infos {
		fullPath := path.Join(target, info.Name())
		isSymlink := info.Mode()&os.ModeSymlink != 0
		isDir := info.IsDir()
		if isSymlink {
			if st, statErr := client.Stat(fullPath); statErr == nil && st.IsDir() {
				isDir = true
			}
		}
		entries = append(entries, FileEntry{
			Name:      info.Name(),
			Path:      fullPath,
			IsDir:     isDir,
			IsSymlink: isSymlink,
			Size:      info.Size(),
			Mode:      info.Mode().String(),
			ModTime:   info.ModTime().UTC(),
		})
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].IsDir != entries[j].IsDir {
			return entries[i].IsDir
		}
		return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
	})

	return target, entries, nil
}

// SaveStream writes an io.Reader directly into a remote SFTP file.
func SaveStream(client *pkgsftp.Client, remotePath string, src io.Reader) (int64, error) {
	f, err := client.Create(remotePath)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return io.Copy(f, src)
}

// RemoveRecursive deletes a file or recursively deletes a directory.
func RemoveRecursive(client *pkgsftp.Client, targetPath string) error {
	clean := path.Clean(strings.TrimSpace(targetPath))
	if clean == "" || clean == "/" || clean == "." {
		return fmt.Errorf("拒絕刪除根目錄或無效路徑")
	}

	info, err := client.Lstat(clean)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return client.Remove(clean)
	}

	entries, err := client.ReadDir(clean)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		child := path.Join(clean, entry.Name())
		if err := RemoveRecursive(client, child); err != nil {
			return err
		}
	}
	return client.RemoveDirectory(clean)
}

package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func joinCSV(items []string) string {
	clean := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		s := strings.TrimSpace(item)
		if s != "" && !seen[s] {
			seen[s] = true
			clean = append(clean, s)
		}
	}
	return strings.Join(clean, ",")
}

var ErrNotFound = errors.New("record not found")

type User struct {
	ID            int64     `json:"id"`
	Username      string    `json:"username"`
	PasswordHash  string    `json:"-"`
	TOTPSecretEnc string    `json:"-"`
	TOTPEnabled   bool      `json:"totp_enabled"`
	CreatedAt     time.Time `json:"created_at"`
}

type LoginLog struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	IP        string    `json:"ip"`
	UserAgent string    `json:"user_agent"`
	Success   bool      `json:"success"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

type Snippet struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"-"`
	Title     string    `json:"title"`
	GroupName string    `json:"group_name"`
	Command   string    `json:"command"`
	AutoEnter bool      `json:"auto_enter"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type WebBookmark struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"-"`
	Name      string    `json:"name"`
	GroupName string    `json:"group_name"`
	URL       string    `json:"url"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Host struct {
	ID            int64        `json:"id"`
	PublicID      string       `json:"public_id"`
	UserID        int64        `json:"-"`
	Name          string       `json:"name"`
	GroupName     string       `json:"group_name"`
	Hostname      string       `json:"hostname"`
	Port          int          `json:"port"`
	Username      string       `json:"username"`
	AuthType      string       `json:"auth_type"` // "password" or "key"
	PasswordEnc   string       `json:"-"`
	PrivateKeyEnc string       `json:"-"`
	PassphraseEnc string       `json:"-"`
	HasPassword   bool         `json:"has_password"`
	HasPrivateKey bool         `json:"has_private_key"`
	HasPassphrase bool         `json:"has_passphrase"`
	LocalDir      string       `json:"local_dir"`
	RemoteDir     string       `json:"remote_dir"`
	JumpHostID    int64        `json:"jump_host_id"`
	Notes         string       `json:"notes"`
	Tags          []string     `json:"tags"`
	Metadata      HostMetadata `json:"metadata"`
	KeyMode       string       `json:"key_mode"` // WebTerm-managed key login: "", key_preferred, key_only
	tagsRaw       string
	metaRaw       string
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

type APIToken struct {
	ID            int64      `json:"id"`
	UserID        int64      `json:"-"`
	Name          string     `json:"name"`
	TokenPrefix   string     `json:"token_prefix"`
	TokenHash     string     `json:"-"`
	Scope         string     `json:"scope"`          // legacy display ("exec" / "readonly")
	Scopes        []string   `json:"scopes"`         // e.g. ["hosts:read","exec:readonly","exec:remediate"]
	AllowedGroups []string   `json:"allowed_groups"` // empty = all groups; e.g. ["tn"]
	IPAllowlist   string     `json:"ip_allowlist"`   // reserved for future IP restriction
	ExpiresAt     *time.Time `json:"expires_at"`
	RevokedAt     *time.Time `json:"revoked_at"`
	LastUsedAt    *time.Time `json:"last_used_at"`
	LastUsedIP    string     `json:"last_used_ip"`
	CreatedAt     time.Time  `json:"created_at"`
}

// HasScope reports whether the token has scope s. "a|b" means any of a or b.
func (t *APIToken) HasScope(s string) bool {
	for _, want := range strings.Split(s, "|") {
		for _, sc := range t.Scopes {
			if sc == want {
				return true
			}
		}
	}
	return false
}

// AllowsGroup checks if a host's group_name falls inside this token's allowed_groups.
// Empty allowed_groups permits all groups. A rule like "tn" matches "tn", "tn/foo", "tn / foo", "tn\foo".
func (t *APIToken) AllowsGroup(groupName string) bool {
	if len(t.AllowedGroups) == 0 {
		return true
	}
	return MatchGroupFilter(groupName, t.AllowedGroups)
}

func MatchGroupFilter(groupName string, allowed []string) bool {
	g := strings.ToLower(strings.TrimSpace(groupName))
	g = strings.ReplaceAll(g, "\\", "/")
	g = strings.ReplaceAll(g, " / ", "/")
	g = strings.Trim(g, "/")
	for _, a := range allowed {
		prefix := strings.ToLower(strings.TrimSpace(a))
		prefix = strings.ReplaceAll(prefix, "\\", "/")
		prefix = strings.ReplaceAll(prefix, " / ", "/")
		prefix = strings.Trim(prefix, "/")
		if prefix == "" {
			continue
		}
		if g == prefix || strings.HasPrefix(g, prefix+"/") {
			return true
		}
	}
	return false
}

type APIAuditLog struct {
	ID            int64     `json:"id"`
	UserID        int64     `json:"-"`
	TokenID       int64     `json:"token_id"`
	TokenName     string    `json:"token_name"`
	IP            string    `json:"ip"`
	Method        string    `json:"method"`
	Endpoint      string    `json:"endpoint"`
	HostPublicID  string    `json:"host_id"`
	HostName      string    `json:"host_name"`
	ActionSummary string    `json:"action_summary"`
	Decision      string    `json:"decision"` // "allowed" | "denied"
	ErrorCode     string    `json:"error_code"`
	ExitCode      *int      `json:"exit_code"`
	DurationMs    int64     `json:"duration_ms"`
	CreatedAt     time.Time `json:"created_at"`
}

type Store struct {
	db *sql.DB
}

func Open(dbPath string) (*Store, error) {
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)&_pragma=busy_timeout(5000)", dbPath)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	s := &Store{db: db}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate sqlite: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate() error {
	schema := `
CREATE TABLE IF NOT EXISTS users (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT UNIQUE NOT NULL,
	password_hash TEXT NOT NULL,
	totp_secret_enc TEXT NOT NULL DEFAULT '',
	totp_enabled INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE TABLE IF NOT EXISTS login_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	username TEXT NOT NULL,
	ip TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	success INTEGER NOT NULL DEFAULT 0,
	reason TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_login_logs_created ON login_logs(created_at DESC);

CREATE TABLE IF NOT EXISTS sessions (
	token TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL,
	expires_at DATETIME NOT NULL,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_sessions_expires ON sessions(expires_at);

CREATE TABLE IF NOT EXISTS hosts (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL,
	name TEXT NOT NULL,
	group_name TEXT NOT NULL DEFAULT '預設分組',
	hostname TEXT NOT NULL,
	port INTEGER NOT NULL DEFAULT 22,
	username TEXT NOT NULL,
	auth_type TEXT NOT NULL DEFAULT 'password',
	password_enc TEXT NOT NULL DEFAULT '',
	private_key_enc TEXT NOT NULL DEFAULT '',
	passphrase_enc TEXT NOT NULL DEFAULT '',
	local_dir TEXT NOT NULL DEFAULT '',
	remote_dir TEXT NOT NULL DEFAULT '',
	jump_host_id INTEGER NOT NULL DEFAULT 0,
	notes TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_hosts_user ON hosts(user_id, group_name, name);

CREATE TABLE IF NOT EXISTS snippets (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL,
	title TEXT NOT NULL,
	group_name TEXT NOT NULL DEFAULT '常用指令',
	command TEXT NOT NULL,
	auto_enter INTEGER NOT NULL DEFAULT 1,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_snippets_user ON snippets(user_id, group_name, title);

CREATE TABLE IF NOT EXISTS web_bookmarks (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL,
	name TEXT NOT NULL,
	group_name TEXT NOT NULL DEFAULT '內網管理',
	url TEXT NOT NULL,
	notes TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_web_bookmarks_user ON web_bookmarks(user_id, group_name, name);

CREATE TABLE IF NOT EXISTS user_preferences (
	user_id INTEGER PRIMARY KEY,
	prefs_json TEXT NOT NULL DEFAULT '{}',
	updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS api_tokens (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL,
	name TEXT NOT NULL,
	token_prefix TEXT NOT NULL,
	token_hash TEXT UNIQUE NOT NULL,
	scope TEXT NOT NULL DEFAULT 'exec',
	last_used_at DATETIME,
	last_used_ip TEXT NOT NULL DEFAULT '',
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_api_tokens_user ON api_tokens(user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS api_audit_logs (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL DEFAULT 0,
	token_id INTEGER NOT NULL DEFAULT 0,
	token_name TEXT NOT NULL DEFAULT '',
	ip TEXT NOT NULL DEFAULT '',
	method TEXT NOT NULL DEFAULT '',
	endpoint TEXT NOT NULL DEFAULT '',
	host_public_id TEXT NOT NULL DEFAULT '',
	host_name TEXT NOT NULL DEFAULT '',
	action_summary TEXT NOT NULL DEFAULT '',
	decision TEXT NOT NULL DEFAULT 'allowed',
	error_code TEXT NOT NULL DEFAULT '',
	exit_code INTEGER,
	duration_ms INTEGER NOT NULL DEFAULT 0,
	created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX IF NOT EXISTS idx_api_audit_logs_user ON api_audit_logs(user_id, created_at DESC);
`
	if _, err := s.db.Exec(schema); err != nil {
		return err
	}
	// Add new columns safely for existing databases.
	_, _ = s.db.Exec(`ALTER TABLE users ADD COLUMN totp_secret_enc TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE users ADD COLUMN totp_enabled INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.Exec(`ALTER TABLE hosts ADD COLUMN public_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE hosts ADD COLUMN local_dir TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE hosts ADD COLUMN remote_dir TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE hosts ADD COLUMN jump_host_id INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.Exec(`ALTER TABLE hosts ADD COLUMN tags TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE hosts ADD COLUMN metadata_json TEXT NOT NULL DEFAULT '{}'`)
	_, _ = s.db.Exec(`ALTER TABLE hosts ADD COLUMN key_mode TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE api_tokens ADD COLUMN scopes TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE api_tokens ADD COLUMN allowed_groups TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE api_tokens ADD COLUMN ip_allowlist TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.Exec(`ALTER TABLE api_tokens ADD COLUMN expires_at DATETIME`)
	_, _ = s.db.Exec(`ALTER TABLE api_tokens ADD COLUMN revoked_at DATETIME`)

	// Backfill stable UUID public_id for existing hosts.
	if rows, err := s.db.Query(`SELECT id FROM hosts WHERE public_id = '' OR public_id IS NULL`); err == nil {
		var ids []int64
		for rows.Next() {
			var id int64
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		_ = rows.Close()
		for _, id := range ids {
			_, _ = s.db.Exec(`UPDATE hosts SET public_id = ? WHERE id = ?`, newUUIDv4(), id)
		}
	}
	_, _ = s.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_hosts_public_id ON hosts(public_id)`)

	// Backfill scopes for any legacy tokens created before V1.
	_, _ = s.db.Exec(`UPDATE api_tokens SET scopes = CASE WHEN scope = 'readonly' THEN 'hosts:read' ELSE 'hosts:read,exec:readonly' END WHERE scopes = ''`)

	// Metrics (第二期：即時監測) tables.
	if err := s.migrateMetrics(); err != nil {
		return fmt.Errorf("migrate metrics: %w", err)
	}
	if err := s.migrateActionJobs(); err != nil {
		return fmt.Errorf("migrate action jobs: %w", err)
	}
	if err := s.migrateSSHKeys(); err != nil {
		return fmt.Errorf("migrate ssh keys: %w", err)
	}
	if err := s.migrateDashboard(); err != nil {
		return fmt.Errorf("migrate dashboard: %w", err)
	}
	return nil
}

func (s *Store) CountUsers() (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&count)
	return count, err
}

func (s *Store) CreateUser(username, passwordHash string) (*User, error) {
	res, err := s.db.Exec(`INSERT INTO users (username, password_hash) VALUES (?, ?)`, username, passwordHash)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetUserByID(id)
}

func (s *Store) GetUserByUsername(username string) (*User, error) {
	u := &User{}
	var totpInt int
	err := s.db.QueryRow(
		`SELECT id, username, password_hash, totp_secret_enc, totp_enabled, created_at FROM users WHERE username = ?`,
		username,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.TOTPSecretEnc, &totpInt, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	u.TOTPEnabled = totpInt != 0
	return u, err
}

func (s *Store) GetUserByID(id int64) (*User, error) {
	u := &User{}
	var totpInt int
	err := s.db.QueryRow(
		`SELECT id, username, password_hash, totp_secret_enc, totp_enabled, created_at FROM users WHERE id = ?`,
		id,
	).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.TOTPSecretEnc, &totpInt, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	u.TOTPEnabled = totpInt != 0
	return u, err
}

func (s *Store) UpdateUserPassword(userID int64, newHash string) error {
	_, err := s.db.Exec(`UPDATE users SET password_hash = ? WHERE id = ?`, newHash, userID)
	return err
}

func (s *Store) SetUserTOTP(userID int64, secretEnc string, enabled bool) error {
	val := 0
	if enabled {
		val = 1
	}
	_, err := s.db.Exec(`UPDATE users SET totp_secret_enc = ?, totp_enabled = ? WHERE id = ?`, secretEnc, val, userID)
	return err
}

func (s *Store) DeleteOtherSessions(userID int64, keepToken string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE user_id = ? AND token != ?`, userID, keepToken)
	return err
}

func (s *Store) AddLoginLog(username, ip, userAgent string, success bool, reason string) {
	val := 0
	if success {
		val = 1
	}
	if len(userAgent) > 200 {
		userAgent = userAgent[:200]
	}
	_, _ = s.db.Exec(
		`INSERT INTO login_logs (username, ip, user_agent, success, reason) VALUES (?, ?, ?, ?, ?)`,
		username, ip, userAgent, val, reason,
	)
	// Keep only latest 100 entries to prevent unbounded growth.
	_, _ = s.db.Exec(`DELETE FROM login_logs WHERE id NOT IN (SELECT id FROM login_logs ORDER BY id DESC LIMIT 100)`)
}

func (s *Store) ListLoginLogs(limit int) ([]LoginLog, error) {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	rows, err := s.db.Query(`
		SELECT id, username, ip, user_agent, success, reason, created_at
		FROM login_logs
		ORDER BY id DESC
		LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	logs := make([]LoginLog, 0)
	for rows.Next() {
		var l LoginLog
		var okInt int
		if err := rows.Scan(&l.ID, &l.Username, &l.IP, &l.UserAgent, &okInt, &l.Reason, &l.CreatedAt); err != nil {
			return nil, err
		}
		l.Success = okInt != 0
		logs = append(logs, l)
	}
	return logs, rows.Err()
}

func (s *Store) CreateSession(token string, userID int64, expiresAt time.Time) error {
	_, err := s.db.Exec(
		`INSERT INTO sessions (token, user_id, expires_at) VALUES (?, ?, ?)`,
		token, userID, expiresAt.UTC(),
	)
	return err
}

func (s *Store) GetSessionUser(token string) (*User, error) {
	u := &User{}
	var totpInt int
	err := s.db.QueryRow(`
		SELECT u.id, u.username, u.password_hash, u.totp_secret_enc, u.totp_enabled, u.created_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token = ? AND s.expires_at > ?
	`, token, time.Now().UTC()).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.TOTPSecretEnc, &totpInt, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	u.TOTPEnabled = totpInt != 0
	return u, err
}

func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token = ?`, token)
	return err
}

func (s *Store) PruneExpiredSessions() error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE expires_at <= ?`, time.Now().UTC())
	return err
}

func (s *Store) ListHosts(userID int64) ([]Host, error) {
	rows, err := s.db.Query(`
		SELECT id, public_id, user_id, name, group_name, hostname, port, username, auth_type,
		       password_enc, private_key_enc, passphrase_enc, local_dir, remote_dir, jump_host_id, notes, tags, metadata_json, key_mode, created_at, updated_at
		FROM hosts
		WHERE user_id = ?
		ORDER BY group_name COLLATE NOCASE ASC, name COLLATE NOCASE ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	hosts := make([]Host, 0)
	for rows.Next() {
		var h Host
		if err := rows.Scan(
			&h.ID, &h.PublicID, &h.UserID, &h.Name, &h.GroupName, &h.Hostname, &h.Port, &h.Username, &h.AuthType,
			&h.PasswordEnc, &h.PrivateKeyEnc, &h.PassphraseEnc, &h.LocalDir, &h.RemoteDir, &h.JumpHostID, &h.Notes, &h.tagsRaw, &h.metaRaw, &h.KeyMode, &h.CreatedAt, &h.UpdatedAt,
		); err != nil {
			return nil, err
		}
		h.HasPassword = h.PasswordEnc != ""
		h.HasPrivateKey = h.PrivateKeyEnc != ""
		h.HasPassphrase = h.PassphraseEnc != ""
		h.decodeMeta()
		hosts = append(hosts, h)
	}
	return hosts, rows.Err()
}

func (s *Store) GetHost(userID, hostID int64) (*Host, error) {
	var h Host
	err := s.db.QueryRow(`
		SELECT id, public_id, user_id, name, group_name, hostname, port, username, auth_type,
		       password_enc, private_key_enc, passphrase_enc, local_dir, remote_dir, jump_host_id, notes, tags, metadata_json, key_mode, created_at, updated_at
		FROM hosts
		WHERE id = ? AND user_id = ?
	`, hostID, userID).Scan(
		&h.ID, &h.PublicID, &h.UserID, &h.Name, &h.GroupName, &h.Hostname, &h.Port, &h.Username, &h.AuthType,
		&h.PasswordEnc, &h.PrivateKeyEnc, &h.PassphraseEnc, &h.LocalDir, &h.RemoteDir, &h.JumpHostID, &h.Notes, &h.tagsRaw, &h.metaRaw, &h.KeyMode, &h.CreatedAt, &h.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	h.HasPassword = h.PasswordEnc != ""
	h.HasPrivateKey = h.PrivateKeyEnc != ""
	h.HasPassphrase = h.PassphraseEnc != ""
	h.decodeMeta()
	return &h, nil
}

func (s *Store) GetHostByPublicID(userID int64, publicID string) (*Host, error) {
	var h Host
	err := s.db.QueryRow(`
		SELECT id, public_id, user_id, name, group_name, hostname, port, username, auth_type,
		       password_enc, private_key_enc, passphrase_enc, local_dir, remote_dir, jump_host_id, notes, tags, metadata_json, key_mode, created_at, updated_at
		FROM hosts
		WHERE public_id = ? AND user_id = ?
	`, publicID, userID).Scan(
		&h.ID, &h.PublicID, &h.UserID, &h.Name, &h.GroupName, &h.Hostname, &h.Port, &h.Username, &h.AuthType,
		&h.PasswordEnc, &h.PrivateKeyEnc, &h.PassphraseEnc, &h.LocalDir, &h.RemoteDir, &h.JumpHostID, &h.Notes, &h.tagsRaw, &h.metaRaw, &h.KeyMode, &h.CreatedAt, &h.UpdatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	h.HasPassword = h.PasswordEnc != ""
	h.HasPrivateKey = h.PrivateKeyEnc != ""
	h.HasPassphrase = h.PassphraseEnc != ""
	h.decodeMeta()
	return &h, nil
}

func (s *Store) CreateHost(h *Host) (*Host, error) {
	pubID := strings.TrimSpace(h.PublicID)
	if pubID == "" {
		pubID = newUUIDv4()
	}
	res, err := s.db.Exec(`
		INSERT INTO hosts (public_id, user_id, name, group_name, hostname, port, username, auth_type,
		                   password_enc, private_key_enc, passphrase_enc, local_dir, remote_dir, jump_host_id, notes)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, pubID, h.UserID, h.Name, h.GroupName, h.Hostname, h.Port, h.Username, h.AuthType,
		h.PasswordEnc, h.PrivateKeyEnc, h.PassphraseEnc, h.LocalDir, h.RemoteDir, h.JumpHostID, h.Notes)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetHost(h.UserID, id)
}

func (s *Store) UpdateHost(h *Host) (*Host, error) {
	res, err := s.db.Exec(`
		UPDATE hosts
		SET name = ?, group_name = ?, hostname = ?, port = ?, username = ?, auth_type = ?,
		    password_enc = ?, private_key_enc = ?, passphrase_enc = ?, local_dir = ?, remote_dir = ?, jump_host_id = ?, notes = ?,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND user_id = ?
	`, h.Name, h.GroupName, h.Hostname, h.Port, h.Username, h.AuthType,
		h.PasswordEnc, h.PrivateKeyEnc, h.PassphraseEnc, h.LocalDir, h.RemoteDir, h.JumpHostID, h.Notes, h.ID, h.UserID)
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrNotFound
	}
	return s.GetHost(h.UserID, h.ID)
}

func (s *Store) DeleteHost(userID, hostID int64) error {
	res, err := s.db.Exec(`DELETE FROM hosts WHERE id = ? AND user_id = ?`, hostID, userID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) RenameHostGroup(userID int64, oldGroup, newGroup string) (int64, error) {
	res, err := s.db.Exec(`
		UPDATE hosts
		SET group_name = ?, updated_at = CURRENT_TIMESTAMP
		WHERE user_id = ? AND group_name = ?
	`, newGroup, userID, oldGroup)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *Store) ListSnippets(userID int64) ([]Snippet, error) {
	rows, err := s.db.Query(`
		SELECT id, user_id, title, group_name, command, auto_enter, created_at, updated_at
		FROM snippets
		WHERE user_id = ?
		ORDER BY group_name COLLATE NOCASE ASC, title COLLATE NOCASE ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]Snippet, 0)
	for rows.Next() {
		var sn Snippet
		var autoInt int
		if err := rows.Scan(&sn.ID, &sn.UserID, &sn.Title, &sn.GroupName, &sn.Command, &autoInt, &sn.CreatedAt, &sn.UpdatedAt); err != nil {
			return nil, err
		}
		sn.AutoEnter = autoInt != 0
		list = append(list, sn)
	}
	return list, rows.Err()
}

func (s *Store) CreateSnippet(sn *Snippet) (*Snippet, error) {
	autoInt := 0
	if sn.AutoEnter {
		autoInt = 1
	}
	res, err := s.db.Exec(`
		INSERT INTO snippets (user_id, title, group_name, command, auto_enter)
		VALUES (?, ?, ?, ?, ?)
	`, sn.UserID, sn.Title, sn.GroupName, sn.Command, autoInt)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetSnippet(sn.UserID, id)
}

func (s *Store) GetSnippet(userID, snippetID int64) (*Snippet, error) {
	var sn Snippet
	var autoInt int
	err := s.db.QueryRow(`
		SELECT id, user_id, title, group_name, command, auto_enter, created_at, updated_at
		FROM snippets
		WHERE id = ? AND user_id = ?
	`, snippetID, userID).Scan(&sn.ID, &sn.UserID, &sn.Title, &sn.GroupName, &sn.Command, &autoInt, &sn.CreatedAt, &sn.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sn.AutoEnter = autoInt != 0
	return &sn, nil
}

func (s *Store) UpdateSnippet(sn *Snippet) (*Snippet, error) {
	autoInt := 0
	if sn.AutoEnter {
		autoInt = 1
	}
	res, err := s.db.Exec(`
		UPDATE snippets
		SET title = ?, group_name = ?, command = ?, auto_enter = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND user_id = ?
	`, sn.Title, sn.GroupName, sn.Command, autoInt, sn.ID, sn.UserID)
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrNotFound
	}
	return s.GetSnippet(sn.UserID, sn.ID)
}

func (s *Store) DeleteSnippet(userID, snippetID int64) error {
	res, err := s.db.Exec(`DELETE FROM snippets WHERE id = ? AND user_id = ?`, snippetID, userID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ListWebBookmarks(userID int64) ([]WebBookmark, error) {
	rows, err := s.db.Query(`
		SELECT id, user_id, name, group_name, url, notes, created_at, updated_at
		FROM web_bookmarks
		WHERE user_id = ?
		ORDER BY group_name COLLATE NOCASE ASC, name COLLATE NOCASE ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]WebBookmark, 0)
	for rows.Next() {
		var b WebBookmark
		if err := rows.Scan(&b.ID, &b.UserID, &b.Name, &b.GroupName, &b.URL, &b.Notes, &b.CreatedAt, &b.UpdatedAt); err != nil {
			return nil, err
		}
		list = append(list, b)
	}
	return list, rows.Err()
}

func (s *Store) GetWebBookmark(userID, bookmarkID int64) (*WebBookmark, error) {
	var b WebBookmark
	err := s.db.QueryRow(`
		SELECT id, user_id, name, group_name, url, notes, created_at, updated_at
		FROM web_bookmarks
		WHERE id = ? AND user_id = ?
	`, bookmarkID, userID).Scan(&b.ID, &b.UserID, &b.Name, &b.GroupName, &b.URL, &b.Notes, &b.CreatedAt, &b.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &b, err
}

func (s *Store) CreateWebBookmark(b *WebBookmark) (*WebBookmark, error) {
	res, err := s.db.Exec(`
		INSERT INTO web_bookmarks (user_id, name, group_name, url, notes)
		VALUES (?, ?, ?, ?, ?)
	`, b.UserID, b.Name, b.GroupName, b.URL, b.Notes)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetWebBookmark(b.UserID, id)
}

func (s *Store) UpdateWebBookmark(b *WebBookmark) (*WebBookmark, error) {
	res, err := s.db.Exec(`
		UPDATE web_bookmarks
		SET name = ?, group_name = ?, url = ?, notes = ?, updated_at = CURRENT_TIMESTAMP
		WHERE id = ? AND user_id = ?
	`, b.Name, b.GroupName, b.URL, b.Notes, b.ID, b.UserID)
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrNotFound
	}
	return s.GetWebBookmark(b.UserID, b.ID)
}

func (s *Store) DeleteWebBookmark(userID, bookmarkID int64) error {
	res, err := s.db.Exec(`DELETE FROM web_bookmarks WHERE id = ? AND user_id = ?`, bookmarkID, userID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) GetUserPreferences(userID int64) (string, error) {
	var raw string
	err := s.db.QueryRow(`SELECT prefs_json FROM user_preferences WHERE user_id = ?`, userID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return raw, nil
}

func (s *Store) SaveUserPreferences(userID int64, prefsJSON string) error {
	_, err := s.db.Exec(
		`INSERT INTO user_preferences (user_id, prefs_json, updated_at)
		 VALUES (?, ?, CURRENT_TIMESTAMP)
		 ON CONFLICT(user_id) DO UPDATE SET prefs_json = excluded.prefs_json, updated_at = CURRENT_TIMESTAMP`,
		userID, prefsJSON,
	)
	return err
}

func (s *Store) ListAPITokens(userID int64) ([]APIToken, error) {
	rows, err := s.db.Query(
		`SELECT id, user_id, name, token_prefix, scope, scopes, allowed_groups, ip_allowlist,
		        expires_at, revoked_at, last_used_at, last_used_ip, created_at
		 FROM api_tokens WHERE user_id = ? ORDER BY created_at DESC, id DESC`,
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]APIToken, 0)
	for rows.Next() {
		var t APIToken
		var scopesCSV, groupsCSV string
		var expiresAt, revokedAt, lastUsed sql.NullTime
		if err := rows.Scan(
			&t.ID, &t.UserID, &t.Name, &t.TokenPrefix, &t.Scope, &scopesCSV, &groupsCSV, &t.IPAllowlist,
			&expiresAt, &revokedAt, &lastUsed, &t.LastUsedIP, &t.CreatedAt,
		); err != nil {
			return nil, err
		}
		t.Scopes = splitCSV(scopesCSV)
		t.AllowedGroups = splitCSV(groupsCSV)
		if expiresAt.Valid {
			ts := expiresAt.Time
			t.ExpiresAt = &ts
		}
		if revokedAt.Valid {
			ts := revokedAt.Time
			t.RevokedAt = &ts
		}
		if lastUsed.Valid {
			ts := lastUsed.Time
			t.LastUsedAt = &ts
		}
		list = append(list, t)
	}
	return list, rows.Err()
}

func (s *Store) GetAPIToken(userID, tokenID int64) (*APIToken, error) {
	var t APIToken
	var scopesCSV, groupsCSV string
	var expiresAt, revokedAt, lastUsed sql.NullTime
	err := s.db.QueryRow(
		`SELECT id, user_id, name, token_prefix, scope, scopes, allowed_groups, ip_allowlist,
		        expires_at, revoked_at, last_used_at, last_used_ip, created_at
		 FROM api_tokens WHERE id = ? AND user_id = ?`,
		tokenID, userID,
	).Scan(
		&t.ID, &t.UserID, &t.Name, &t.TokenPrefix, &t.Scope, &scopesCSV, &groupsCSV, &t.IPAllowlist,
		&expiresAt, &revokedAt, &lastUsed, &t.LastUsedIP, &t.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Scopes = splitCSV(scopesCSV)
	t.AllowedGroups = splitCSV(groupsCSV)
	if expiresAt.Valid {
		ts := expiresAt.Time
		t.ExpiresAt = &ts
	}
	if revokedAt.Valid {
		ts := revokedAt.Time
		t.RevokedAt = &ts
	}
	if lastUsed.Valid {
		ts := lastUsed.Time
		t.LastUsedAt = &ts
	}
	return &t, nil
}

func (s *Store) CreateAPITokenV1(
	userID int64,
	name, prefix, tokenHash string,
	scopes, allowedGroups []string,
	ipAllowlist string,
	expiresAt *time.Time,
) (*APIToken, error) {
	legacyScope := "readonly"
	for _, sc := range scopes {
		if sc == "exec:readonly" || sc == "exec:remediate" {
			legacyScope = "exec"
			break
		}
	}
	var expVal any
	if expiresAt != nil {
		expVal = expiresAt.UTC()
	}
	res, err := s.db.Exec(
		`INSERT INTO api_tokens (user_id, name, token_prefix, token_hash, scope, scopes, allowed_groups, ip_allowlist, expires_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		userID, name, prefix, tokenHash, legacyScope, joinCSV(scopes), joinCSV(allowedGroups), strings.TrimSpace(ipAllowlist), expVal,
	)
	if err != nil {
		return nil, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return nil, err
	}
	return s.GetAPIToken(userID, id)
}

func (s *Store) RotateAPIToken(userID, tokenID int64, newPrefix, newHash string) (*APIToken, error) {
	res, err := s.db.Exec(
		`UPDATE api_tokens
		 SET token_prefix = ?, token_hash = ?, revoked_at = NULL
		 WHERE id = ? AND user_id = ?`,
		newPrefix, newHash, tokenID, userID,
	)
	if err != nil {
		return nil, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return nil, err
	}
	if affected == 0 {
		return nil, ErrNotFound
	}
	return s.GetAPIToken(userID, tokenID)
}

func (s *Store) DeleteAPIToken(userID, tokenID int64) error {
	res, err := s.db.Exec(`DELETE FROM api_tokens WHERE id = ? AND user_id = ?`, tokenID, userID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) LookupAPITokenByHash(tokenHash, clientIP string) (*User, *APIToken, error) {
	var u User
	var t APIToken
	var scopesCSV, groupsCSV string
	var expiresAt, revokedAt, lastUsed sql.NullTime
	var totpEnabled int
	err := s.db.QueryRow(
		`SELECT t.id, t.user_id, t.name, t.token_prefix, t.scope, t.scopes, t.allowed_groups, t.ip_allowlist,
		        t.expires_at, t.revoked_at, t.last_used_at, t.last_used_ip, t.created_at,
		        u.id, u.username, u.password_hash, u.totp_secret_enc, u.totp_enabled, u.created_at
		 FROM api_tokens t
		 JOIN users u ON u.id = t.user_id
		 WHERE t.token_hash = ?`,
		tokenHash,
	).Scan(
		&t.ID, &t.UserID, &t.Name, &t.TokenPrefix, &t.Scope, &scopesCSV, &groupsCSV, &t.IPAllowlist,
		&expiresAt, &revokedAt, &lastUsed, &t.LastUsedIP, &t.CreatedAt,
		&u.ID, &u.Username, &u.PasswordHash, &u.TOTPSecretEnc, &totpEnabled, &u.CreatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	t.Scopes = splitCSV(scopesCSV)
	t.AllowedGroups = splitCSV(groupsCSV)
	if expiresAt.Valid {
		ts := expiresAt.Time
		t.ExpiresAt = &ts
	}
	if revokedAt.Valid {
		ts := revokedAt.Time
		t.RevokedAt = &ts
	}
	if lastUsed.Valid {
		ts := lastUsed.Time
		t.LastUsedAt = &ts
	}
	u.TOTPEnabled = totpEnabled != 0

	// Only touch last_used_at if token is active and not expired.
	if t.RevokedAt == nil && (t.ExpiresAt == nil || t.ExpiresAt.After(time.Now().UTC())) {
		_, _ = s.db.Exec(
			`UPDATE api_tokens SET last_used_at = CURRENT_TIMESTAMP, last_used_ip = ? WHERE id = ?`,
			clientIP, t.ID,
		)
	}
	return &u, &t, nil
}

func (s *Store) AddAPIAuditLog(entry APIAuditLog) {
	var exitVal any
	if entry.ExitCode != nil {
		exitVal = *entry.ExitCode
	}
	_, _ = s.db.Exec(
		`INSERT INTO api_audit_logs
		 (user_id, token_id, token_name, ip, method, endpoint, host_public_id, host_name,
		  action_summary, decision, error_code, exit_code, duration_ms)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		entry.UserID, entry.TokenID, entry.TokenName, entry.IP, entry.Method, entry.Endpoint,
		entry.HostPublicID, entry.HostName, entry.ActionSummary, entry.Decision, entry.ErrorCode,
		exitVal, entry.DurationMs,
	)
}

func (s *Store) ListAPIAuditLogs(userID int64, limit int) ([]APIAuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(
		`SELECT id, user_id, token_id, token_name, ip, method, endpoint, host_public_id, host_name,
		        action_summary, decision, error_code, exit_code, duration_ms, created_at
		 FROM api_audit_logs
		 WHERE user_id = ?
		 ORDER BY id DESC
		 LIMIT ?`,
		userID, limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	list := make([]APIAuditLog, 0)
	for rows.Next() {
		var item APIAuditLog
		var exitCode sql.NullInt64
		if err := rows.Scan(
			&item.ID, &item.UserID, &item.TokenID, &item.TokenName, &item.IP, &item.Method, &item.Endpoint,
			&item.HostPublicID, &item.HostName, &item.ActionSummary, &item.Decision, &item.ErrorCode,
			&exitCode, &item.DurationMs, &item.CreatedAt,
		); err != nil {
			return nil, err
		}
		if exitCode.Valid {
			v := int(exitCode.Int64)
			item.ExitCode = &v
		}
		list = append(list, item)
	}
	return list, rows.Err()
}

package store

// WebTerm-managed SSH login keys (待修改清單第 2 項).
//
// The private key is stored only encrypted with WebTerm's master key and is
// never returned by any API. Lifecycle per user:
//   active   – offered first on every key login
//   standby  – generated for rotation; offered after the active key
//   retiring – the previous active key after promotion; still offered
//   retired  – private key wiped; no longer offered

import (
	"database/sql"
	"errors"
	"time"
)

const (
	KeyStatusActive   = "active"
	KeyStatusStandby  = "standby"
	KeyStatusRetiring = "retiring"
	KeyStatusRetired  = "retired"
)

type SSHKey struct {
	ID            int64      `json:"id"`
	UserID        int64      `json:"-"`
	Name          string     `json:"name"`
	Algorithm     string     `json:"algorithm"`
	PublicKey     string     `json:"public_key"` // authorized_keys line
	Fingerprint   string     `json:"fingerprint"`
	PrivateKeyEnc string     `json:"-"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"created_at"`
	ActivatedAt   *time.Time `json:"activated_at"`
	RetiredAt     *time.Time `json:"retired_at"`
}

type HostKeyInstall struct {
	HostID      int64      `json:"host_id"`
	KeyID       int64      `json:"key_id"`
	InstalledAt time.Time  `json:"installed_at"`
	VerifiedAt  *time.Time `json:"verified_at"`
	RemovedAt   *time.Time `json:"removed_at"`
}

type HostAuthStatus struct {
	HostID          int64      `json:"host_id"`
	LastMethod      string     `json:"last_method"`
	LastFingerprint string     `json:"last_fingerprint"`
	LastManagedKey  bool       `json:"last_managed_key"`
	LastAt          *time.Time `json:"last_at"`
	LastFallbackAt  *time.Time `json:"last_fallback_at"`
	LastError       string     `json:"last_error"`
	FallbackCount   int64      `json:"fallback_count"`
	KeyOKCount      int64      `json:"key_ok_count"`
}

type HostAuthEvent struct {
	ID        int64     `json:"id"`
	HostID    int64     `json:"host_id"`
	HostName  string    `json:"host_name"`
	Event     string    `json:"event"` // key_fallback_password | key_only_failed | key_installed | key_removed | mode_changed
	Detail    string    `json:"detail"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) migrateSSHKeys() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS ssh_keys (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL,
	name TEXT NOT NULL DEFAULT '',
	algorithm TEXT NOT NULL,
	public_key TEXT NOT NULL,
	fingerprint TEXT NOT NULL,
	private_key_enc TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	activated_at INTEGER,
	retired_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_ssh_keys_user ON ssh_keys(user_id, status);

CREATE TABLE IF NOT EXISTS host_key_installs (
	host_id INTEGER NOT NULL,
	key_id INTEGER NOT NULL,
	installed_at INTEGER NOT NULL,
	verified_at INTEGER,
	removed_at INTEGER,
	PRIMARY KEY (host_id, key_id)
);

CREATE TABLE IF NOT EXISTS host_auth_status (
	host_id INTEGER PRIMARY KEY,
	last_method TEXT NOT NULL DEFAULT '',
	last_fingerprint TEXT NOT NULL DEFAULT '',
	last_managed_key INTEGER NOT NULL DEFAULT 0,
	last_at INTEGER,
	last_fallback_at INTEGER,
	last_error TEXT NOT NULL DEFAULT '',
	fallback_count INTEGER NOT NULL DEFAULT 0,
	key_ok_count INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS host_auth_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user_id INTEGER NOT NULL,
	host_id INTEGER NOT NULL,
	host_name TEXT NOT NULL DEFAULT '',
	event TEXT NOT NULL,
	detail TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_host_auth_events_user ON host_auth_events(user_id, created_at DESC);`)
	return err
}

func nullMs(v sql.NullInt64) *time.Time {
	if !v.Valid {
		return nil
	}
	t := msToTime(v.Int64)
	return &t
}

const sshKeyCols = `id, user_id, name, algorithm, public_key, fingerprint, private_key_enc, status, created_at, activated_at, retired_at`

func scanSSHKey(sc interface{ Scan(...any) error }) (*SSHKey, error) {
	var k SSHKey
	var created int64
	var act, ret sql.NullInt64
	if err := sc.Scan(&k.ID, &k.UserID, &k.Name, &k.Algorithm, &k.PublicKey, &k.Fingerprint, &k.PrivateKeyEnc, &k.Status, &created, &act, &ret); err != nil {
		return nil, err
	}
	k.CreatedAt = msToTime(created)
	k.ActivatedAt, k.RetiredAt = nullMs(act), nullMs(ret)
	return &k, nil
}

func (s *Store) CreateSSHKey(k *SSHKey) error {
	var act any
	if k.ActivatedAt != nil {
		act = k.ActivatedAt.UnixMilli()
	}
	res, err := s.db.Exec(`INSERT INTO ssh_keys (user_id, name, algorithm, public_key, fingerprint, private_key_enc, status, created_at, activated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, k.UserID, k.Name, k.Algorithm, k.PublicKey, k.Fingerprint, k.PrivateKeyEnc, k.Status, k.CreatedAt.UnixMilli(), act)
	if err != nil {
		return err
	}
	k.ID, err = res.LastInsertId()
	return err
}

// ListSSHKeys returns all keys of a user, newest first.
func (s *Store) ListSSHKeys(userID int64) ([]SSHKey, error) {
	rows, err := s.db.Query(`SELECT `+sshKeyCols+` FROM ssh_keys WHERE user_id = ? ORDER BY id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SSHKey{}
	for rows.Next() {
		k, err := scanSSHKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *k)
	}
	return out, rows.Err()
}

func (s *Store) GetSSHKey(userID, id int64) (*SSHKey, error) {
	k, err := scanSSHKey(s.db.QueryRow(`SELECT `+sshKeyCols+` FROM ssh_keys WHERE user_id = ? AND id = ?`, userID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return k, err
}

// PromoteSSHKey makes standby key id active and the previous active key retiring (one transaction).
func (s *Store) PromoteSSHKey(userID, id int64, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec(`UPDATE ssh_keys SET status = 'retiring' WHERE user_id = ? AND status = 'active'`, userID)
	if err != nil {
		return err
	}
	_ = res
	res, err = tx.Exec(`UPDATE ssh_keys SET status = 'active', activated_at = ? WHERE user_id = ? AND id = ? AND status = 'standby'`, now.UnixMilli(), userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return tx.Commit()
}

// RetireSSHKey wipes the private key of a retiring/standby key; it is never offered again.
func (s *Store) RetireSSHKey(userID, id int64, now time.Time) error {
	res, err := s.db.Exec(`UPDATE ssh_keys SET status = 'retired', private_key_enc = '', retired_at = ?
		WHERE user_id = ? AND id = ? AND status IN ('retiring', 'standby')`, now.UnixMilli(), userID, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UpsertHostKeyInstall(hostID, keyID int64, installed time.Time, verified *time.Time) error {
	var v any
	if verified != nil {
		v = verified.UnixMilli()
	}
	_, err := s.db.Exec(`INSERT INTO host_key_installs (host_id, key_id, installed_at, verified_at, removed_at) VALUES (?, ?, ?, ?, NULL)
		ON CONFLICT(host_id, key_id) DO UPDATE SET installed_at = excluded.installed_at,
		  verified_at = COALESCE(excluded.verified_at, host_key_installs.verified_at), removed_at = NULL`,
		hostID, keyID, installed.UnixMilli(), v)
	return err
}

func (s *Store) MarkHostKeyVerified(hostID, keyID int64, at time.Time) error {
	_, err := s.db.Exec(`INSERT INTO host_key_installs (host_id, key_id, installed_at, verified_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(host_id, key_id) DO UPDATE SET verified_at = excluded.verified_at, removed_at = NULL`,
		hostID, keyID, at.UnixMilli(), at.UnixMilli())
	return err
}

func (s *Store) MarkHostKeyRemoved(hostID, keyID int64, at time.Time) error {
	_, err := s.db.Exec(`UPDATE host_key_installs SET removed_at = ? WHERE host_id = ? AND key_id = ?`, at.UnixMilli(), hostID, keyID)
	return err
}

// ListHostKeyInstalls returns installs for all hosts of a user's keys.
func (s *Store) ListHostKeyInstalls(userID int64) ([]HostKeyInstall, error) {
	rows, err := s.db.Query(`SELECT i.host_id, i.key_id, i.installed_at, i.verified_at, i.removed_at
		FROM host_key_installs i JOIN ssh_keys k ON k.id = i.key_id WHERE k.user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HostKeyInstall{}
	for rows.Next() {
		var i HostKeyInstall
		var inst int64
		var ver, rem sql.NullInt64
		if err := rows.Scan(&i.HostID, &i.KeyID, &inst, &ver, &rem); err != nil {
			return nil, err
		}
		i.InstalledAt = msToTime(inst)
		i.VerifiedAt, i.RemovedAt = nullMs(ver), nullMs(rem)
		out = append(out, i)
	}
	return out, rows.Err()
}

// SetHostKeyMode changes the login mode; bumps updated_at so pooled
// connections (metrics collector) reconnect with the new method.
func (s *Store) SetHostKeyMode(userID, hostID int64, mode string) error {
	res, err := s.db.Exec(`UPDATE hosts SET key_mode = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, mode, hostID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetHostsKeyMode sets the mode on several host entries (one login account) atomically.
func (s *Store) SetHostsKeyMode(userID int64, hostIDs []int64, mode string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range hostIDs {
		if _, err := tx.Exec(`UPDATE hosts SET key_mode = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`, mode, id, userID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ResetHostKeyState forgets key login state of an entry that now points at a
// different login account, so the old machine's state does not carry over.
func (s *Store) ResetHostKeyState(userID, hostID int64) error {
	if err := s.SetHostKeyMode(userID, hostID, ""); err != nil {
		return err
	}
	if _, err := s.db.Exec(`DELETE FROM host_key_installs WHERE host_id = ?`, hostID); err != nil {
		return err
	}
	_, err := s.db.Exec(`DELETE FROM host_auth_status WHERE host_id = ?`, hostID)
	return err
}

// RecordHostAuth updates the per-host auth status counters.
func (s *Store) RecordHostAuth(hostID int64, method, fp string, managed, fallback bool, errMsg string, at time.Time) error {
	ms := at.UnixMilli()
	var fb any
	if fallback {
		fb = ms
	}
	keyOK := 0
	if managed && method == "publickey" {
		keyOK = 1
	}
	fbN := 0
	if fallback {
		fbN = 1
	}
	_, err := s.db.Exec(`INSERT INTO host_auth_status (host_id, last_method, last_fingerprint, last_managed_key, last_at, last_fallback_at, last_error, fallback_count, key_ok_count)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(host_id) DO UPDATE SET last_method = excluded.last_method, last_fingerprint = excluded.last_fingerprint,
		  last_managed_key = excluded.last_managed_key, last_at = excluded.last_at,
		  last_fallback_at = COALESCE(excluded.last_fallback_at, host_auth_status.last_fallback_at),
		  last_error = excluded.last_error,
		  fallback_count = host_auth_status.fallback_count + excluded.fallback_count,
		  key_ok_count = host_auth_status.key_ok_count + excluded.key_ok_count`,
		hostID, method, fp, boolToInt(managed), ms, fb, errMsg, fbN, keyOK)
	return err
}

func (s *Store) ListHostAuthStatus(userID int64) (map[int64]HostAuthStatus, error) {
	rows, err := s.db.Query(`SELECT a.host_id, a.last_method, a.last_fingerprint, a.last_managed_key, a.last_at, a.last_fallback_at, a.last_error,
		a.fallback_count, a.key_ok_count FROM host_auth_status a JOIN hosts h ON h.id = a.host_id WHERE h.user_id = ?`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]HostAuthStatus{}
	for rows.Next() {
		var a HostAuthStatus
		var managed int
		var last, fb sql.NullInt64
		if err := rows.Scan(&a.HostID, &a.LastMethod, &a.LastFingerprint, &managed, &last, &fb, &a.LastError, &a.FallbackCount, &a.KeyOKCount); err != nil {
			return nil, err
		}
		a.LastManagedKey = managed != 0
		a.LastAt, a.LastFallbackAt = nullMs(last), nullMs(fb)
		out[a.HostID] = a
	}
	return out, rows.Err()
}

func (s *Store) AddHostAuthEvent(e HostAuthEvent, userID int64) {
	_, _ = s.db.Exec(`INSERT INTO host_auth_events (user_id, host_id, host_name, event, detail, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		userID, e.HostID, e.HostName, e.Event, e.Detail, e.CreatedAt.UnixMilli())
	_, _ = s.db.Exec(`DELETE FROM host_auth_events WHERE created_at < ?`, e.CreatedAt.Add(-90*24*time.Hour).UnixMilli())
}

func (s *Store) ListHostAuthEvents(userID int64, limit int) ([]HostAuthEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT id, host_id, host_name, event, detail, created_at FROM host_auth_events WHERE user_id = ? ORDER BY created_at DESC, id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HostAuthEvent{}
	for rows.Next() {
		var e HostAuthEvent
		var c int64
		if err := rows.Scan(&e.ID, &e.HostID, &e.HostName, &e.Event, &e.Detail, &c); err != nil {
			return nil, err
		}
		e.CreatedAt = msToTime(c)
		out = append(out, e)
	}
	return out, rows.Err()
}

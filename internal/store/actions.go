package store

// Remediation action jobs (第三期：具名寫入動作). One row per job; it is the
// audit record of the job: who (token), when, which host, action, params,
// reason, idempotency key, source IP, timeline, exit code and output tail.
// Rows are never deleted by WebTerm. After a job finishes only
// host_recovered_at may still be filled in (late reboot recovery).

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

type ActionJob struct {
	ID              string
	UserID          int64
	TokenID         int64
	TokenName       string
	HostPublicID    string
	HostName        string
	EndpointKey     string
	Action          string
	ParamsJSON      string
	Reason          string
	IdempotencyKey  string
	RequestHash     string
	ClientIP        string
	RiskLevel       string
	Status          string
	ErrorCode       string
	ExitCode        *int
	CreatedAt       time.Time
	StartedAt       *time.Time
	FinishedAt      *time.Time
	OutputTail      string
	OutputTruncated bool
	ResultJSON      string
	HostRecoveredAt *time.Time
	Warnings        string // newline separated
}

var ErrIdempotencyExists = errors.New("idempotency key exists")

func (s *Store) migrateActionJobs() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS action_jobs (
	id TEXT PRIMARY KEY,
	user_id INTEGER NOT NULL,
	token_id INTEGER NOT NULL,
	token_name TEXT NOT NULL DEFAULT '',
	host_public_id TEXT NOT NULL,
	host_name TEXT NOT NULL DEFAULT '',
	endpoint_key TEXT NOT NULL,
	action TEXT NOT NULL,
	params_json TEXT NOT NULL DEFAULT '{}',
	reason TEXT NOT NULL DEFAULT '',
	idempotency_key TEXT NOT NULL,
	request_hash TEXT NOT NULL DEFAULT '',
	client_ip TEXT NOT NULL DEFAULT '',
	risk_level TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	error_code TEXT NOT NULL DEFAULT '',
	exit_code INTEGER,
	created_at INTEGER NOT NULL,
	started_at INTEGER,
	finished_at INTEGER,
	output_tail TEXT NOT NULL DEFAULT '',
	output_truncated INTEGER NOT NULL DEFAULT 0,
	result_json TEXT NOT NULL DEFAULT '',
	host_recovered_at INTEGER,
	warnings TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS idx_action_jobs_idem ON action_jobs(token_id, idempotency_key);
CREATE INDEX IF NOT EXISTS idx_action_jobs_user_time ON action_jobs(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_action_jobs_endpoint ON action_jobs(user_id, endpoint_key, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_action_jobs_status ON action_jobs(status);

CREATE TABLE IF NOT EXISTS remediation_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	settings_json TEXT NOT NULL DEFAULT '{}',
	updated_at INTEGER NOT NULL DEFAULT 0
);`)
	return err
}

func msPtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UnixMilli()
}

// CreateActionJob inserts a new job. Returns ErrIdempotencyExists if the
// (token, idempotency_key) pair is already used.
func (s *Store) CreateActionJob(j *ActionJob) error {
	_, err := s.db.Exec(`INSERT INTO action_jobs (id, user_id, token_id, token_name, host_public_id, host_name, endpoint_key,
		action, params_json, reason, idempotency_key, request_hash, client_ip, risk_level, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		j.ID, j.UserID, j.TokenID, j.TokenName, j.HostPublicID, j.HostName, j.EndpointKey,
		j.Action, j.ParamsJSON, j.Reason, j.IdempotencyKey, j.RequestHash, j.ClientIP, j.RiskLevel, j.Status, j.CreatedAt.UnixMilli())
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return ErrIdempotencyExists
	}
	return err
}

// UpdateActionJobProgress stores the running state (only while not finished).
func (s *Store) UpdateActionJobProgress(j *ActionJob) error {
	_, err := s.db.Exec(`UPDATE action_jobs SET status = ?, started_at = ?, output_tail = ?, output_truncated = ?
		WHERE id = ? AND finished_at IS NULL`,
		j.Status, msPtr(j.StartedAt), j.OutputTail, boolToInt(j.OutputTruncated), j.ID)
	return err
}

// FinishActionJob writes the final state once; a finished job is immutable.
func (s *Store) FinishActionJob(j *ActionJob) error {
	_, err := s.db.Exec(`UPDATE action_jobs SET status = ?, error_code = ?, exit_code = ?, started_at = ?, finished_at = ?,
		output_tail = ?, output_truncated = ?, result_json = ?, host_recovered_at = ?, warnings = ?
		WHERE id = ? AND finished_at IS NULL`,
		j.Status, j.ErrorCode, j.ExitCode, msPtr(j.StartedAt), msPtr(j.FinishedAt),
		j.OutputTail, boolToInt(j.OutputTruncated), j.ResultJSON, msPtr(j.HostRecoveredAt), j.Warnings, j.ID)
	return err
}

// SetActionJobRecovered records a late reboot recovery without changing the job status.
func (s *Store) SetActionJobRecovered(id string, at time.Time) error {
	_, err := s.db.Exec(`UPDATE action_jobs SET host_recovered_at = ? WHERE id = ? AND host_recovered_at IS NULL`, at.UnixMilli(), id)
	return err
}

// FailInterruptedActionJobs marks queued/running jobs left over from a previous
// WebTerm process as failed (server_restarted). They are never re-run.
func (s *Store) FailInterruptedActionJobs(now time.Time) (int64, error) {
	res, err := s.db.Exec(`UPDATE action_jobs SET status = 'failed', error_code = 'server_restarted', finished_at = ?
		WHERE finished_at IS NULL AND status IN ('queued', 'running')`, now.UnixMilli())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

const actionJobCols = `id, user_id, token_id, token_name, host_public_id, host_name, endpoint_key, action, params_json, reason,
	idempotency_key, request_hash, client_ip, risk_level, status, error_code, exit_code, created_at, started_at, finished_at,
	output_tail, output_truncated, result_json, host_recovered_at, warnings`

func scanActionJob(sc interface{ Scan(...any) error }) (*ActionJob, error) {
	var j ActionJob
	var created int64
	var started, finished, recovered, exit sql.NullInt64
	var trunc int
	if err := sc.Scan(&j.ID, &j.UserID, &j.TokenID, &j.TokenName, &j.HostPublicID, &j.HostName, &j.EndpointKey, &j.Action,
		&j.ParamsJSON, &j.Reason, &j.IdempotencyKey, &j.RequestHash, &j.ClientIP, &j.RiskLevel, &j.Status, &j.ErrorCode, &exit,
		&created, &started, &finished, &j.OutputTail, &trunc, &j.ResultJSON, &recovered, &j.Warnings); err != nil {
		return nil, err
	}
	j.CreatedAt = msToTime(created)
	j.OutputTruncated = trunc != 0
	conv := func(v sql.NullInt64) *time.Time {
		if !v.Valid {
			return nil
		}
		t := msToTime(v.Int64)
		return &t
	}
	j.StartedAt, j.FinishedAt, j.HostRecoveredAt = conv(started), conv(finished), conv(recovered)
	if exit.Valid {
		e := int(exit.Int64)
		j.ExitCode = &e
	}
	return &j, nil
}

func (s *Store) GetActionJob(userID int64, id string) (*ActionJob, error) {
	j, err := scanActionJob(s.db.QueryRow(`SELECT `+actionJobCols+` FROM action_jobs WHERE id = ? AND user_id = ?`, id, userID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

func (s *Store) GetActionJobByIdempotency(tokenID int64, key string) (*ActionJob, error) {
	j, err := scanActionJob(s.db.QueryRow(`SELECT `+actionJobCols+` FROM action_jobs WHERE token_id = ? AND idempotency_key = ?`, tokenID, key))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return j, err
}

// ListActionJobs returns newest first; endpointKey "" = all hosts.
func (s *Store) ListActionJobs(userID int64, endpointKey string, limit int) ([]ActionJob, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	q := `SELECT ` + actionJobCols + ` FROM action_jobs WHERE user_id = ?`
	args := []any{userID}
	if endpointKey != "" {
		q += ` AND endpoint_key = ?`
		args = append(args, endpointKey)
	}
	q += ` ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ActionJob, 0)
	for rows.Next() {
		j, err := scanActionJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *j)
	}
	return out, rows.Err()
}

func (s *Store) GetRemediationSettingsJSON() (string, error) {
	var raw string
	err := s.db.QueryRow(`SELECT settings_json FROM remediation_settings WHERE id = 1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return raw, err
}

func (s *Store) SaveRemediationSettingsJSON(raw string) error {
	_, err := s.db.Exec(`INSERT INTO remediation_settings (id, settings_json, updated_at) VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET settings_json = excluded.settings_json, updated_at = excluded.updated_at`,
		raw, time.Now().UnixMilli())
	return err
}

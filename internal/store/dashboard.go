package store

import (
	"database/sql"
	"errors"
	"time"
)

// Optional mobile dashboard settings (single row, JSON). Only used when the
// dashboard is enabled (WEBTERM_DASHBOARD=true).

func (s *Store) migrateDashboard() error {
	_, err := s.db.Exec(`
CREATE TABLE IF NOT EXISTS dashboard_settings (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	settings_json TEXT NOT NULL DEFAULT '{}',
	updated_at INTEGER NOT NULL DEFAULT 0
);`)
	return err
}

func (s *Store) GetDashboardSettingsJSON() (string, error) {
	var raw string
	err := s.db.QueryRow(`SELECT settings_json FROM dashboard_settings WHERE id = 1`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return raw, err
}

func (s *Store) SaveDashboardSettingsJSON(raw string) error {
	_, err := s.db.Exec(`INSERT INTO dashboard_settings (id, settings_json, updated_at) VALUES (1, ?, ?)
		ON CONFLICT(id) DO UPDATE SET settings_json = excluded.settings_json, updated_at = excluded.updated_at`,
		raw, time.Now().UnixMilli())
	return err
}

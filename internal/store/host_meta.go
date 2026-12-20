package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
)

// HostMetadata is non-sensitive, structured context about a host that the
// automation API may return (ISSUES P2): role, cluster membership, internal
// address, shared storage and dependencies. Never put credentials here — it is
// returned by GET /api/v1/hosts (unlike notes).
type HostMetadata struct {
	Role            string   `json:"role"`              // e.g. db, web, panel, backup, proxy
	Cluster         string   `json:"cluster"`           // e.g. schoolweb
	InternalIP      string   `json:"internal_ip"`       // e.g. 10.0.0.84
	SharedStorageID string   `json:"shared_storage_id"` // hosts with the same value share storage (e.g. nfs-schoolweb)
	DependsOn       []string `json:"depends_on"`        // other host names / endpoint keys / UUIDs this host needs
}

const (
	maxTags         = 16
	maxTagLen       = 32
	maxMetaFieldLen = 128
	maxDependsOn    = 16
)

var tagRe = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_.:/=-]*$`)

func (h *Host) decodeMeta() {
	h.Tags = splitCSV(h.tagsRaw)
	h.Metadata = HostMetadata{}
	if strings.TrimSpace(h.metaRaw) != "" {
		_ = json.Unmarshal([]byte(h.metaRaw), &h.Metadata)
	}
	if h.Metadata.DependsOn == nil {
		h.Metadata.DependsOn = []string{}
	}
}

// NormalizeHostMeta validates and cleans tags + metadata.
func NormalizeHostMeta(tags []string, m HostMetadata) ([]string, HostMetadata, error) {
	clean := make([]string, 0, len(tags))
	seen := map[string]bool{}
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		if len([]rune(t)) > maxTagLen || !tagRe.MatchString(t) {
			return nil, m, fmt.Errorf("標籤 %q 格式不正確（最多 %d 字，可用文字、數字與 _ . : / = -，不可含逗號或空白）", t, maxTagLen)
		}
		if !seen[strings.ToLower(t)] {
			seen[strings.ToLower(t)] = true
			clean = append(clean, t)
		}
	}
	if len(clean) > maxTags {
		return nil, m, fmt.Errorf("標籤最多 %d 個", maxTags)
	}
	trim := func(name, v string) (string, error) {
		v = strings.TrimSpace(v)
		if len([]rune(v)) > maxMetaFieldLen || strings.ContainsAny(v, "\n\r\x00") {
			return "", fmt.Errorf("%s 長度超過 %d 字或含換行", name, maxMetaFieldLen)
		}
		return v, nil
	}
	var err error
	if m.Role, err = trim("role", m.Role); err != nil {
		return nil, m, err
	}
	if m.Cluster, err = trim("cluster", m.Cluster); err != nil {
		return nil, m, err
	}
	if m.SharedStorageID, err = trim("shared_storage_id", m.SharedStorageID); err != nil {
		return nil, m, err
	}
	if m.InternalIP, err = trim("internal_ip", m.InternalIP); err != nil {
		return nil, m, err
	}
	if m.InternalIP != "" && net.ParseIP(m.InternalIP) == nil {
		return nil, m, errors.New("internal_ip 不是有效的 IP 位址")
	}
	deps := make([]string, 0, len(m.DependsOn))
	for _, d := range m.DependsOn {
		d, err = trim("depends_on", d)
		if err != nil {
			return nil, m, err
		}
		if d != "" {
			deps = append(deps, d)
		}
	}
	if len(deps) > maxDependsOn {
		return nil, m, fmt.Errorf("depends_on 最多 %d 項", maxDependsOn)
	}
	m.DependsOn = deps
	return clean, m, nil
}

// UpdateHostMetadata replaces tags and metadata of one host (separate from
// UpdateHost so existing callers like backup import never wipe metadata).
func (s *Store) UpdateHostMetadata(userID, hostID int64, tags []string, m HostMetadata) (*Host, error) {
	tags, m, err := NormalizeHostMeta(tags, m)
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	res, err := s.db.Exec(`UPDATE hosts SET tags = ?, metadata_json = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND user_id = ?`,
		strings.Join(tags, ","), string(b), hostID, userID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetHost(userID, hostID)
}

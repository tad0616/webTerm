package api

// Dry-run for remediation actions (待修改清單第 3 項).
//
// POST /api/v1/hosts/{id}/actions with "dry_run": true runs every gate a real
// request would hit (kill switch, maintenance window, host_busy, per-token job
// rate) without consuming quota, plus a read-only preflight on the host
// (remediation.sh preflight mode). It never creates a job and never changes
// the host. The request is audited.

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"webterm/internal/store"
)

type dryRunBlock struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func preflightArgs(spec *actionSpec, vp validatedParams) []string {
	switch spec.Name {
	case "service-restart", "service-reload":
		return []string{spec.Name, vp.Unit}
	case "move-file":
		return []string{"move-file", vp.Src, vp.Dst}
	default:
		return []string{spec.Name}
	}
}

var preflightMessages = map[string]string{
	"service_not_found":    "主機上找不到此服務（systemd unit 或 /etc/init.d 腳本）",
	"reload_not_supported": "此服務不支援 reload，請改用 service-restart",
	"precheck_failed":      "設定檔檢查失敗（nginx -t / sshd -t），實際執行時會被拒絕",
	"src_not_found":        "來源檔不存在",
	"src_not_regular_file": "來源不是一般檔案（目錄或 symlink）",
	"dst_parent_missing":   "目的地的上層目錄不存在",
	"dst_exists":           "目的地已存在（不覆蓋）",
	"cross_filesystem":     "來源與目的地不在同一個檔案系統",
	"apt_locked":           "主機上有 apt / dpkg 正在執行",
	"packages_removed":     "模擬升級會移除套件；實際執行時 WebTerm 會以 packages_removed 標示失敗",
	"logrotate_missing":    "主機沒有 logrotate",
	"permission_denied":    "沒有 root 權限（不是 root，且 sudo -n 不可用）",
}

func (s *Server) actionDryRun(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken, host *store.Host,
	spec *actionSpec, vp validatedParams, risk string, settings RemediationSettings, normParams []byte, reason, clientIP string, start time.Time) {
	now := time.Now()
	blocked := []dryRunBlock{}

	if !settings.Enabled {
		blocked = append(blocked, dryRunBlock{Code: ErrCodeActionsDisabled, Message: "WebTerm 已停用所有 remediation actions（kill switch）"})
	}
	if risk == RiskL3 && !settings.InWindow(now) {
		d := map[string]any{"timezone": "Asia/Taipei", "next_window_start": nil, "next_window_end": nil}
		msg := "L3 高風險動作只能在維護窗口內執行；目前尚未設定任何維護窗口"
		if ns, ne := settings.NextWindow(now); ns != nil {
			d["next_window_start"] = ns.Format(time.RFC3339)
			msg = fmt.Sprintf("L3 高風險動作只能在維護窗口內執行；下一個窗口 %s（Asia/Taipei）", ns.Format("2006-01-02 15:04"))
			if ne != nil {
				d["next_window_end"] = ne.Format(time.RFC3339)
				msg += "～" + ne.Format("15:04")
			}
		}
		blocked = append(blocked, dryRunBlock{Code: ErrCodeOutsideMaintenanceWindow, Message: msg, Details: d})
	}
	m := s.remediation
	m.mu.Lock()
	busyJob, busy := m.busy[endpointKeyOf(host)]
	rl := m.createRL
	m.mu.Unlock()
	if spec.Write && busy {
		blocked = append(blocked, dryRunBlock{Code: ErrCodeHostBusy, Message: "此主機已有寫入 job 在排隊或執行中",
			Details: map[string]any{"running_job_id": busyJob, "scope": "host"}})
	}
	if pd := rl.Peek(tok.ID); !pd.Allowed {
		blocked = append(blocked, dryRunBlock{Code: ErrCodeRateLimited, Message: fmt.Sprintf("每個金鑰每分鐘最多建立 %d 個 action job", pd.Limit),
			Details: map[string]any{"quota": "action_jobs", "scope": "token", "retry_after_sec": pd.RetryAfter}})
	}

	// Read-only preflight on the host.
	ro := s.runPreflight(host, preflightArgs(spec, vp)...)
	p := parseProtocol(ro.Stdout)
	pf := map[string]any{"ok": false}
	switch {
	case ro.RR.DialErr != "":
		blocked = append(blocked, dryRunBlock{Code: ErrCodeHostUnreachable, Message: "無法連線主機做預檢：" + ro.RR.DialErr})
		pf["error"] = ro.RR.DialErr
	case ro.RR.TimedOut:
		blocked = append(blocked, dryRunBlock{Code: ErrCodeTimeout, Message: "主機預檢逾時"})
	default:
		results := map[string]any{}
		keys := make([]string, 0, len(p.Results))
		for k := range p.Results {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			v := p.one(k)
			switch v {
			case "true":
				results[k] = true
			case "false":
				results[k] = false
			default:
				if n, err := strconv.ParseInt(v, 10, 64); err == nil && k != "boot_id" {
					results[k] = n
				} else {
					results[k] = v
				}
			}
		}
		pf["results"] = results
		for _, k := range []string{"would_upgrade", "would_remove", "dpkg_audit"} {
			if v := p.Extra[k]; len(v) > 0 {
				pf[k] = v
			}
		}
		pf["errors"] = p.Errors
		if p.Errors == nil {
			pf["errors"] = []string{}
		}
		for _, code := range p.Errors {
			msg := preflightMessages[code]
			if msg == "" {
				msg = "主機預檢失敗：" + code
			}
			blocked = append(blocked, dryRunBlock{Code: code, Message: msg, Details: map[string]any{"source": "host_preflight"}})
		}
		pf["ok"] = len(p.Errors) == 0
		if len(p.Lines) > 0 {
			tail := p.Lines
			if len(tail) > 40 {
				tail = tail[len(tail)-40:]
			}
			pf["output"] = strings.Join(tail, "\n")
		}
	}

	would := len(blocked) == 0
	codes := make([]string, 0, len(blocked))
	for _, b := range blocked {
		codes = append(codes, b.Code)
	}
	s.store.AddAPIAuditLog(store.APIAuditLog{
		UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: clientIP, Method: r.Method, Endpoint: r.URL.Path,
		HostPublicID: host.PublicID, HostName: host.Name, Decision: "allowed",
		ActionSummary: truncateSummary(fmt.Sprintf("dry-run action %s params=%s reason=%q would_execute=%v blocked_by=%s",
			spec.Name, normParams, reason, would, strings.Join(codes, ","))),
		DurationMs: time.Since(start).Milliseconds(),
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"dry_run":       true,
		"job_created":   false,
		"action":        spec.Name,
		"params":        vp,
		"risk_level":    risk,
		"host":          map[string]any{"id": host.PublicID, "name": host.Name},
		"would_execute": would,
		"blocked_by":    blocked,
		"preflight":     pf,
		"note":          "dry-run：未建立 job，主機未做任何變更；實際執行時仍需 idempotency_key，且主機狀態可能已改變。",
		"checked_at":    now.Format(time.RFC3339),
	})
}

func (s *Server) runPreflight(host *store.Host, args ...string) remoteOut {
	cmd := FormatPOSIXArgv(append([]string{"sh", "-c", privWrap, "sh", "preflight"}, args...))
	return s.remoteScript(host, cmd, strings.ReplaceAll(remediationScript, "\r", ""), 90*time.Second)
}

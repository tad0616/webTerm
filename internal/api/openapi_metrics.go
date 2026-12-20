package api

import "webterm/internal/metrics"

const openAPIDescription = `Scoped, audited, readonly-first SSH inspection and metrics API for WebTerm.

Scopes: hosts:read, exec:readonly, exec:remediate (named remediation actions, see /api/v1/actions), metrics:read.
Readonly exec allowlist: see POST /api/v1/hosts/{id}/exec description or GET /api/v1/exec/allowlist.
Existing tokens can be granted metrics:read without rotating the secret
(WebTerm 安全設定 → API 金鑰 → 編輯權限, or PATCH /api/auth/tokens/{id} with a browser session).

Error format (all endpoints): {"error":{"code":"...","message":"...","details":{...}}}.
Every response carries X-Request-ID; exec/action/job bodies repeat it as request_id / job_id.

Error codes:
  401 unauthorized, token_expired
  403 forbidden_scope (token lacks the scope), host_not_in_scope, group_not_in_scope,
      command_not_allowed (not on the readonly allowlist), destructive_command_blocked (changes the host),
      sensitive_path_blocked, action_not_allowed, host_excluded, outside_maintenance_window
  400 invalid_request, invalid_params
  404 not_found, not_monitored, job_not_found
  409 job_already_running, host_busy (one write job per host; details.scope = host)
  422 idempotency_key_reused
  429 rate_limited        – per-minute quota used up (details.limit_type = rate)
  429 concurrency_limited – too many requests/jobs in flight at once (details.limit_type = concurrency);
                            retry when one finishes, not after a minute
  502 host_unreachable
  504 timeout (error.details.remote_process tells whether the remote command was killed)
  503 actions_disabled (remediation kill switch)
  500 internal_error
Action job error_code values: host_not_recovered, server_restarted, permission_denied, launch_failed, process_lost,
  action_failed, apt_locked, packages_removed, precheck_failed, service_not_found, not_active_after, timeout,
  host_unreachable, src_not_found, src_not_regular_file, dst_exists, dst_parent_missing, cross_filesystem.

Limits (also machine-readable in x-webterm-limits):
  scope   limit                                                         over the limit
  token   exec quota: 60 requests/min                                  429 rate_limited
          (/api/v1/ping, /hosts, /hosts/{id}/exec, /exec/allowlist, /jobs*, /actions, /hosts/{id}/actions, /hosts/{id}/jobs)
  token   exec quota: 2 HTTP requests in flight                        429 concurrency_limited
  token   metrics quota: 60 requests/min                               429 rate_limited
          (/api/v1/metrics*, /hosts/{id}/metrics*, /alerts)
  token   metrics quota: 10 HTTP requests in flight                    429 concurrency_limited
  token   async exec jobs: 4 running                                   429 concurrency_limited
  token   action jobs: 10 created per minute                           429 rate_limited
  host    write action jobs: 1 queued or running per host              409 host_busy
  global  write action jobs: 2 running across all hosts                not rejected – job waits in status queued
Quotas are independent sliding 60 s windows per token. Dry-run action requests count toward the exec quota only.
Every response carries X-RateLimit-Limit / X-RateLimit-Remaining / X-RateLimit-Reset (unix seconds).
429 responses add Retry-After (seconds) and error.details {quota, scope, limit_type: rate|concurrency,
limit_per_min, remaining, max_concurrent, retry_after_sec, reset_at}.

Metrics are collected server-side over SSH by a fixed, versioned read-only script (collector_version);
queries read WebTerm's database and never contact the hosts. Collection error codes:
ssh_timeout, ssh_auth_failed, ssh_unreachable, parse_error, collector_error, pending (not collected yet).
Timestamps are RFC 3339 in the WebTerm server's local time zone.`

func schemaRef(name string) map[string]string {
	return map[string]string{"$ref": "#/components/schemas/" + name}
}

func numOrNull(desc string) map[string]any {
	return map[string]any{"type": "number", "nullable": true, "description": desc}
}

func intOrNull(desc string) map[string]any {
	return map[string]any{"type": "integer", "format": "int64", "nullable": true, "description": desc}
}

// openAPILimits is the machine-readable form of the limits table in the description.
func openAPILimits() []map[string]any {
	return []map[string]any{
		{"scope": "token", "quota": "exec", "limit_type": "rate", "limit": v1RateLimitPerMin, "per": "minute", "error": ErrCodeRateLimited, "status": 429},
		{"scope": "token", "quota": "exec", "limit_type": "concurrency", "limit": v1MaxConcurrent, "error": ErrCodeConcurrencyLimited, "status": 429},
		{"scope": "token", "quota": "metrics", "limit_type": "rate", "limit": v1MetricsRateLimitPerMin, "per": "minute", "error": ErrCodeRateLimited, "status": 429},
		{"scope": "token", "quota": "metrics", "limit_type": "concurrency", "limit": v1MetricsMaxConcurrent, "error": ErrCodeConcurrencyLimited, "status": 429},
		{"scope": "token", "quota": "async_jobs", "limit_type": "concurrency", "limit": maxAsyncJobsPerToken, "error": ErrCodeConcurrencyLimited, "status": 429},
		{"scope": "token", "quota": "action_jobs", "limit_type": "rate", "limit": 10, "per": "minute", "error": ErrCodeRateLimited, "status": 429, "configurable": true},
		{"scope": "host", "quota": "write_action_jobs", "limit_type": "concurrency", "limit": 1, "error": ErrCodeHostBusy, "status": 409},
		{"scope": "global", "quota": "write_action_jobs", "limit_type": "concurrency", "limit": 2, "error": nil, "status": nil, "note": "excess jobs wait in status queued", "configurable": true},
	}
}

func addMetricsOpenAPI(spec map[string]any) {
	spec["x-webterm-limits"] = openAPILimits()
	comps := spec["components"].(map[string]any)
	schemas := comps["schemas"].(map[string]any)

	errResp := func(desc string) map[string]any {
		return map[string]any{
			"description": desc,
			"content":     map[string]any{"application/json": map[string]any{"schema": schemaRef("ErrorResponse")}},
		}
	}
	comps["responses"] = map[string]any{
		"RateLimited": map[string]any{
			"description": "rate_limited (per-minute quota used up) or concurrency_limited (too many requests/jobs in flight). Retry after Retry-After seconds; see error.details.limit_type and error.details.scope.",
			"headers": map[string]any{
				"Retry-After":           map[string]any{"schema": map[string]string{"type": "integer"}},
				"X-RateLimit-Limit":     map[string]any{"schema": map[string]string{"type": "integer"}},
				"X-RateLimit-Remaining": map[string]any{"schema": map[string]string{"type": "integer"}},
				"X-RateLimit-Reset":     map[string]any{"schema": map[string]string{"type": "integer"}, "description": "unix seconds"},
			},
			"content": map[string]any{"application/json": map[string]any{"schema": schemaRef("ErrorResponse")}},
		},
	}
	// Extend ErrorResponse with optional details.
	if er, ok := schemas["ErrorResponse"].(map[string]any); ok {
		if props, ok := er["properties"].(map[string]any); ok {
			if e, ok := props["error"].(map[string]any); ok {
				if ep, ok := e["properties"].(map[string]any); ok {
					ep["details"] = map[string]any{"type": "object", "nullable": true, "additionalProperties": true}
				}
			}
		}
	}

	schemas["Disk"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"mount": map[string]string{"type": "string"}, "fstype": map[string]string{"type": "string"},
			"total_bytes": map[string]string{"type": "integer"}, "used_bytes": map[string]string{"type": "integer"},
			"pct": numOrNull("used / (used + available) × 100, same basis as df Capacity"),
		},
	}
	schemas["TopProcess"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"pid":       map[string]string{"type": "integer"},
			"comm":      map[string]any{"type": "string", "description": "program name only (no cmdline)"},
			"cpu_pct":   map[string]any{"type": "number", "description": "% of one core since previous round (top-style; can exceed 100)"},
			"rss_bytes": map[string]string{"type": "integer"},
		},
	}
	svcEnum := map[string]any{"type": "string", "enum": []string{"active", "inactive", "failed", "not_installed", "unknown"}}
	schemas["Metrics"] = map[string]any{
		"type":        "object",
		"description": "Tier 1 metrics. Unknown values are null (never 0). Percentages are 0–100. Tier 2 fields are reserved and null.",
		"properties": map[string]any{
			"hostname":   map[string]any{"type": "string", "nullable": true},
			"uptime_sec": intOrNull("seconds since boot"), "cpu_count": intOrNull("logical cores"),
			"load1": numOrNull(""), "load5": numOrNull(""), "load15": numOrNull(""),
			"load_per_core":       numOrNull("load1 / cpu_count"),
			"cpu_pct":             numOrNull("CPU busy % between the last two rounds (null on first round)"),
			"iowait_pct":          numOrNull("iowait % between the last two rounds"),
			"psi_cpu_some_pct":    numOrNull("/proc/pressure/cpu some avg10"),
			"psi_io_some_pct":     numOrNull("/proc/pressure/io some avg10"),
			"psi_memory_some_pct": numOrNull("/proc/pressure/memory some avg10"),
			"mem_total_bytes":     intOrNull(""), "mem_used_bytes": intOrNull("MemTotal − MemAvailable"),
			"mem_available_bytes": intOrNull(""), "swap_total_bytes": intOrNull(""), "swap_used_bytes": intOrNull(""),
			"disks": map[string]any{"type": "array", "nullable": true, "items": schemaRef("Disk"),
				"description": "Real and network filesystems incl. NFS; excludes tmpfs, devtmpfs, overlay, squashfs, proc/sys/cgroup pseudo filesystems, autofs, fuse.lxcfs, iso9660, /snap mounts"},
			"disk_max_pct":       numOrNull("max pct over disks"),
			"net_iface":          map[string]any{"type": "string", "nullable": true, "description": "default-route interface"},
			"net_rx_bytes_total": intOrNull("cumulative counter of net_iface"), "net_tx_bytes_total": intOrNull("cumulative counter of net_iface"),
			"tcp_established": intOrNull("IPv4+IPv6 ESTABLISHED sockets"),
			"failed_units":    map[string]any{"type": "array", "nullable": true, "items": map[string]string{"type": "string"}},
			"services": map[string]any{"type": "object", "properties": map[string]any{
				"nginx": svcEnum, "php_fpm": svcEnum, "mysql": svcEnum, "redis": svcEnum, "docker": svcEnum}},
			"php_fpm_versions": map[string]any{"type": "array", "nullable": true, "items": map[string]any{"type": "object", "properties": map[string]any{
				"version": map[string]string{"type": "string"}, "unit": map[string]string{"type": "string"}, "state": svcEnum}}},
			"reboot_required":          map[string]any{"type": "boolean", "nullable": true},
			"top_processes":            map[string]any{"type": "array", "nullable": true, "items": schemaRef("TopProcess")},
			"nginx_active_connections": intOrNull("Tier 2 (reserved)"), "nginx_requests_total": intOrNull("Tier 2 (reserved)"),
			"php_fpm_active": intOrNull("Tier 2 (reserved)"), "php_fpm_idle": intOrNull("Tier 2 (reserved)"), "php_fpm_queue": intOrNull("Tier 2 (reserved)"),
			"mysql_threads_connected": intOrNull("Tier 2 (reserved)"), "mysql_threads_running": intOrNull("Tier 2 (reserved)"),
			"mysql_slow_queries_total": intOrNull("Tier 2 (reserved)"), "redis_used_memory_bytes": intOrNull("Tier 2 (reserved)"),
			"redis_evicted_keys_total": intOrNull("Tier 2 (reserved)"), "apt_upgradable": intOrNull("Tier 2 (reserved)"),
			"apt_security": intOrNull("Tier 2 (reserved)"), "cert_days_left_min": intOrNull("Tier 2 (reserved)"),
		},
	}
	schemas["MetricsHost"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"host_id":              map[string]any{"type": "string", "format": "uuid", "description": "canonical WebTerm host item used for collection"},
			"host_ids":             map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "description": "all WebTerm items sharing this endpoint"},
			"endpoint_key":         map[string]string{"type": "string"},
			"name":                 map[string]string{"type": "string"},
			"display_name":         map[string]any{"type": "string", "description": "name without leading IP- prefix"},
			"address":              map[string]string{"type": "string"},
			"groups":               map[string]any{"type": "array", "items": map[string]string{"type": "string"}},
			"interval_sec":         map[string]string{"type": "integer"},
			"collected_at":         map[string]any{"type": "string", "format": "date-time", "nullable": true, "description": "last collection attempt"},
			"metrics_collected_at": map[string]any{"type": "string", "format": "date-time", "nullable": true, "description": "time of the metrics object (last success)"},
			"age_sec":              intOrNull("seconds since collected_at"),
			"stale":                map[string]any{"type": "boolean", "description": "age_sec > 3 × interval_sec, or last attempt failed, or never collected"},
			"ok":                   map[string]string{"type": "boolean"},
			"error_code":           map[string]any{"type": "string", "nullable": true, "enum": []any{"ssh_timeout", "ssh_auth_failed", "ssh_unreachable", "parse_error", "collector_error", "pending", nil}},
			"error":                map[string]any{"type": "string", "nullable": true},
			"duration_ms":          map[string]string{"type": "integer"},
			"consecutive_failures": map[string]string{"type": "integer"},
			"in_backoff":           map[string]any{"type": "boolean", "description": "after 3 consecutive failures the host is retried every 5 minutes"},
			"next_attempt_at":      map[string]any{"type": "string", "format": "date-time"},
			"collector_version":    map[string]any{"type": "string", "nullable": true},
			"metrics":              map[string]any{"allOf": []any{schemaRef("Metrics")}, "nullable": true, "description": "last successful metrics, or null"},
		},
	}
	schemas["Alert"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id": map[string]string{"type": "integer"}, "host_id": map[string]string{"type": "string"},
			"endpoint_key": map[string]string{"type": "string"}, "name": map[string]string{"type": "string"},
			"severity": map[string]any{"type": "string", "enum": []string{"warning", "critical"}},
			"rule": map[string]any{"type": "string", "enum": []string{
				metrics.RuleLoadWarn, metrics.RuleLoadCrit, metrics.RuleIowaitWarn, metrics.RuleIowaitCrit,
				metrics.RulePSIIOWarn, metrics.RuleDiskWarn, metrics.RuleDiskCrit, metrics.RuleFailedUnits,
				metrics.RuleSwapRising, metrics.RuleServiceFailed, metrics.RuleHostUnreachable}},
			"message":      map[string]any{"type": "string", "description": "繁體中文一句話：哪台、什麼指標、目前值、持續多久"},
			"hint":         map[string]any{"type": "string", "description": "初步處理建議"},
			"value":        map[string]any{"type": "number", "description": "current (firing) or last value"},
			"peak_value":   map[string]string{"type": "number"},
			"threshold":    map[string]string{"type": "number"},
			"detail":       map[string]any{"type": "string", "description": "e.g. mount point, failed unit names, load/cores"},
			"started_at":   map[string]any{"type": "string", "format": "date-time"},
			"resolved_at":  map[string]any{"type": "string", "format": "date-time", "nullable": true},
			"duration_sec": map[string]string{"type": "integer"},
			"state":        map[string]any{"type": "string", "enum": []string{"firing", "resolved"}},
			"updated_at":   map[string]any{"type": "string", "format": "date-time", "description": "last state change (firing→ or →resolved)"},
			"context":      map[string]any{"type": "object", "nullable": true, "description": "snapshot at firing time: load, cpu, iowait, PSI, top_processes, services"},
		},
	}

	paths := spec["paths"].(map[string]any)
	idParam := map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string", "format": "uuid"},
		"description": "hosts API UUID; any item sharing the endpoint returns the same data"}
	common := func(okDesc string, okSchema any) map[string]any {
		return map[string]any{
			"200": map[string]any{"description": okDesc, "content": map[string]any{"application/json": map[string]any{"schema": okSchema}}},
			"400": errResp("invalid_request"),
			"401": errResp("unauthorized / token_expired"),
			"403": errResp("forbidden_scope (needs metrics:read) / host_not_in_scope / group_not_in_scope"),
			"429": map[string]any{"$ref": "#/components/responses/RateLimited"},
		}
	}
	paths["/api/v1/metrics"] = map[string]any{
		"get": map[string]any{
			"summary": "Latest metrics of every monitored host in scope (one entry per endpoint)", "operationId": "listMetrics",
			"description": "Requires metrics:read. A ?group outside the token's allowed groups returns 403 group_not_in_scope. Hosts whose collection failed are still listed with ok=false and error_code; metrics holds the last successful values.",
			"parameters":  []map[string]any{{"name": "group", "in": "query", "schema": map[string]string{"type": "string"}, "description": "group prefix filter, e.g. tn or tn/集中式"}},
			"responses": common("Latest metrics", map[string]any{"type": "object", "properties": map[string]any{
				"generated_at": map[string]string{"type": "string"}, "group": map[string]string{"type": "string"},
				"collector_enabled": map[string]string{"type": "boolean"}, "collector_version": map[string]string{"type": "string"},
				"count": map[string]string{"type": "integer"}, "stale_count": map[string]string{"type": "integer"}, "failed_count": map[string]string{"type": "integer"},
				"hosts": map[string]any{"type": "array", "items": schemaRef("MetricsHost")}}}),
		},
	}
	single := common("Latest metrics of one endpoint", schemaRef("MetricsHost"))
	single["404"] = errResp("not_monitored (host not in a monitored group, or excluded)")
	paths["/api/v1/hosts/{id}/metrics"] = map[string]any{
		"get": map[string]any{"summary": "Latest metrics of one host", "operationId": "getHostMetrics",
			"parameters": []map[string]any{idParam}, "responses": single},
	}
	hist := common("Time series", map[string]any{"type": "object", "properties": map[string]any{
		"host_id": map[string]string{"type": "string"}, "endpoint_key": map[string]string{"type": "string"},
		"range": map[string]string{"type": "string"}, "step_sec": map[string]string{"type": "integer"},
		"source": map[string]any{"type": "string", "enum": []string{"raw", "rollup_5m"}},
		"points": map[string]any{"type": "array", "items": map[string]any{"type": "object",
			"description": "t (bucket start), samples, ok_samples, every numeric Tier 1 field averaged over the bucket, load_per_core_max, iowait_pct_max, mem_used_pct, swap_used_pct, disk_max_pct, net_*_bytes_total (bucket max), net_*_bytes_per_sec (rate vs previous bucket). Empty buckets are omitted."}}}})
	hist["404"] = errResp("not_monitored")
	paths["/api/v1/hosts/{id}/metrics/history"] = map[string]any{
		"get": map[string]any{"summary": "Downsampled metrics history", "operationId": "getHostMetricsHistory",
			"parameters": []map[string]any{idParam,
				{"name": "range", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"1h", "6h", "24h", "7d", "30d"}, "default": "1h"},
					"description": "30d reads the 5-minute rollups (raw data is kept 7 days)"},
				{"name": "step", "in": "query", "schema": map[string]any{"type": "string", "default": "auto"},
					"description": "auto (1h→30s, 6h→2m, 24h→5m, 7d→1h, 30d→6h) or a duration like 60s, 5m, 1h; minimum 30s (5m for 30d); at most 2000 points"}},
			"responses": hist},
	}
	paths["/api/v1/alerts"] = map[string]any{
		"get": map[string]any{"summary": "Alert events, newest state change first", "operationId": "listAlerts",
			"description": "Poll with since=<next_since of the previous response> to receive only events that fired or resolved afterwards. WebTerm does not send notifications itself.",
			"parameters": []map[string]any{
				{"name": "since", "in": "query", "schema": map[string]any{"type": "string", "format": "date-time"}, "description": "return events whose updated_at is after this time"},
				{"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "default": 100, "maximum": 500}},
				{"name": "state", "in": "query", "schema": map[string]any{"type": "string", "enum": []string{"firing", "resolved"}}},
			},
			"responses": common("Alerts", map[string]any{"type": "object", "properties": map[string]any{
				"generated_at": map[string]string{"type": "string"}, "count": map[string]string{"type": "integer"},
				"firing_count": map[string]string{"type": "integer"}, "has_more": map[string]string{"type": "boolean"},
				"next_since": map[string]any{"type": "string", "nullable": true, "description": "cursor for the next poll"},
				"alerts":     map[string]any{"type": "array", "items": schemaRef("Alert")}}})},
	}
	paths["/api/v1/metrics/health"] = map[string]any{
		"get": map[string]any{"summary": "Collector health: is missing data a host problem or a collector problem?", "operationId": "metricsHealth",
			"responses": common("Collector health", map[string]any{"type": "object", "properties": map[string]any{
				"status":    map[string]any{"type": "string", "enum": []string{"ok", "degraded", "down", "disabled"}},
				"diagnosis": map[string]string{"type": "string"},
				"collector": map[string]any{"type": "object", "description": "running, last_tick_at, last_success_at, in_flight, queue_backlog, open_ssh_connections, rounds_total/failed …"},
				"hosts":     map[string]any{"type": "array", "items": map[string]string{"type": "object"}},
			}})},
	}
}

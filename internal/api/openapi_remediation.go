package api

import (
	"fmt"
	"strings"
)

// addRemediationOpenAPI documents §3 endpoints, the action catalog and the §7 error codes.
func addRemediationOpenAPI(spec map[string]any) {
	comps := spec["components"].(map[string]any)
	schemas := comps["schemas"].(map[string]any)
	paths := spec["paths"].(map[string]any)

	errResp := func(desc string) map[string]any {
		return map[string]any{"description": desc,
			"content": map[string]any{"application/json": map[string]any{"schema": schemaRef("ErrorResponse")}}}
	}
	ok := func(desc string, schema any) map[string]any {
		return map[string]any{"description": desc,
			"headers": map[string]any{"X-Request-ID": map[string]any{"schema": map[string]string{"type": "string"}}},
			"content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	}
	idParam := map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}
	str := map[string]string{"type": "string"}
	nstr := map[string]any{"type": "string", "nullable": true}

	schemas["ActionJob"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"job_id": str, "kind": map[string]any{"type": "string", "enum": []string{"action"}},
			"action": str, "params": map[string]string{"type": "object"}, "reason": str,
			"host_id": str, "host_name": str, "endpoint_key": str,
			"risk_level": map[string]any{"type": "string", "enum": []string{RiskL1, RiskL2, RiskL3}},
			"status":     map[string]any{"type": "string", "enum": []string{ActQueued, ActRunning, ActSucceeded, ActFailed, ActTimedOut, ActRejected}},
			"done":       map[string]string{"type": "boolean"},
			"error_code": nstr, "exit_code": map[string]any{"type": "integer", "nullable": true},
			"created_at": str, "started_at": nstr, "finished_at": nstr,
			"output_tail":       map[string]any{"type": "string", "description": "last 8 KB of output"},
			"output_truncated":  map[string]string{"type": "boolean"},
			"host_recovered_at": map[string]any{"type": "string", "nullable": true, "description": "reboot: SSH reachable again with a new boot_id (may be filled in after a host_not_recovered failure)"},
			"warnings":          map[string]any{"type": "array", "items": str},
			"idempotency_key":   str, "token_name": str, "client_ip": str,
			"replayed":        map[string]any{"type": "boolean", "description": "true when an existing job was returned for the same idempotency_key"},
			"actions_version": str,
			"result": map[string]any{"type": "object", "nullable": true, "description": strings.Join([]string{
				"apt-upgrade: {upgraded, newly_installed, removed, not_upgraded, reboot_required, kernel_running, kernels_installed[]} (removed≠0 adds warning + error_code packages_removed)",
				"apt-update: {errors, warnings, reboot_required, kernel_running, kernels_installed[]}",
				"apt timeout: {remote_process, dpkg_audit[], dpkg_audit_clean, apt_processes[], note} — WebTerm never kills apt/dpkg",
				"reboot: {reboot_issued_at, host_recovered_at, downtime_sec, kernel_running, kernel_before, delay_sec}",
				"service-restart / service-reload: {unit, manager, active_after, sub_state}",
				"move-file: {src, dst, moved}",
				"logrotate-debug: {error_count, errors[]}",
			}, "; ")},
		},
	}

	schemas["ActionDryRun"] = map[string]any{
		"type":        "object",
		"description": "dry_run=true response: no job is created and the host is not changed.",
		"properties": map[string]any{
			"dry_run": map[string]string{"type": "boolean"}, "job_created": map[string]string{"type": "boolean"},
			"action": str, "params": map[string]string{"type": "object"},
			"risk_level":    map[string]any{"type": "string", "enum": []string{RiskL1, RiskL2, RiskL3}},
			"host":          map[string]any{"type": "object", "properties": map[string]any{"id": str, "name": str}},
			"would_execute": map[string]any{"type": "boolean", "description": "true when no gate and no host precheck would stop a real request right now"},
			"blocked_by": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{
				"code":    map[string]any{"type": "string", "description": "actions_disabled, outside_maintenance_window, host_busy, rate_limited, host_unreachable, timeout, or a host precheck code (service_not_found, precheck_failed, reload_not_supported, src_not_found, src_not_regular_file, dst_parent_missing, dst_exists, cross_filesystem, apt_locked, packages_removed, permission_denied)"},
				"message": str, "details": map[string]string{"type": "object"}}}},
			"preflight": map[string]any{"type": "object", "description": strings.Join([]string{
				"read-only checks run on the host: {ok, results{}, errors[], output}",
				"service-*: unit, manager, active_now, sub_state, can_reload, config_test (nginx -t / sshd -t)",
				"move-file: src, dst, src_bytes, would_move (same prechecks as the real move, no mv)",
				"apt-upgrade: apt_processes, var_free_kb, dpkg_audit_clean, simulate_summary (apt-get -s upgrade), would_upgrade[], would_remove[]",
				"apt-update: apt_processes, var_free_kb",
				"reboot: boot_id, kernel_running, uptime_sec, logged_in_users, reboot_required, apt_processes",
			}, "; ")},
			"note": str, "checked_at": str,
		},
	}

	var lines []string
	for _, a := range actionSpecs {
		var ps []string
		for _, p := range a.Params {
			d := p.Name + ":" + p.Type
			if len(p.Enum) > 0 {
				d += "{" + strings.Join(p.Enum, "|") + "}"
			}
			if p.Min != nil && p.Max != nil {
				d += fmt.Sprintf("[%d..%d]", *p.Min, *p.Max)
			}
			ps = append(ps, d)
		}
		lines = append(lines, fmt.Sprintf("- %s (%s, %s, timeout %ds) params{%s}: %s", a.Name, a.RiskLevel, a.Kind, a.TimeoutSec, strings.Join(ps, ", "), a.Description))
	}
	desc := "Actions version " + ActionsVersion + ". Requires scope exec:remediate; the host must be inside the token's groups and not on the exclusion list (shared with metrics).\n\n" +
		strings.Join(lines, "\n") +
		"\n\nRisk: L1 apt-update, logrotate-debug, service-reload, move-file; L2 apt-upgrade, service-restart; L3 reboot and service-restart of ssh/mysql/docker. " +
		"L3 runs only inside a maintenance window (Asia/Taipei, configured in the WebTerm UI); outside → 403 outside_maintenance_window with error.details.next_window_start/next_window_end.\n" +
		"reason and idempotency_key are required; the same key returns the same job (replayed=true) and never runs twice; the same key with different host/action/params → 422 idempotency_key_reused.\n" +
		"One write job per endpoint (409 host_busy), at most 2 write jobs running globally (others stay queued), at most 10 jobs created per token per minute (429 rate_limited + Retry-After).\n" +
		"Kill switch off → 503 actions_disabled (readonly exec and metrics unaffected). Jobs running when WebTerm restarts are marked failed/server_restarted and are not re-run.\n" +
		"dry_run=true: same validation (reason, params, host scope, exclusion), then reports every gate that would stop the request (kill switch, maintenance window, host_busy, job rate) " +
		"plus a read-only host preflight, without creating a job, consuming the job rate or changing the host; idempotency_key is not needed and the kill switch does not block it. Always 200 + ActionDryRun; audited as \"dry-run action …\".\n" +
		"Nothing deletes files, packages, containers or accounts. apt runs detached on the host (/var/lib/webterm-actions/<job_id>.log) so timeouts or disconnects never kill dpkg half-way."

	paths["/api/v1/hosts/{id}/actions"] = map[string]any{"post": map[string]any{
		"summary": "Create a named remediation action job", "operationId": "createActionJob", "description": desc,
		"parameters": []map[string]any{idParam,
			{"name": "wait_sec", "in": "query", "schema": map[string]any{"type": "integer", "minimum": 0, "maximum": 60},
				"description": "wait up to N seconds for the job to finish; 200 if finished, otherwise 202"}},
		"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
			"type": "object", "required": []string{"action", "reason"},
			"properties": map[string]any{
				"action":          map[string]any{"type": "string", "enum": actionNames()},
				"params":          map[string]any{"type": "object", "description": "see GET /api/v1/actions"},
				"idempotency_key": map[string]any{"type": "string", "maxLength": 128, "description": "required unless dry_run=true"},
				"dry_run":         map[string]any{"type": "boolean", "default": false, "description": "validate + read-only host preflight; no job, no change (response ActionDryRun)"},
				"reason":          map[string]any{"type": "string", "maxLength": 500, "description": "作業緣由，寫入 audit"},
			}}}}},
		"responses": map[string]any{
			"200": ok("Job finished within wait_sec, idempotent replay, or dry_run result", map[string]any{"oneOf": []any{schemaRef("ActionJob"), schemaRef("ActionDryRun")}}),
			"202": ok("Job queued/running", schemaRef("ActionJob")),
			"400": errResp("invalid_params"),
			"403": errResp("forbidden_scope / host_not_in_scope / host_excluded / action_not_allowed / outside_maintenance_window (details.next_window_start)"),
			"409": errResp("host_busy (details.running_job_id)"),
			"422": errResp("idempotency_key_reused"),
			"429": map[string]any{"$ref": "#/components/responses/RateLimited"},
			"503": errResp("actions_disabled"),
		},
	}}
	paths["/api/v1/actions"] = map[string]any{"get": map[string]any{
		"summary": "Action catalog: parameter schemas, service enum, risk levels, limits, maintenance windows, actions_version", "operationId": "listActions",
		"responses": map[string]any{"200": map[string]string{"description": "Catalog"}}}}
	paths["/api/v1/jobs/{id}"] = map[string]any{"get": map[string]any{
		"summary": "Job status: action jobs (act_…, ActionJob) or async exec jobs (job_…, Job)", "operationId": "getJob",
		"parameters": []map[string]any{idParam},
		"responses": map[string]any{
			"200": ok("Job", map[string]any{"oneOf": []any{schemaRef("ActionJob"), schemaRef("Job")}}),
			"404": errResp("job_not_found")}}}
	paths["/api/v1/hosts/{id}/jobs"] = map[string]any{"get": map[string]any{
		"summary": "Recent action jobs of a host (all items sharing its endpoint), newest first", "operationId": "listHostJobs",
		"parameters": []map[string]any{idParam, {"name": "limit", "in": "query", "schema": map[string]any{"type": "integer", "default": 20, "maximum": 200}}},
		"responses":  map[string]any{"200": map[string]string{"description": "Jobs (output_tail omitted)"}}}}
}

func actionNames() []string {
	out := make([]string, 0, len(actionSpecs))
	for _, a := range actionSpecs {
		out = append(out, a.Name)
	}
	return out
}

package api

import (
	"fmt"
	"strings"
)

// addExecOpenAPI documents exec (sync/async), the allowlist, jobs and
// remediation actions (ISSUES P2: OpenAPI did not document allowlist, error
// codes, rate limits, timeout and truncation).
func addExecOpenAPI(spec map[string]any) {
	comps := spec["components"].(map[string]any)
	schemas := comps["schemas"].(map[string]any)
	paths := spec["paths"].(map[string]any)

	errResp := func(desc string) map[string]any {
		return map[string]any{"description": desc,
			"content": map[string]any{"application/json": map[string]any{"schema": schemaRef("ErrorResponse")}}}
	}
	jsonResp := func(desc string, schema any) map[string]any {
		return map[string]any{"description": desc,
			"headers": map[string]any{"X-Request-ID": map[string]any{"schema": map[string]string{"type": "string"}}},
			"content": map[string]any{"application/json": map[string]any{"schema": schema}}}
	}
	idParam := map[string]any{"name": "id", "in": "path", "required": true, "schema": map[string]string{"type": "string"}}

	var cmdLines []string
	for _, e := range allowlistDoc {
		line := fmt.Sprintf("- %s: %s", e.Command, e.Allowed)
		if e.Notes != "" {
			line += "（" + e.Notes + "）"
		}
		cmdLines = append(cmdLines, line)
	}
	allowlistMarkdown := fmt.Sprintf("Allowlist version %s (machine-readable: GET /api/v1/exec/allowlist).\n\nRules:\n- %s\n\nCommands:\n%s",
		AllowlistVersion, strings.Join(allowlistRules, "\n- "), strings.Join(cmdLines, "\n"))

	schemas["ExecResult"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"request_id": map[string]string{"type": "string"}, "host_id": map[string]string{"type": "string"},
			"argv":      map[string]any{"type": "array", "items": map[string]string{"type": "string"}},
			"exit_code": map[string]string{"type": "integer"}, "stdout": map[string]string{"type": "string"},
			"stderr": map[string]string{"type": "string"}, "duration_ms": map[string]string{"type": "integer"},
			"timeout_sec":       map[string]string{"type": "integer"},
			"truncated":         map[string]any{"type": "boolean", "description": "stdout or stderr exceeded 64 KB and was cut"},
			"remote_process":    map[string]any{"type": "string", "enum": []string{RemoteExited, RemoteTerminated, RemoteStillRunning, RemoteUnknown, RemoteNotStarted}},
			"allowlist_version": map[string]string{"type": "string"},
		},
	}
	schemas["Job"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"job_id": map[string]string{"type": "string"}, "request_id": map[string]string{"type": "string"},
			"host_id": map[string]string{"type": "string"}, "argv": map[string]any{"type": "array", "items": map[string]string{"type": "string"}},
			"status":         map[string]any{"type": "string", "enum": []string{JobRunning, JobSucceeded, JobFailed, JobTimedOut, JobCanceled, JobError}},
			"done":           map[string]string{"type": "boolean"},
			"exit_code":      map[string]any{"type": "integer", "nullable": true},
			"timeout_sec":    map[string]string{"type": "integer"},
			"remote_process": map[string]any{"type": "string", "enum": []string{RemoteRunning, RemoteExited, RemoteTerminated, RemoteStillRunning, RemoteUnknown, RemoteNotStarted}},
			"stdout":         map[string]string{"type": "string"}, "stderr": map[string]string{"type": "string"},
			"truncated":  map[string]string{"type": "boolean"},
			"status_url": map[string]string{"type": "string"}, "output_url": map[string]string{"type": "string"}, "cancel_url": map[string]string{"type": "string"},
		},
	}
	paths["/api/v1/hosts/{id}/exec"] = map[string]any{
		"post": map[string]any{
			"summary":     "Execute an allowlisted readonly diagnostic argv (sync, or async job)",
			"operationId": "execReadonly",
			"description": allowlistMarkdown + "\n\nSync: timeout_sec default 30, max 120; on timeout WebTerm kills the remote process group and reports remote_process in the 504 body.\n" +
				"Async: set async=true (timeout_sec default 300, max 600) → 202 with a Job; poll GET /api/v1/jobs/{job_id}. The same argv already running on the same host returns 409 job_already_running with its job_id. Max 4 running async jobs per token.",
			"parameters": []map[string]any{idParam},
			"requestBody": map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
				"type": "object", "required": []string{"argv"},
				"properties": map[string]any{
					"argv":        map[string]any{"type": "array", "items": map[string]string{"type": "string"}, "maxItems": 32},
					"timeout_sec": map[string]any{"type": "integer"},
					"async":       map[string]any{"type": "boolean", "default": false},
				}}}}},
			"responses": map[string]any{
				"200": jsonResp("Sync result", schemaRef("ExecResult")),
				"202": jsonResp("Async job accepted", schemaRef("Job")),
				"400": errResp("invalid_request"),
				"403": errResp("forbidden_scope / host_not_in_scope / command_not_allowed / destructive_command_blocked / sensitive_path_blocked"),
				"409": errResp("job_already_running (details.job_id)"),
				"429": map[string]any{"$ref": "#/components/responses/RateLimited"},
				"502": errResp("host_unreachable (details.request_id)"),
				"504": errResp("timeout (details: request_id, remote_process, stdout_partial, stderr_partial)"),
			},
		},
	}
	paths["/api/v1/exec/allowlist"] = map[string]any{"get": map[string]any{
		"summary": "Machine-readable readonly allowlist with version, rules, limits, examples and changelog", "operationId": "execAllowlist",
		"responses": map[string]any{"200": map[string]string{"description": "Allowlist"}}}}
	paths["/api/v1/jobs"] = map[string]any{"get": map[string]any{
		"summary": "List async jobs (kept 1 hour after finishing; lost on WebTerm restart)", "operationId": "listJobs",
		"parameters": []map[string]any{{"name": "status", "in": "query", "schema": map[string]string{"type": "string"}}},
		"responses":  map[string]any{"200": map[string]string{"description": "Jobs"}}}}
	paths["/api/v1/jobs/{id}"] = map[string]any{"get": map[string]any{
		"summary": "Job status with output so far", "operationId": "getJob", "parameters": []map[string]any{idParam},
		"responses": map[string]any{"200": jsonResp("Job", schemaRef("Job")), "404": errResp("job_not_found")}}}
	paths["/api/v1/jobs/{id}/output"] = map[string]any{"get": map[string]any{
		"summary": "Incremental output: pass the next_*_offset values from the previous call", "operationId": "getJobOutput",
		"parameters": []map[string]any{idParam,
			{"name": "stdout_offset", "in": "query", "schema": map[string]string{"type": "integer"}},
			{"name": "stderr_offset", "in": "query", "schema": map[string]string{"type": "integer"}}},
		"responses": map[string]any{"200": map[string]string{"description": "stdout/stderr chunks, next offsets, status, done"}, "404": errResp("job_not_found")}}}
	paths["/api/v1/jobs/{id}/cancel"] = map[string]any{"post": map[string]any{
		"summary": "Cancel a job: kills the remote process group and waits up to 5 s to report remote_process", "operationId": "cancelJob",
		"parameters": []map[string]any{idParam},
		"responses":  map[string]any{"200": jsonResp("Job after cancel", schemaRef("Job")), "404": errResp("job_not_found")}}}

	addRemediationOpenAPI(spec)
}

// addHostsOpenAPI documents host tags/metadata and filters (ISSUES P2).
func addHostsOpenAPI(spec map[string]any) {
	comps := spec["components"].(map[string]any)
	schemas := comps["schemas"].(map[string]any)
	paths := spec["paths"].(map[string]any)
	schemas["HostMetadata"] = map[string]any{
		"type":        "object",
		"description": "Non-sensitive host context maintained in WebTerm (站臺管理員 → 編輯主機). Notes and credentials are never returned.",
		"properties": map[string]any{
			"role":              map[string]any{"type": "string", "description": "e.g. db, web, panel, backup"},
			"cluster":           map[string]any{"type": "string", "description": "e.g. schoolweb"},
			"internal_ip":       map[string]any{"type": "string"},
			"shared_storage_id": map[string]any{"type": "string", "description": "hosts with the same value share storage (e.g. an NFS export)"},
			"depends_on":        map[string]any{"type": "array", "items": map[string]string{"type": "string"}},
		},
	}
	schemas["Host"] = map[string]any{
		"type": "object",
		"properties": map[string]any{
			"id": map[string]any{"type": "string", "format": "uuid"}, "name": map[string]string{"type": "string"},
			"group_path": map[string]string{"type": "string"}, "address": map[string]string{"type": "string"},
			"port": map[string]string{"type": "integer"}, "username": map[string]string{"type": "string"},
			"tags":         map[string]any{"type": "array", "items": map[string]string{"type": "string"}},
			"metadata":     schemaRef("HostMetadata"),
			"endpoint_key": map[string]any{"type": "string", "description": "lower(address):port; items sharing it are the same machine"},
			"updated_at":   map[string]any{"type": "string", "format": "date-time"},
		},
	}
	if p, ok := paths["/api/v1/hosts"].(map[string]any); ok {
		if g, ok := p["get"].(map[string]any); ok {
			params, _ := g["parameters"].([]map[string]any)
			params = append(params,
				map[string]any{"name": "tag", "in": "query", "schema": map[string]string{"type": "string"}, "description": "exact tag (case-insensitive)"},
				map[string]any{"name": "role", "in": "query", "schema": map[string]string{"type": "string"}},
				map[string]any{"name": "cluster", "in": "query", "schema": map[string]string{"type": "string"}},
			)
			g["parameters"] = params
			g["responses"] = map[string]any{"200": map[string]any{"description": "Host list (no notes or credentials)",
				"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"type": "object", "properties": map[string]any{
					"hosts": map[string]any{"type": "array", "items": schemaRef("Host")}, "total": map[string]string{"type": "integer"},
					"limit": map[string]string{"type": "integer"}, "offset": map[string]string{"type": "integer"}, "has_more": map[string]string{"type": "boolean"}}}}}}}
		}
	}
}

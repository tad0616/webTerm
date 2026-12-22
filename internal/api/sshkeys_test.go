package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"webterm/internal/auth"
	"webterm/internal/ssh"
	"webterm/internal/store"
)

func sessionCall(t *testing.T, h http.HandlerFunc, u *store.User, method, path string, pathVals map[string]string, body any) (int, map[string]any) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	r := httptest.NewRequest(method, path, &buf)
	for k, v := range pathVals {
		r.SetPathValue(k, v)
	}
	r = r.WithContext(auth.WithUserAndToken(r.Context(), u, nil))
	w := httptest.NewRecorder()
	h(w, r)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestSSHKeyLifecycleNoPrivateKeyLeak(t *testing.T) {
	srv, _, u, tn, _ := setupTestServer(t)

	code, out := sessionCall(t, srv.handleCreateSSHKey, u, "POST", "/api/ssh-keys", nil, map[string]any{"name": "k1"})
	if code != 201 {
		t.Fatalf("create: %d %v", code, out)
	}
	k1 := out["key"].(map[string]any)
	if k1["status"] != "active" || !strings.HasPrefix(k1["public_key"].(string), "ssh-ed25519 ") || !strings.HasPrefix(k1["fingerprint"].(string), "SHA256:") {
		t.Fatalf("bad key: %v", k1)
	}
	// Second key → standby; third refused while standby exists.
	code, out = sessionCall(t, srv.handleCreateSSHKey, u, "POST", "/api/ssh-keys", nil, nil)
	if code != 201 || out["key"].(map[string]any)["status"] != "standby" {
		t.Fatalf("standby: %d %v", code, out)
	}
	k2id := strconv.FormatInt(int64(out["key"].(map[string]any)["id"].(float64)), 10)
	if code, _ = sessionCall(t, srv.handleCreateSSHKey, u, "POST", "/api/ssh-keys", nil, nil); code != 409 {
		t.Fatalf("third key should be refused, got %d", code)
	}

	// List never contains private key material.
	r := httptest.NewRequest("GET", "/api/ssh-keys", nil)
	r = r.WithContext(auth.WithUserAndToken(r.Context(), u, nil))
	w := httptest.NewRecorder()
	srv.handleListSSHKeys(w, r)
	body := w.Body.String()
	if strings.Contains(body, "PRIVATE KEY") || strings.Contains(body, "private_key_enc") || strings.Contains(body, "SUPER_SECRET") {
		t.Fatalf("list leaks secrets: %s", body)
	}

	// key_only refused before the active key is verified on the host.
	hid := strconv.FormatInt(tn.ID, 10)
	if code, _ = sessionCall(t, srv.handleSetSSHKeyMode, u, "PUT", "/", map[string]string{"id": hid}, map[string]any{"mode": "key_only"}); code != 409 {
		t.Fatalf("key_only without verification should be 409, got %d", code)
	}
	if code, _ = sessionCall(t, srv.handleSetSSHKeyMode, u, "PUT", "/", map[string]string{"id": hid}, map[string]any{"mode": "key_preferred"}); code != 200 {
		t.Fatalf("key_preferred: %d", code)
	}
	if code, _ = sessionCall(t, srv.handleSetSSHKeyMode, u, "PUT", "/", map[string]string{"id": hid}, map[string]any{"mode": "bogus"}); code != 400 {
		t.Fatalf("bogus mode: %d", code)
	}

	// Promote refused while a key-mode host lacks the new key; force works.
	code, out = sessionCall(t, srv.handlePromoteSSHKey, u, "POST", "/", map[string]string{"id": k2id}, nil)
	if code != 409 || out["missing_hosts"] == nil {
		t.Fatalf("promote guard: %d %v", code, out)
	}
	if code, _ = sessionCall(t, srv.handlePromoteSSHKey, u, "POST", "/", map[string]string{"id": k2id}, map[string]any{"force": true}); code != 200 {
		t.Fatalf("forced promote: %d", code)
	}
	keys, _ := srv.store.ListSSHKeys(u.ID)
	st := map[string]string{}
	for _, k := range keys {
		st[k.Name] = k.Status
	}
	if st["k1"] != "retiring" {
		t.Fatalf("old key should be retiring: %v", st)
	}

	// Active key cannot be retired; retiring key can, and its private key is wiped.
	if code, _ = sessionCall(t, srv.handleRetireSSHKey, u, "POST", "/", map[string]string{"id": k2id}, nil); code != 400 {
		t.Fatalf("retiring the active key must fail, got %d", code)
	}
	k1id := strconv.FormatInt(int64(k1["id"].(float64)), 10)
	if code, _ = sessionCall(t, srv.handleRetireSSHKey, u, "POST", "/", map[string]string{"id": k1id}, nil); code != 200 {
		t.Fatalf("retire: %d", code)
	}
	kk, _ := srv.store.GetSSHKey(u.ID, int64(k1["id"].(float64)))
	if kk.Status != "retired" || kk.PrivateKeyEnc != "" {
		t.Fatalf("retired key not wiped: %+v", kk)
	}

	// Install requires explicit confirm.
	if code, _ = sessionCall(t, srv.handleInstallSSHKey, u, "POST", "/", map[string]string{"id": hid}, map[string]any{}); code != 400 {
		t.Fatalf("install without confirm: %d", code)
	}

	// Connect params carry only usable managed signers for key-mode hosts.
	h, _ := srv.store.GetHost(u.ID, tn.ID)
	h.PasswordEnc, h.PrivateKeyEnc, h.PassphraseEnc = "", "", "" // fixture values are not real ciphertext
	p, err := srv.buildHostConnectParams(u.ID, h)
	if err != nil {
		t.Fatal(err)
	}
	if p.KeyMode != ssh.KeyModePreferred || len(p.ManagedSigners) != 1 || p.OnAuth == nil {
		t.Fatalf("params: mode=%q signers=%d", p.KeyMode, len(p.ManagedSigners))
	}
}

// Real sshd: WEBTERM_IT_SSH=127.0.0.1:2222 WEBTERM_IT_USER=root WEBTERM_IT_PASS=... WEBTERM_IT_SSHD_LOG=/tmp/sshd.log
func TestIntegrationManagedKeyLogin(t *testing.T) {
	srv, _, u, _, _ := setupTestServer(t)
	host := itHost(t, srv, u)
	hid := strconv.FormatInt(host.ID, 10)
	logPath := os.Getenv("WEBTERM_IT_SSHD_LOG")
	logOffset := func() int64 {
		if fi, err := os.Stat(logPath); err == nil {
			return fi.Size()
		}
		return 0
	}
	logSince := func(off int64) string {
		b, _ := os.ReadFile(logPath)
		if int64(len(b)) < off {
			return string(b)
		}
		return string(b[off:])
	}

	_, out := sessionCall(t, srv.handleCreateSSHKey, u, "POST", "/api/ssh-keys", nil, nil)
	fp := out["key"].(map[string]any)["fingerprint"].(string)

	// Install (confirmed) → verified + mode key_preferred.
	code, out := sessionCall(t, srv.handleInstallSSHKey, u, "POST", "/", map[string]string{"id": hid}, map[string]any{"confirm": true})
	if code != 200 || out["ok"] != true || out["key_mode_set"] != true {
		t.Fatalf("install: %d %v", code, out)
	}
	t.Logf("install: %v", out)
	// Re-install is idempotent (append-only, no duplicate).
	_, out = sessionCall(t, srv.handleInstallSSHKey, u, "POST", "/", map[string]string{"id": hid}, map[string]any{"confirm": true})
	if out["added"].(float64) != 0 || out["already_present"].(float64) != 1 {
		t.Fatalf("reinstall should add nothing: %v", out)
	}

	// Readonly exec path (runRemote → buildHostConnectParams) now uses the key.
	h, _ := srv.store.GetHost(u.ID, host.ID)
	off := logOffset()
	rr := srv.runRemote(t.Context(), u.ID, h, remoteRunSpec{Command: "true", Timeout: 10e9, Stdout: newLiveBuffer(1024), Stderr: newLiveBuffer(1024)})
	if rr.ExitCode != 0 {
		t.Fatalf("run: %+v", rr)
	}
	if logPath != "" {
		l := logSince(off)
		if !strings.Contains(l, "Accepted publickey for "+h.Username) || !strings.Contains(l, fp) {
			t.Fatalf("sshd log has no Accepted publickey with %s:\n%s", fp, l)
		}
	}
	stats, _ := srv.store.ListHostAuthStatus(u.ID)
	if s := stats[host.ID]; s.LastMethod != "publickey" || !s.LastManagedKey || s.LastFingerprint != fp {
		t.Fatalf("auth status: %+v", s)
	}

	// key_only now allowed.
	if code, _ = sessionCall(t, srv.handleSetSSHKeyMode, u, "PUT", "/", map[string]string{"id": hid}, map[string]any{"mode": "key_only"}); code != 200 {
		t.Fatalf("key_only: %d", code)
	}

	// Rotation: new standby → install → promote (guard satisfied) → remove old → retire.
	_, out = sessionCall(t, srv.handleCreateSSHKey, u, "POST", "/api/ssh-keys", nil, nil)
	k2 := out["key"].(map[string]any)
	k2id := strconv.FormatInt(int64(k2["id"].(float64)), 10)
	if code, out = sessionCall(t, srv.handleInstallSSHKey, u, "POST", "/", map[string]string{"id": hid}, map[string]any{"confirm": true}); out["ok"] != true || out["added"].(float64) != 1 {
		t.Fatalf("install standby: %d %v", code, out)
	}
	if code, out = sessionCall(t, srv.handlePromoteSSHKey, u, "POST", "/", map[string]string{"id": k2id}, nil); code != 200 {
		t.Fatalf("promote: %d %v", code, out)
	}
	if code, out = sessionCall(t, srv.handleRemoveOldSSHKeys, u, "POST", "/", map[string]string{"id": hid}, map[string]any{"confirm": true}); code != 200 || out["ok"] != true || out["removed_lines"] != "1" {
		t.Fatalf("remove old: %d %v", code, out)
	}
	off = logOffset()
	h, _ = srv.store.GetHost(u.ID, host.ID)
	rr = srv.runRemote(t.Context(), u.ID, h, remoteRunSpec{Command: "true", Timeout: 10e9, Stdout: newLiveBuffer(1024), Stderr: newLiveBuffer(1024)})
	if rr.ExitCode != 0 {
		t.Fatalf("run after rotation: %+v", rr)
	}
	if logPath != "" && !strings.Contains(logSince(off), k2["fingerprint"].(string)) {
		t.Fatalf("after rotation sshd did not accept new key:\n%s", logSince(off))
	}

	// Fallback: remove the active key from the host by hand → key_preferred falls back to password and records it.
	if code, _ = sessionCall(t, srv.handleSetSSHKeyMode, u, "PUT", "/", map[string]string{"id": hid}, map[string]any{"mode": "key_preferred"}); code != 200 {
		t.Fatal("mode back")
	}
	h, _ = srv.store.GetHost(u.ID, host.ID)
	blob := keyBlob(k2["public_key"].(string))
	srv.runRemote(t.Context(), u.ID, h, remoteRunSpec{Command: "sh -c " + FormatPOSIXArgv([]string{"grep -vF '" + blob + "' ~/.ssh/authorized_keys > ~/.ssh/ak.tmp; cat ~/.ssh/ak.tmp > ~/.ssh/authorized_keys; rm -f ~/.ssh/ak.tmp"}),
		Timeout: 10e9, Stdout: newLiveBuffer(1024), Stderr: newLiveBuffer(1024)})
	rr = srv.runRemote(t.Context(), u.ID, h, remoteRunSpec{Command: "true", Timeout: 10e9, Stdout: newLiveBuffer(1024), Stderr: newLiveBuffer(1024)})
	if rr.ExitCode != 0 {
		t.Fatalf("fallback run should succeed by password: %+v", rr)
	}
	stats, _ = srv.store.ListHostAuthStatus(u.ID)
	if s := stats[host.ID]; s.LastMethod != "password" && s.LastMethod != "keyboard-interactive" || s.FallbackCount < 1 || s.LastFallbackAt == nil {
		t.Fatalf("fallback not recorded: %+v", stats[host.ID])
	}
	ev, _ := srv.store.ListHostAuthEvents(u.ID, 10)
	found := false
	for _, e := range ev {
		found = found || e.Event == "key_fallback_password"
	}
	if !found {
		t.Fatalf("no fallback event: %+v", ev)
	}

	// key_only must NOT fall back: force mode in DB (bypassing the guard) and expect failure.
	_ = srv.store.SetHostKeyMode(u.ID, host.ID, ssh.KeyModeOnly)
	h, _ = srv.store.GetHost(u.ID, host.ID)
	rr = srv.runRemote(t.Context(), u.ID, h, remoteRunSpec{Command: "true", Timeout: 10e9, Stdout: newLiveBuffer(1024), Stderr: newLiveBuffer(1024)})
	if rr.DialErr == "" {
		t.Fatalf("key_only with missing key should fail, got %+v", rr)
	}
}

// Keys are set per login account (user@host:port), not per site.
func TestSSHKeysGroupedByAccount(t *testing.T) {
	srv, mux, u, tn, client := setupTestServer(t)
	add := func(name, host, user string, port int, jump int64) *store.Host {
		h, err := srv.store.CreateHost(&store.Host{UserID: u.ID, Name: name, Hostname: host, Port: port, Username: user, AuthType: "password", JumpHostID: jump})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	site2 := add("site-2", tn.Hostname, "root", 22, 0)
	other := add("www", tn.Hostname, "www", 22, 0)
	jumped := add("via-jump", tn.Hostname, "root", 22, client.ID)
	id := func(h *store.Host) map[string]string { return map[string]string{"id": strconv.FormatInt(h.ID, 10)} }
	modeOf := func(h *store.Host) string {
		x, _ := srv.store.GetHost(u.ID, h.ID)
		x.PasswordEnc = ""
		var p ssh.ConnectParams
		srv.applyManagedKey(u.ID, x, &p)
		return p.KeyMode
	}
	type row struct {
		ID       int64        `json:"id"`
		Username string       `json:"username"`
		Address  string       `json:"address"`
		Via      string       `json:"via"`
		Sites    []sshKeySite `json:"sites"`
		KeyMode  string       `json:"key_mode"`
		ActiveOK bool         `json:"active_key_verified"`
	}
	list := func() []row {
		rec := dashGet(mux, "/api/ssh-keys", sessionCookie(t, srv, u.ID))
		var out struct{ Hosts []row }
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.Hosts
	}
	find := func(user, via string) row {
		for _, r := range list() {
			if r.Address == tn.Hostname && r.Username == user && r.Via == via {
				return r
			}
		}
		t.Fatalf("no row %s via %q", user, via)
		return row{}
	}

	if n := len(list()); n != 4 { // tn root, tn www, tn via jump, client
		t.Fatalf("rows = %d, want 4", n)
	}
	if r := find("root", ""); len(r.Sites) != 2 || r.ID != tn.ID { // tn has a stored password
		t.Fatalf("shared row: %+v", r)
	}

	k, err := srv.generateManagedKey(u.ID, "k", store.KeyStatusActive)
	if err != nil {
		t.Fatal(err)
	}
	// Old per-site data: only one site was set up. The whole account follows it.
	_ = srv.store.SetHostKeyMode(u.ID, tn.ID, ssh.KeyModePreferred)
	_ = srv.store.MarkHostKeyVerified(tn.ID, k.ID, time.Now())
	if r := find("root", ""); r.KeyMode != ssh.KeyModePreferred || !r.ActiveOK {
		t.Fatalf("legacy merge: %+v", r)
	}
	if modeOf(site2) != ssh.KeyModePreferred || modeOf(other) != "" || modeOf(jumped) != "" {
		t.Fatalf("modes: site2=%q www=%q jumped=%q", modeOf(site2), modeOf(other), modeOf(jumped))
	}
	// Setting through any site applies to all of them; the verified key is shared.
	if code, out := sessionCall(t, srv.handleSetSSHKeyMode, u, "PUT", "/", id(site2), map[string]any{"mode": "key_only"}); code != 200 {
		t.Fatalf("key_only via sibling: %d %v", code, out)
	}
	if modeOf(tn) != ssh.KeyModeOnly || modeOf(add("site-3", tn.Hostname, "root", 22, 0)) != ssh.KeyModeOnly {
		t.Fatal("account mode not shared / not inherited by a new site")
	}
	if code, _ := sessionCall(t, srv.handleSetSSHKeyMode, u, "PUT", "/", id(other), map[string]any{"mode": "key_only"}); code != 409 {
		t.Fatalf("another account must not count as verified: %d", code)
	}
	// Moving a site to another machine must not carry the state along.
	code, _ := sessionCall(t, srv.handleUpdateHost, u, "PUT", "/", id(site2), map[string]any{
		"name": "site-2", "hostname": client.Hostname, "port": 22, "username": "root", "auth_type": "password"})
	if code != 200 || modeOf(site2) != "" || modeOf(client) != "" || modeOf(tn) != ssh.KeyModeOnly {
		t.Fatalf("after move: code=%d site2=%q client=%q tn=%q", code, modeOf(site2), modeOf(client), modeOf(tn))
	}
	// Back to password clears every site.
	if code, _ := sessionCall(t, srv.handleSetSSHKeyMode, u, "PUT", "/", id(tn), map[string]any{"mode": ""}); code != 200 || find("root", "").KeyMode != "" {
		t.Fatalf("clear: %d", code)
	}
}

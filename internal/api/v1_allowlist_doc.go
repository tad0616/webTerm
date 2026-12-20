package api

import (
	"net/http"
	"time"

	"webterm/internal/auth"
	"webterm/internal/store"
)

// AllowlistEntry documents one command of the readonly exec policy. The
// examples are executed against ValidateReadonlyArgv in tests, so this table
// cannot drift from the real policy.
type AllowlistEntry struct {
	Command  string     `json:"command"`
	Allowed  string     `json:"allowed"`
	Notes    string     `json:"notes,omitempty"`
	Examples [][]string `json:"examples"`
	Blocked  [][]string `json:"blocked_examples,omitempty"`
}

var allowlistDoc = []AllowlistEntry{
	{"uptime / free / nproc / lscpu / lsblk / findmnt / uname / whoami / id / w / who / getconf", "任何參數", "", [][]string{{"uptime"}, {"free", "-m"}, {"lsblk", "-f"}, {"w"}}, nil},
	{"df / du / ls / stat / wc / cat / ps", "任何參數（路徑仍受敏感路徑保護）", "", [][]string{{"df", "-h"}, {"du", "-sh", "/var/log"}, {"ps", "aux", "--sort=-%cpu"}, {"cat", "/etc/os-release"}}, [][]string{{"cat", "/etc/shadow"}, {"cat", "/var/www/site/.env"}}},
	{"head / tail", "任何參數，但禁止 -f / -F / --follow", "", [][]string{{"tail", "-n", "200", "/var/log/nginx/error.log"}}, [][]string{{"tail", "-f", "/var/log/syslog"}}},
	{"grep / egrep / fgrep", "指定檔案搜尋；pattern 可含 | $ 等字元（不經過 shell）。禁止遞迴 (-r/-R/-d) 與 -f", "", [][]string{{"grep", "-E", "^(A|B|C)", "/etc/ssh/sshd_config"}, {"grep", "-c", "error", "/var/log/syslog"}}, [][]string{{"grep", "-r", "password", "/etc"}}},
	{"date", "讀取與格式化（+FORMAT、-u、-I、-d、-R）", "禁止 -s/--set 與位置參數", [][]string{{"date"}, {"date", "+%Y-%m-%d %H:%M:%S"}, {"date", "-d", "2 days ago"}}, [][]string{{"date", "-s", "2026-01-01"}}},
	{"hostname", "不帶參數或 -f -s -i -I -d -A", "禁止設定主機名稱", [][]string{{"hostname"}, {"hostname", "-I"}}, [][]string{{"hostname", "newname"}}},
	{"hostnamectl / timedatectl", "status / show / timesync-status", "禁止 set-*", [][]string{{"hostnamectl"}, {"timedatectl", "status"}}, [][]string{{"timedatectl", "set-timezone", "UTC"}}},
	{"mount", "不帶參數、-l、-t <type>（只列出）", "", [][]string{{"mount"}, {"mount", "-t", "nfs4"}}, [][]string{{"mount", "/dev/sdb1", "/mnt"}}},
	{"ss / netstat", "任何查詢參數", "禁止 ss -K/-D/-F、netstat -c", [][]string{{"ss", "-tlnp"}, {"ss", "-s"}, {"netstat", "-tlnp"}}, [][]string{{"ss", "-K", "dst", "1.2.3.4"}}},
	{"vmstat / iostat", "不帶間隔，或間隔 1~10 秒 × 次數 1~30（總計 ≤ 60 秒）", "", [][]string{{"vmstat"}, {"vmstat", "1", "5"}, {"iostat", "-x", "1", "3"}}, [][]string{{"vmstat", "1"}}},
	{"last", "必須 -n 1~200", "", [][]string{{"last", "-n", "20"}}, [][]string{{"last"}}},
	{"sysctl", "讀取（-a、-n <key>、<key>）", "禁止 -w、-p、key=value", [][]string{{"sysctl", "vm.swappiness"}, {"sysctl", "-a"}}, [][]string{{"sysctl", "-w", "vm.swappiness=10"}}},
	{"ip", "address / route / link / neigh / rule 的 show、list、route get；可加 -brief -4 -6 -s -d -j", "禁止 add/del/set/flush 等", [][]string{{"ip", "-brief", "address"}, {"ip", "route"}, {"ip", "-j", "link", "show"}, {"ip", "route", "get", "8.8.8.8"}}, [][]string{{"ip", "route", "add", "default", "via", "1.2.3.4"}}},
	{"ufw", "status、status verbose、status numbered、version、app list、app info <name>、show <report>", "其他子指令視為修改防火牆政策", [][]string{{"ufw", "status", "verbose"}, {"ufw", "status", "numbered"}}, [][]string{{"ufw", "disable"}, {"ufw", "allow", "22"}}},
	{"crontab", "crontab -l、crontab -l -u <user>", "禁止 -e/-r/-i 與安裝檔案", [][]string{{"crontab", "-l"}, {"crontab", "-l", "-u", "www"}}, [][]string{{"crontab", "-r"}}},
	{"systemctl", "status、is-active、is-enabled、is-failed、list-units、list-unit-files、list-timers、list-sockets、list-dependencies、show、cat、is-system-running、--failed", "start/stop/restart 等請改用 actions API", [][]string{{"systemctl", "status", "nginx"}, {"systemctl", "--failed"}, {"systemctl", "list-units", "--type=service", "--state=running"}}, [][]string{{"systemctl", "restart", "nginx"}}},
	{"journalctl", "必須 --no-pager 加 -n 1~500，或 --disk-usage", "禁止 -f 與清理", [][]string{{"journalctl", "-u", "nginx", "--no-pager", "-n", "100"}, {"journalctl", "--disk-usage"}}, [][]string{{"journalctl", "--vacuum-size=100M"}}},
	{"apt", "list --upgradable、list --installed、policy <套件>", "", [][]string{{"apt", "list", "--upgradable"}, {"apt", "policy", "nginx"}}, [][]string{{"apt", "upgrade"}}},
	{"docker", "ps、images、info、version、inspect、top、port、stats --no-stream、logs --tail 1~500、container/image/volume/network/compose ls|ps|inspect、system df|info", "--format 可含 |；注意 inspect 會輸出容器環境變數", [][]string{{"docker", "ps", "--format", "{{.Names}}|{{.Image}}|{{.Status}}"}, {"docker", "logs", "--tail", "100", "web"}}, [][]string{{"docker", "restart", "web"}, {"docker", "exec", "web", "sh"}}},
	{"nginx", "-t、-v、-V", "", [][]string{{"nginx", "-t"}, {"nginx", "-v"}}, [][]string{{"nginx", "-s", "reload"}}},
	{"php / php8.x / php-fpm*", "php: -v、-m、--ini；php-fpm: -t、-v", "php -i 可能輸出環境變數機密，不開放", [][]string{{"php", "-v"}, {"php8.2", "-m"}, {"php-fpm8.2", "-t"}}, [][]string{{"php", "-r", "phpinfo();"}}},
	{"mysqld / mariadbd / mysql / mariadb / redis-server / redis-cli", "僅 --version / -V", "", [][]string{{"mysqld", "--version"}, {"mysql", "-V"}}, [][]string{{"mysql", "-e", "show databases"}}},
	{"certbot", "certificates", "", [][]string{{"certbot", "certificates"}}, [][]string{{"certbot", "renew"}}},
	{"openssl", "x509（讀取公開憑證）", "禁止 -out、-key、-signkey", [][]string{{"openssl", "x509", "-in", "/etc/letsencrypt/live/a/cert.pem", "-noout", "-enddate"}}, [][]string{{"openssl", "x509", "-in", "/etc/letsencrypt/live/a/privkey.pem"}}},
}

// Global rules shown with the allowlist.
var allowlistRules = []string{
	"argv 不經過 shell：每個參數都以單引號原樣傳給指令，參數內的 | $ ; & 等字元是字面值。",
	"不支援管線/重導/串接：單獨的 | || && ; > >> < & 參數會被拒絕（command_not_allowed）。",
	"argv[0] 須為指令名稱，或位於 /bin、/usr/bin、/sbin、/usr/sbin、/usr/local/(s)bin、/www/server/… 的絕對路徑。",
	"參數最多 32 個、每個最多 512 bytes，不可含換行或 NUL。",
	"敏感路徑一律拒絕（sensitive_path_blocked）：/etc/shadow、/etc/sudoers、~/.ssh、私鑰 (*.key、privkey.pem、*.p12)、.env、.my.cnf、/proc/*/environ、WebTerm 自身資料。",
	"刪除、重開機、套件變更、權限/防火牆修改一律拒絕（destructive_command_blocked），不論任何 scope。",
	"同步執行 timeout_sec 預設 30、上限 120；stdout/stderr 各自最多 64 KB，超過時 truncated=true。長指令請用 async=true（上限 600 秒）。",
}

func (s *Server) handleV1ExecAllowlist(w http.ResponseWriter, r *http.Request, u *store.User, tok *store.APIToken) {
	s.store.AddAPIAuditLog(store.APIAuditLog{
		UserID: u.ID, TokenID: tok.ID, TokenName: tok.Name, IP: auth.ClientIP(r),
		Method: r.Method, Endpoint: r.URL.Path, Decision: "allowed", ActionSummary: "exec allowlist",
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"allowlist_version": AllowlistVersion,
		"generated_at":      time.Now().Format(time.RFC3339),
		"rules":             allowlistRules,
		"commands":          allowlistDoc,
		"changelog":         allowlistChangelog,
		"limits": map[string]any{
			"max_args": 32, "max_arg_bytes": 512,
			"sync_timeout_default_sec": defaultExecTimeoutSec, "sync_timeout_max_sec": maxExecTimeoutSec,
			"async_timeout_max_sec": v1AsyncMaxTimeoutSec, "max_output_bytes_per_stream": v1MaxOutputBytes,
		},
	})
}

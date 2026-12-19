package api

import (
	"fmt"
	"path"
	"strconv"
	"strings"
)

const (
	ErrCodeUnauthorized               = "unauthorized"
	ErrCodeTokenExpired               = "token_expired"
	ErrCodeForbiddenScope             = "forbidden_scope"
	ErrCodeHostNotInScope             = "host_not_in_scope"
	ErrCodeCommandNotAllowed          = "command_not_allowed"
	ErrCodeSensitivePathBlocked       = "sensitive_path_blocked"
	ErrCodeDestructiveCommandBlocked  = "destructive_command_blocked"
	ErrCodeInvalidRequest             = "invalid_request"
	ErrCodeTimeout                    = "timeout"
	ErrCodeHostUnreachable            = "host_unreachable"
	ErrCodeRateLimited                = "rate_limited"
	ErrCodeNotFound                   = "not_found"
	ErrCodeInternalError              = "internal_error"
)

type PolicyDecision struct {
	Allowed   bool
	ErrorCode string
	Reason    string
}

var hardDestructiveCommands = map[string]bool{
	"rm":           true,
	"rmdir":        true,
	"unlink":       true,
	"truncate":     true,
	"shred":        true,
	"dd":           true,
	"fdisk":        true,
	"parted":       true,
	"wipefs":       true,
	"reboot":       true,
	"shutdown":     true,
	"poweroff":     true,
	"halt":         true,
	"init":         true,
	"telinit":      true,
	"userdel":      true,
	"groupdel":     true,
	"usermod":      true,
	"passwd":       true,
	"chpasswd":     true,
	"ufw":          true,
	"iptables":     true,
	"ip6tables":    true,
	"nft":          true,
	"firewall-cmd": true,
	"apt-get":      true,
	"aptitude":     true,
	"dpkg":         true,
	"yum":          true,
	"dnf":          true,
	"pacman":       true,
}

var simpleReadonlyCommands = map[string]bool{
	"uptime":      true,
	"df":          true,
	"free":        true,
	"lsblk":       true,
	"mount":       true,
	"ps":          true,
	"ss":          true,
	"hostnamectl": true,
	"timedatectl": true,
	"uname":       true,
	"whoami":      true,
	"id":          true,
	"date":        true,
	"nproc":       true,
	"lscpu":       true,
	"findmnt":     true,
	"du":          true,
	"wc":          true,
	"stat":        true,
	"tail":        true,
	"head":        true,
	"grep":        true,
	"ls":          true,
	"cat":         true,
}

// ValidateReadonlyArgv enforces:
// 1. Hard block on destructive / policy-changing commands (never allowed for any scope).
// 2. Shell metacharacter prohibition.
// 3. Sensitive path protection (/etc/shadow, private keys, .env, WebTerm DB/key).
// 4. Strict readonly command allowlist with subcommand & output-bound checks.
func ValidateReadonlyArgv(argv []string) PolicyDecision {
	if len(argv) == 0 {
		return PolicyDecision{false, ErrCodeInvalidRequest, "argv 不可為空"}
	}
	if len(argv) > 32 {
		return PolicyDecision{false, ErrCodeInvalidRequest, "argv 參數數量超過上限 (32)"}
	}

	// Reject shell metacharacters across all arguments.
	for _, arg := range argv {
		if arg == "" {
			return PolicyDecision{false, ErrCodeInvalidRequest, "argv 不可包含空字串參數"}
		}
		if len(arg) > 512 {
			return PolicyDecision{false, ErrCodeInvalidRequest, "argv 單一參數長度超過上限"}
		}
		if containsShellMeta(arg) {
			return PolicyDecision{false, ErrCodeCommandNotAllowed, "禁止包含 shell 控制字元（; | & $ ` > < 換行）"}
		}
	}

	rawCmd := strings.TrimSpace(argv[0])
	baseCmd := strings.ToLower(path.Base(rawCmd))

	// 1. Hard destructive / high-risk command block (applies universally).
	if isHardDestructive(baseCmd, argv[1:]) {
		return PolicyDecision{
			Allowed:   false,
			ErrorCode: ErrCodeDestructiveCommandBlocked,
			Reason:    fmt.Sprintf("禁止執行刪除、重開機、套件變更或防火牆/SSH 政策修改指令 (%s)", baseCmd),
		}
	}

	// 2. Sensitive path protection across all arguments.
	allowPublicCertPem := baseCmd == "openssl" && len(argv) >= 2 && argv[1] == "x509"
	for _, arg := range argv[1:] {
		if isSensitivePath(arg, allowPublicCertPem) {
			return PolicyDecision{
				Allowed:   false,
				ErrorCode: ErrCodeSensitivePathBlocked,
				Reason:    "禁止存取敏感檔案或憑證路徑",
			}
		}
	}

	// 3. Readonly command allowlist.
	if simpleReadonlyCommands[baseCmd] {
		return PolicyDecision{Allowed: true}
	}

	switch {
	case baseCmd == "systemctl":
		return validateSystemctlReadonly(argv[1:])
	case baseCmd == "journalctl":
		return validateJournalctlReadonly(argv[1:])
	case baseCmd == "apt":
		return validateAptReadonly(argv[1:])
	case baseCmd == "docker":
		return validateDockerReadonly(argv[1:])
	case baseCmd == "nginx":
		return validateNginxReadonly(argv[1:])
	case baseCmd == "php-fpm" || strings.HasPrefix(baseCmd, "php-fpm"):
		return validatePhpFpmReadonly(argv[1:])
	case baseCmd == "certbot":
		if len(argv) == 2 && argv[1] == "certificates" {
			return PolicyDecision{Allowed: true}
		}
		return PolicyDecision{false, ErrCodeCommandNotAllowed, "certbot 僅允許執行 certbot certificates"}
	case baseCmd == "openssl":
		return validateOpensslReadonly(argv[1:])
	default:
		return PolicyDecision{
			Allowed:   false,
			ErrorCode: ErrCodeCommandNotAllowed,
			Reason:    fmt.Sprintf("指令 %q 不在唯讀巡檢白名單內", baseCmd),
		}
	}
}

func containsShellMeta(s string) bool {
	return strings.ContainsAny(s, ";|&$`><\n\r\x00")
}

func isHardDestructive(baseCmd string, args []string) bool {
	if hardDestructiveCommands[baseCmd] || strings.HasPrefix(baseCmd, "mkfs") {
		return true
	}
	joinedLower := strings.ToLower(strings.Join(args, " "))

	if baseCmd == "apt" {
		for _, a := range args {
			al := strings.ToLower(a)
			if al == "remove" || al == "purge" || al == "autoremove" ||
				al == "upgrade" || al == "full-upgrade" || al == "dist-upgrade" ||
				al == "install" || al == "reinstall" {
				return true
			}
		}
	}
	if baseCmd == "docker" && len(args) > 0 {
		sub := strings.ToLower(args[0])
		if sub == "rm" || sub == "rmi" || sub == "prune" || sub == "kill" || sub == "stop" {
			return true
		}
		if strings.Contains(joinedLower, "prune") || strings.Contains(joinedLower, " rm ") {
			return true
		}
	}
	if baseCmd == "systemctl" && len(args) > 0 {
		sub := strings.ToLower(args[0])
		if sub == "stop" || sub == "disable" || sub == "mask" || sub == "reboot" || sub == "poweroff" || sub == "halt" {
			return true
		}
	}
	if baseCmd == "mysql" || baseCmd == "mariadb" || baseCmd == "psql" || baseCmd == "sqlite3" {
		if strings.Contains(joinedLower, "drop ") || strings.Contains(joinedLower, "truncate ") || strings.Contains(joinedLower, "delete ") {
			return true
		}
	}
	return false
}

func isSensitivePath(arg string, allowPublicCertPem bool) bool {
	// Handle --flag=/path/to/file forms as well.
	val := arg
	if idx := strings.Index(val, "="); idx != -1 && strings.HasPrefix(val, "-") {
		val = val[idx+1:]
	}
	low := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(val), "\\", "/"))
	if low == "" {
		return false
	}

	// Exact or substring sensitive system & credential paths.
	blockedSubstrings := []string{
		"/etc/shadow",
		"/etc/gshadow",
		"/etc/sudoers",
		"/.ssh/",
		".ssh/",
		"/root/.ssh",
		"authorized_keys",
		".master.key",
		"webterm.db",
		"/opt/webterm",
		"privkey.pem",
		"private.key",
		"id_rsa",
		"id_ed25519",
		"id_ecdsa",
		"id_dsa",
	}
	for _, sub := range blockedSubstrings {
		if strings.Contains(low, sub) {
			return true
		}
	}

	base := path.Base(low)
	if base == ".env" || strings.HasPrefix(base, ".env.") || strings.HasSuffix(base, ".env") {
		return true
	}
	if strings.HasSuffix(base, ".key") || strings.HasSuffix(base, ".p12") || strings.HasSuffix(base, ".pfx") {
		return true
	}
	if strings.HasSuffix(base, ".pem") {
		if allowPublicCertPem && (base == "cert.pem" || base == "fullchain.pem" || base == "chain.pem" || strings.HasSuffix(base, ".crt.pem")) {
			return false
		}
		return true
	}
	return false
}

func validateSystemctlReadonly(args []string) PolicyDecision {
	if len(args) == 0 {
		return PolicyDecision{false, ErrCodeCommandNotAllowed, "systemctl 需指定唯讀子指令"}
	}
	allowed := map[string]bool{
		"status":      true,
		"is-active":   true,
		"is-enabled":  true,
		"--failed":    true,
		"list-units":  true,
		"list-timers": true,
		"show":        true,
	}
	for _, a := range args {
		if allowed[a] {
			return PolicyDecision{Allowed: true}
		}
		if !strings.HasPrefix(a, "-") {
			return PolicyDecision{false, ErrCodeCommandNotAllowed, fmt.Sprintf("systemctl 子指令 %q 不在唯讀白名單內", a)}
		}
	}
	return PolicyDecision{false, ErrCodeCommandNotAllowed, "systemctl 需指定唯讀子指令"}
}

func validateJournalctlReadonly(args []string) PolicyDecision {
	hasNoPager := false
	hasDiskUsage := false
	hasBoundedLines := false

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--no-pager" {
			hasNoPager = true
		}
		if a == "--disk-usage" {
			hasDiskUsage = true
		}
		if a == "-n" || a == "--lines" {
			if i+1 >= len(args) {
				return PolicyDecision{false, ErrCodeInvalidRequest, "journalctl -n 缺少行數參數"}
			}
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n <= 0 || n > 500 {
				return PolicyDecision{false, ErrCodeCommandNotAllowed, "journalctl 行數必須介於 1～500"}
			}
			hasBoundedLines = true
			i++
			continue
		}
		if strings.HasPrefix(a, "--lines=") {
			n, err := strconv.Atoi(strings.TrimPrefix(a, "--lines="))
			if err != nil || n <= 0 || n > 500 {
				return PolicyDecision{false, ErrCodeCommandNotAllowed, "journalctl 行數必須介於 1～500"}
			}
			hasBoundedLines = true
		}
		if strings.HasPrefix(a, "-n") && len(a) > 2 {
			n, err := strconv.Atoi(a[2:])
			if err != nil || n <= 0 || n > 500 {
				return PolicyDecision{false, ErrCodeCommandNotAllowed, "journalctl 行數必須介於 1～500"}
			}
			hasBoundedLines = true
		}
		if a == "-f" || a == "--follow" {
			return PolicyDecision{false, ErrCodeCommandNotAllowed, "journalctl 禁止使用 --follow (-f)"}
		}
		if strings.HasPrefix(a, "--vacuum") || a == "--rotate" || a == "--flush" {
			return PolicyDecision{false, ErrCodeDestructiveCommandBlocked, "journalctl 禁止清理或修改日誌"}
		}
	}

	if hasDiskUsage {
		return PolicyDecision{Allowed: true}
	}
	if !hasNoPager || !hasBoundedLines {
		return PolicyDecision{false, ErrCodeCommandNotAllowed, "journalctl 必須包含 --no-pager 與行數限制 (-n 1~500) 或 --disk-usage"}
	}
	return PolicyDecision{Allowed: true}
}

func validateAptReadonly(args []string) PolicyDecision {
	if len(args) == 2 && args[0] == "list" && (args[1] == "--upgradable" || args[1] == "--installed") {
		return PolicyDecision{Allowed: true}
	}
	return PolicyDecision{false, ErrCodeCommandNotAllowed, "apt 僅允許執行 apt list --upgradable 或 apt list --installed"}
}

func validateDockerReadonly(args []string) PolicyDecision {
	if len(args) == 0 {
		return PolicyDecision{false, ErrCodeCommandNotAllowed, "docker 需指定唯讀子指令"}
	}
	sub := args[0]
	switch sub {
	case "ps", "inspect", "info", "version":
		return PolicyDecision{Allowed: true}
	case "stats":
		for _, a := range args[1:] {
			if a == "--no-stream" {
				return PolicyDecision{Allowed: true}
			}
		}
		return PolicyDecision{false, ErrCodeCommandNotAllowed, "docker stats 必須加上 --no-stream"}
	case "logs":
		hasTail := false
		for i := 1; i < len(args); i++ {
			a := args[i]
			if a == "-f" || a == "--follow" {
				return PolicyDecision{false, ErrCodeCommandNotAllowed, "docker logs 禁止使用 --follow (-f)"}
			}
			if a == "--tail" || a == "-n" {
				if i+1 >= len(args) {
					return PolicyDecision{false, ErrCodeInvalidRequest, "docker logs --tail 缺少行數"}
				}
				n, err := strconv.Atoi(args[i+1])
				if err != nil || n <= 0 || n > 500 {
					return PolicyDecision{false, ErrCodeCommandNotAllowed, "docker logs --tail 必須介於 1～500"}
				}
				hasTail = true
				i++
			} else if strings.HasPrefix(a, "--tail=") {
				n, err := strconv.Atoi(strings.TrimPrefix(a, "--tail="))
				if err != nil || n <= 0 || n > 500 {
					return PolicyDecision{false, ErrCodeCommandNotAllowed, "docker logs --tail 必須介於 1～500"}
				}
				hasTail = true
			}
		}
		if !hasTail {
			return PolicyDecision{false, ErrCodeCommandNotAllowed, "docker logs 必須加上 --tail (1~500) 限制行數"}
		}
		return PolicyDecision{Allowed: true}
	default:
		return PolicyDecision{false, ErrCodeCommandNotAllowed, fmt.Sprintf("docker 子指令 %q 不在唯讀白名單內", sub)}
	}
}

func validateNginxReadonly(args []string) PolicyDecision {
	if len(args) == 1 && (args[0] == "-t" || args[0] == "-v" || args[0] == "-V") {
		return PolicyDecision{Allowed: true}
	}
	return PolicyDecision{false, ErrCodeCommandNotAllowed, "nginx 僅允許 -t、-v 或 -V"}
}

func validatePhpFpmReadonly(args []string) PolicyDecision {
	if len(args) == 1 && (args[0] == "-t" || args[0] == "-v") {
		return PolicyDecision{Allowed: true}
	}
	return PolicyDecision{false, ErrCodeCommandNotAllowed, "php-fpm 僅允許 -t 或 -v"}
}

func validateOpensslReadonly(args []string) PolicyDecision {
	if len(args) < 2 || args[0] != "x509" {
		return PolicyDecision{false, ErrCodeCommandNotAllowed, "openssl 僅允許執行 openssl x509 讀取憑證資訊"}
	}
	for _, a := range args[1:] {
		al := strings.ToLower(a)
		if al == "-out" || al == "-signkey" || al == "-key" || al == "-cakey" {
			return PolicyDecision{false, ErrCodeCommandNotAllowed, "openssl x509 僅允許唯讀查詢，禁止寫出或讀取私鑰"}
		}
	}
	return PolicyDecision{Allowed: true}
}

// FormatPOSIXArgv safely quotes each argument with POSIX single quotes so no shell interpolation occurs.
func FormatPOSIXArgv(argv []string) string {
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}

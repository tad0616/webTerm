package api

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"
)

const (
	ErrCodeUnauthorized              = "unauthorized"
	ErrCodeTokenExpired              = "token_expired"
	ErrCodeForbiddenScope            = "forbidden_scope"
	ErrCodeHostNotInScope            = "host_not_in_scope"
	ErrCodeCommandNotAllowed         = "command_not_allowed"
	ErrCodeSensitivePathBlocked      = "sensitive_path_blocked"
	ErrCodeDestructiveCommandBlocked = "destructive_command_blocked"
	ErrCodeInvalidRequest            = "invalid_request"
	ErrCodeTimeout                   = "timeout"
	ErrCodeHostUnreachable           = "host_unreachable"
	ErrCodeRateLimited               = "rate_limited"
	ErrCodeConcurrencyLimited        = "concurrency_limited" // too many in-flight requests/jobs; distinct from the per-minute rate_limited
	ErrCodeNotFound                  = "not_found"
	ErrCodeInternalError             = "internal_error"
)

// AllowlistVersion identifies the readonly argv policy. Bump it (and add a
// line to allowlistChangelog) whenever the policy changes.
const AllowlistVersion = "2026.12.20"

var allowlistChangelog = []string{
	"2026.12.20: argv 參數不再經過 shell，參數內的 | $ ; 等字元改為允許（grep pattern、docker --format 可用）；" +
		"ufw 改為依子指令比對並開放 ufw status [verbose|numbered]；新增 hostname、crontab -l、ip (address/route/link/neigh 唯讀)、" +
		"php -v/-m、mysqld/mariadbd --version、mysql --version、vmstat、iostat、w、who、last -n、sysctl 讀取、netstat；" +
		"修正 date -s、hostnamectl set-*、timedatectl set-*、mount <裝置>、ss -K、tail -f、grep -r 原本可被放行的問題。",
	"1.0: 初版唯讀白名單。",
}

type PolicyDecision struct {
	Allowed   bool
	ErrorCode string
	Reason    string
}

func allow() PolicyDecision { return PolicyDecision{Allowed: true} }
func deny(reason string, a ...any) PolicyDecision {
	return PolicyDecision{false, ErrCodeCommandNotAllowed, fmt.Sprintf(reason, a...)}
}
func destructive(reason string, a ...any) PolicyDecision {
	return PolicyDecision{false, ErrCodeDestructiveCommandBlocked, fmt.Sprintf(reason, a...)}
}

// Commands that are never allowed through the readonly API in any form.
var hardDestructiveCommands = map[string]bool{
	"rm": true, "rmdir": true, "unlink": true, "truncate": true, "shred": true, "dd": true,
	"fdisk": true, "parted": true, "wipefs": true, "reboot": true, "shutdown": true, "poweroff": true,
	"halt": true, "init": true, "telinit": true, "userdel": true, "groupdel": true, "usermod": true,
	"useradd": true, "passwd": true, "chpasswd": true, "iptables": true, "ip6tables": true, "nft": true,
	"firewall-cmd": true, "apt-get": true, "aptitude": true, "dpkg": true, "yum": true, "dnf": true,
	"pacman": true, "snap": true, "kill": true, "pkill": true, "killall": true, "chmod": true,
	"chown": true, "chgrp": true, "mv": true, "cp": true, "ln": true, "tee": true, "visudo": true,
	"sudo": true, "su": true,
}

// Directories argv[0] may be given as an absolute path from (so a user-writable
// binary called "cat" cannot be smuggled in).
var allowedBinDirs = []string{
	"/bin", "/usr/bin", "/sbin", "/usr/sbin", "/usr/local/bin", "/usr/local/sbin",
	"/www/server/nginx/sbin", "/www/server/mysql/bin", "/www/server/redis/src",
}

var baotaPHPBin = regexp.MustCompile(`^/www/server/php/\d{2}/(s?bin)$`)

var cmdNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)
var shortFlagCluster = regexp.MustCompile(`^-[A-Za-z]+$`)
var unixUserRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}$`)
var pkgNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]*$`)
var phpBinRe = regexp.MustCompile(`^php(\d+(\.\d+)?)?$`)
var phpFpmBinRe = regexp.MustCompile(`^php-fpm(\d+(\.\d+)?)?$`)

// Standalone tokens that only make sense to a shell. argv is not run through a
// shell, so these would be passed literally — reject with a clear message
// instead of running something the caller did not mean.
var shellOperatorTokens = map[string]bool{
	"|": true, "||": true, "&&": true, ";": true, ">": true, ">>": true, "<": true, "<<": true, "&": true, "2>": true, "2>&1": true,
}

// ValidateReadonlyArgv enforces the readonly diagnostic policy:
//  1. argv shape: non-empty, ≤32 args, ≤512 bytes each, no NUL/CR/LF; argv[0] must be a
//     plain command name (or an absolute path inside a system bin dir).
//  2. Arguments are NOT interpreted by a shell (each is single-quoted by FormatPOSIXArgv),
//     so characters like | $ ; inside an argument are literal and allowed.
//  3. Hard block on destructive / policy-changing / interpreter commands.
//  4. Sensitive path protection (/etc/shadow, private keys, .env, WebTerm DB/key).
//  5. Per-command allowlist matched on command + subcommand + argument shape.
func ValidateReadonlyArgv(argv []string) PolicyDecision {
	if len(argv) == 0 {
		return PolicyDecision{false, ErrCodeInvalidRequest, "argv 不可為空"}
	}
	if len(argv) > 32 {
		return PolicyDecision{false, ErrCodeInvalidRequest, "argv 參數數量超過上限 (32)"}
	}
	for _, arg := range argv {
		if arg == "" {
			return PolicyDecision{false, ErrCodeInvalidRequest, "argv 不可包含空字串參數"}
		}
		if len(arg) > 512 {
			return PolicyDecision{false, ErrCodeInvalidRequest, "argv 單一參數長度超過上限"}
		}
		if strings.ContainsAny(arg, "\n\r\x00") {
			return PolicyDecision{false, ErrCodeCommandNotAllowed, "argv 參數不可包含換行或 NUL 字元"}
		}
	}
	for _, arg := range argv[1:] {
		if shellOperatorTokens[arg] {
			return deny("argv 不經過 shell，不支援管線、重導或串接（%q）；請拆成多次呼叫，或改用指令本身的篩選參數", arg)
		}
	}

	rawCmd := strings.TrimSpace(argv[0])
	if strings.Contains(rawCmd, "/") {
		dir := path.Dir(rawCmd)
		okDir := baotaPHPBin.MatchString(dir)
		for _, d := range allowedBinDirs {
			if dir == d {
				okDir = true
			}
		}
		if !path.IsAbs(rawCmd) || path.Clean(rawCmd) != rawCmd || !okDir {
			return deny("指令路徑 %q 不在允許的系統目錄內", rawCmd)
		}
	}
	baseCmd := path.Base(rawCmd)
	if !cmdNameRe.MatchString(baseCmd) {
		return deny("指令名稱 %q 含不允許的字元", baseCmd)
	}
	baseCmd = strings.ToLower(baseCmd)
	args := argv[1:]

	if hardDestructiveCommands[baseCmd] || strings.HasPrefix(baseCmd, "mkfs") {
		return destructive("禁止執行刪除、重開機、套件變更、權限/防火牆修改或可執行任意程式的指令 (%s)", baseCmd)
	}

	allowPublicCertPem := baseCmd == "openssl" && len(args) >= 1 && args[0] == "x509"
	for _, arg := range args {
		if isSensitivePath(arg, allowPublicCertPem) {
			return PolicyDecision{false, ErrCodeSensitivePathBlocked, "禁止存取敏感檔案或憑證路徑"}
		}
	}

	if v, ok := commandValidators[baseCmd]; ok {
		return v(args)
	}
	switch {
	case phpBinRe.MatchString(baseCmd):
		return validatePHP(args)
	case phpFpmBinRe.MatchString(baseCmd):
		return validatePhpFpmReadonly(args)
	}
	return deny("指令 %q 不在唯讀巡檢白名單內（白名單見 GET /api/v1/exec/allowlist）", baseCmd)
}

type argValidator func(args []string) PolicyDecision

var commandValidators map[string]argValidator

func init() {
	anyArgs := func(args []string) PolicyDecision { return allow() }
	commandValidators = map[string]argValidator{
		// No-risk informational commands: any arguments.
		"uptime": anyArgs, "free": anyArgs, "lsblk": anyArgs, "nproc": anyArgs, "lscpu": anyArgs,
		"uname": anyArgs, "whoami": anyArgs, "id": anyArgs, "findmnt": anyArgs, "df": anyArgs,
		"du": anyArgs, "wc": anyArgs, "stat": anyArgs, "ls": anyArgs, "cat": anyArgs, "ps": anyArgs,
		"w": anyArgs, "who": anyArgs, "getconf": anyArgs,

		"head":         validateHeadTail,
		"tail":         validateHeadTail,
		"grep":         validateGrep,
		"egrep":        validateGrep,
		"fgrep":        validateGrep,
		"date":         validateDate,
		"hostname":     validateHostname,
		"hostnamectl":  validateHostnamectl,
		"timedatectl":  validateTimedatectl,
		"mount":        validateMount,
		"ss":           validateSS,
		"netstat":      validateNetstat,
		"vmstat":       validateSampler,
		"iostat":       validateSampler,
		"last":         validateLast,
		"sysctl":       validateSysctl,
		"ip":           validateIP,
		"ufw":          validateUFW,
		"crontab":      validateCrontab,
		"systemctl":    validateSystemctlReadonly,
		"journalctl":   validateJournalctlReadonly,
		"apt":          validateAptReadonly,
		"docker":       validateDockerReadonly,
		"nginx":        validateNginxReadonly,
		"certbot":      validateCertbot,
		"openssl":      validateOpensslReadonly,
		"mysqld":       versionOnly("mysqld"),
		"mariadbd":     versionOnly("mariadbd"),
		"mysql":        versionOnly("mysql"),
		"mariadb":      versionOnly("mariadb"),
		"redis-server": versionOnly("redis-server"),
		"redis-cli":    versionOnly("redis-cli"),
	}
}

func versionOnly(name string) argValidator {
	return func(args []string) PolicyDecision {
		if len(args) == 1 && (args[0] == "--version" || args[0] == "-V" || args[0] == "-v") {
			return allow()
		}
		return deny("%s 僅允許 --version / -V", name)
	}
}

func hasFlag(args []string, flags ...string) (string, bool) {
	for _, a := range args {
		for _, f := range flags {
			if a == f || strings.HasPrefix(a, f+"=") {
				return a, true
			}
		}
	}
	return "", false
}

func validateHeadTail(args []string) PolicyDecision {
	if f, ok := hasFlag(args, "-f", "-F", "--follow", "--retry"); ok {
		return deny("禁止使用 %s（會持續等待輸出直到逾時）", f)
	}
	for _, a := range args {
		// combined short flags like -fn
		if shortFlagCluster.MatchString(a) && strings.ContainsAny(a[1:], "fF") {
			return deny("禁止使用 follow 模式 (%s)", a)
		}
	}
	return allow()
}

func isNumericFlag(a string) bool {
	_, err := strconv.Atoi(strings.TrimPrefix(a, "-"))
	return err == nil
}

func validateGrep(args []string) PolicyDecision {
	if f, ok := hasFlag(args, "-r", "-R", "--recursive", "--dereference-recursive", "--directories", "-d"); ok {
		return deny("grep 禁止遞迴搜尋 (%s)，以免讀到敏感檔案；請指定檔案路徑", f)
	}
	for _, a := range args {
		if shortFlagCluster.MatchString(a) && strings.ContainsAny(a[1:], "rRd") {
			return deny("grep 禁止遞迴搜尋 (%s)", a)
		}
	}
	if _, ok := hasFlag(args, "-f", "--file"); ok {
		return deny("grep 禁止以 -f 從檔案讀取樣式")
	}
	return allow()
}

func validateDate(args []string) PolicyDecision {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-u" || a == "--utc" || a == "--universal" || a == "-R" || a == "--rfc-email" || a == "--debug":
		case strings.HasPrefix(a, "-I") || strings.HasPrefix(a, "--iso-8601") || strings.HasPrefix(a, "--rfc-3339"):
		case strings.HasPrefix(a, "+"):
		case a == "-d" || a == "--date" || a == "-r" || a == "--reference":
			i++ // consumes the next argument (a date string / reference file)
		case strings.HasPrefix(a, "--date=") || strings.HasPrefix(a, "--reference="):
		case a == "-s" || strings.HasPrefix(a, "--set"):
			return destructive("date 禁止設定系統時間 (%s)", a)
		case !strings.HasPrefix(a, "-"):
			return destructive("date 禁止以位置參數設定系統時間 (%s)", a)
		default:
			return deny("date 參數 %q 不在允許清單", a)
		}
	}
	return allow()
}

func validateHostname(args []string) PolicyDecision {
	allowed := map[string]bool{"-f": true, "--fqdn": true, "--long": true, "-s": true, "--short": true,
		"-i": true, "--ip-address": true, "-I": true, "--all-ip-addresses": true, "-d": true, "--domain": true,
		"-A": true, "--all-fqdns": true, "-a": true, "--alias": true, "-y": true, "--yp": true, "--nis": true}
	for _, a := range args {
		if !allowed[a] {
			if !strings.HasPrefix(a, "-") || a == "-F" || strings.HasPrefix(a, "--file") || a == "-b" || a == "--boot" {
				return destructive("hostname 禁止設定主機名稱 (%s)", a)
			}
			return deny("hostname 參數 %q 不在允許清單", a)
		}
	}
	return allow()
}

func firstPositional(args []string) (string, int) {
	for i, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a, i
		}
	}
	return "", -1
}

func validateHostnamectl(args []string) PolicyDecision {
	sub, _ := firstPositional(args)
	if sub == "" || sub == "status" || sub == "hostname" && len(args) == 1 {
		return allow()
	}
	if strings.HasPrefix(sub, "set-") || sub == "hostname" {
		return destructive("hostnamectl 禁止修改設定 (%s)", sub)
	}
	return deny("hostnamectl 僅允許 status")
}

func validateTimedatectl(args []string) PolicyDecision {
	sub, _ := firstPositional(args)
	switch sub {
	case "", "status", "show", "timesync-status", "show-timesync", "list-timezones":
		return allow()
	}
	if strings.HasPrefix(sub, "set-") {
		return destructive("timedatectl 禁止修改設定 (%s)", sub)
	}
	return deny("timedatectl 僅允許 status / show / timesync-status")
}

func validateMount(args []string) PolicyDecision {
	if len(args) == 0 || (len(args) == 1 && (args[0] == "-l" || args[0] == "--show-labels")) {
		return allow()
	}
	if len(args) == 2 && args[0] == "-t" && !strings.HasPrefix(args[1], "-") {
		return allow() // list mounts of a type
	}
	return destructive("mount 僅允許列出掛載（不帶參數、-l 或 -t <type>），禁止掛載/卸載")
}

func validateSS(args []string) PolicyDecision {
	if f, ok := hasFlag(args, "-K", "--kill", "-D", "--diag", "-F", "--filter"); ok {
		return destructive("ss 禁止 %s（會關閉連線或寫檔）", f)
	}
	for _, a := range args {
		if shortFlagCluster.MatchString(a) && strings.ContainsAny(a[1:], "KDF") {
			return destructive("ss 禁止 -K/-D/-F (%s)", a)
		}
	}
	return allow()
}

func validateNetstat(args []string) PolicyDecision {
	if f, ok := hasFlag(args, "-c", "--continuous"); ok {
		return deny("netstat 禁止持續輸出 (%s)", f)
	}
	return allow()
}

// vmstat / iostat: optional [delay [count]] bounded so they finish well within the timeout.
func validateSampler(args []string) PolicyDecision {
	nums := []int{}
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			continue
		}
		n, err := strconv.Atoi(a)
		if err != nil {
			continue // device name for iostat
		}
		nums = append(nums, n)
	}
	switch len(nums) {
	case 0:
		return allow()
	case 1:
		return deny("取樣間隔需同時指定次數（例如 vmstat 1 5），避免無限輸出")
	default:
		if nums[0] < 1 || nums[0] > 10 || nums[1] < 1 || nums[1] > 30 || nums[0]*nums[1] > 60 {
			return deny("取樣間隔 1~10 秒、次數 1~30，且總時間不超過 60 秒")
		}
		return allow()
	}
}

func validateLast(args []string) PolicyDecision {
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-n" && i+1 < len(args) {
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n < 1 || n > 200 {
				return deny("last -n 必須介於 1~200")
			}
			return allow()
		}
		if strings.HasPrefix(a, "-") && isNumericFlag(a) {
			n, _ := strconv.Atoi(a[1:])
			if n >= 1 && n <= 200 {
				return allow()
			}
		}
	}
	return deny("last 必須加上 -n 1~200 限制筆數")
}

func validateSysctl(args []string) PolicyDecision {
	for _, a := range args {
		if a == "-w" || a == "--write" || a == "-p" || strings.HasPrefix(a, "--load") || a == "--system" || strings.Contains(a, "=") {
			return destructive("sysctl 禁止寫入核心參數 (%s)", a)
		}
	}
	return allow()
}

var ipReadObjects = map[string]bool{
	"address": true, "addr": true, "a": true, "route": true, "r": true, "ro": true,
	"link": true, "l": true, "neigh": true, "n": true, "neighbour": true, "neighbor": true, "rule": true, "-": true,
}
var ipReadActions = map[string]bool{"show": true, "list": true, "ls": true, "lst": true, "sh": true, "s": true, "get": true}

func validateIP(args []string) PolicyDecision {
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		switch args[i] {
		case "-br", "-brief", "--brief", "-4", "-6", "-s", "-stats", "-d", "-details", "-j", "-json", "-p", "-pretty", "-c", "-color", "-o", "-oneline":
		case "-b", "-batch", "-force", "-n", "-netns":
			return deny("ip 不允許 %s", args[i])
		default:
			return deny("ip 參數 %q 不在允許清單", args[i])
		}
		i++
	}
	if i >= len(args) {
		return deny("ip 需指定物件（address / route / link / neigh / rule）")
	}
	obj := args[i]
	if !ipReadObjects[obj] {
		return deny("ip 物件 %q 不在唯讀白名單（允許 address、route、link、neigh、rule）", obj)
	}
	if i+1 < len(args) {
		act := args[i+1]
		if ipReadActions[act] {
			if act == "get" && !(obj == "route" || obj == "r" || obj == "ro") {
				return deny("ip get 僅允許 route get")
			}
			return allow()
		}
		switch act {
		case "add", "del", "delete", "change", "replace", "set", "flush", "append", "prepend", "save", "restore":
			return destructive("ip %s %s 為變更操作，禁止執行", obj, act)
		}
		// e.g. "ip addr dev eth0" style filters without explicit show
		if act == "dev" || act == "scope" || act == "table" || act == "to" || act == "up" {
			return allow()
		}
		return deny("ip %s 動作 %q 不在唯讀白名單", obj, act)
	}
	return allow()
}

var ufwMutating = map[string]bool{
	"enable": true, "disable": true, "reload": true, "reset": true, "default": true, "logging": true,
	"allow": true, "deny": true, "reject": true, "limit": true, "delete": true, "insert": true,
	"prepend": true, "route": true, "--force": true,
}

func validateUFW(args []string) PolicyDecision {
	if len(args) == 0 {
		return deny("ufw 需指定唯讀子指令（status / version / app list / show）")
	}
	sub := args[0]
	if ufwMutating[sub] {
		return destructive("ufw %s 會修改防火牆政策，禁止執行", sub)
	}
	switch sub {
	case "status":
		if len(args) == 1 || (len(args) == 2 && (args[1] == "verbose" || args[1] == "numbered")) {
			return allow()
		}
		return deny("ufw status 僅允許 verbose 或 numbered")
	case "version", "--version":
		if len(args) == 1 {
			return allow()
		}
	case "app":
		if len(args) == 2 && args[1] == "list" {
			return allow()
		}
		if len(args) == 3 && args[1] == "info" {
			return allow()
		}
		if len(args) >= 2 && args[1] == "update" {
			return destructive("ufw app update 會修改設定，禁止執行")
		}
	case "show":
		if len(args) == 2 {
			switch args[1] {
			case "raw", "builtins", "before-rules", "user-rules", "after-rules", "logging-rules", "listening", "added":
				return allow()
			}
		}
	}
	return deny("ufw 子指令 %q 不在唯讀白名單", strings.Join(args, " "))
}

func validateCrontab(args []string) PolicyDecision {
	if len(args) == 1 && args[0] == "-l" {
		return allow()
	}
	if len(args) == 3 {
		if (args[0] == "-l" && args[1] == "-u") || (args[0] == "-u" && args[2] == "-l") {
			user := args[2]
			if args[0] == "-u" {
				user = args[1]
			}
			if unixUserRe.MatchString(user) {
				return allow()
			}
		}
	}
	for _, a := range args {
		if a == "-e" || a == "-r" || a == "-i" || !strings.HasPrefix(a, "-") && len(args) == 1 {
			return destructive("crontab 僅允許 -l 列出排程，禁止編輯、刪除或安裝 (%s)", a)
		}
	}
	return deny("crontab 僅允許 crontab -l 或 crontab -l -u <user>")
}

func validatePHP(args []string) PolicyDecision {
	if len(args) == 1 {
		switch args[0] {
		case "-v", "--version", "-m", "--modules", "--ini":
			return allow()
		}
	}
	return deny("php 僅允許 -v、-m、--ini（-i 可能輸出環境變數中的機密，不開放）")
}

func validateCertbot(args []string) PolicyDecision {
	if len(args) == 1 && args[0] == "certificates" {
		return allow()
	}
	return deny("certbot 僅允許執行 certbot certificates")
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

	blockedSubstrings := []string{
		"/etc/shadow", "/etc/gshadow", "/etc/sudoers", "/.ssh/", ".ssh/", "/root/.ssh", "authorized_keys",
		".master.key", "webterm.db", "/opt/webterm", "privkey.pem", "private.key",
		"id_rsa", "id_ed25519", "id_ecdsa", "id_dsa", "/proc/self/environ", "/environ",
		".my.cnf", ".pgpass", ".netrc", ".git-credentials", "/etc/mysql/debian.cnf",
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

var systemctlReadSubs = map[string]bool{
	"status": true, "is-active": true, "is-enabled": true, "is-failed": true, "list-units": true,
	"list-unit-files": true, "list-timers": true, "list-sockets": true, "list-dependencies": true,
	"show": true, "cat": true, "is-system-running": true,
}
var systemctlMutatingSubs = map[string]bool{
	"start": true, "stop": true, "restart": true, "reload": true, "try-restart": true, "reload-or-restart": true,
	"kill": true, "enable": true, "disable": true, "mask": true, "unmask": true, "reset-failed": true,
	"daemon-reload": true, "edit": true, "set-property": true, "isolate": true, "reboot": true,
	"poweroff": true, "halt": true, "kexec": true, "suspend": true, "hibernate": true, "rescue": true,
	"emergency": true, "default": true, "link": true, "revert": true, "preset": true, "set-default": true,
	"set-environment": true, "unset-environment": true, "import-environment": true, "clean": true, "freeze": true, "thaw": true,
}

func validateSystemctlReadonly(args []string) PolicyDecision {
	if len(args) == 0 {
		return deny("systemctl 需指定唯讀子指令")
	}
	sub, _ := firstPositional(args)
	if sub == "" {
		// flags only, e.g. "systemctl --failed" or "--version"
		for _, a := range args {
			if a == "--failed" || a == "--version" || strings.HasPrefix(a, "--state=") || a == "--no-pager" || a == "--no-legend" || a == "--plain" || strings.HasPrefix(a, "--type=") || a == "--all" || a == "-a" {
				continue
			}
			return deny("systemctl 參數 %q 不在唯讀白名單內", a)
		}
		return allow()
	}
	if systemctlMutatingSubs[sub] {
		return destructive("systemctl %s 為變更操作，禁止透過唯讀 API 執行（修復請用 /api/v1/hosts/{id}/actions）", sub)
	}
	if !systemctlReadSubs[sub] {
		return deny("systemctl 子指令 %q 不在唯讀白名單內", sub)
	}
	return allow()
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
				return deny("journalctl 行數必須介於 1～500")
			}
			hasBoundedLines = true
			i++
			continue
		}
		if strings.HasPrefix(a, "--lines=") {
			n, err := strconv.Atoi(strings.TrimPrefix(a, "--lines="))
			if err != nil || n <= 0 || n > 500 {
				return deny("journalctl 行數必須介於 1～500")
			}
			hasBoundedLines = true
		}
		if strings.HasPrefix(a, "-n") && len(a) > 2 {
			n, err := strconv.Atoi(a[2:])
			if err != nil || n <= 0 || n > 500 {
				return deny("journalctl 行數必須介於 1～500")
			}
			hasBoundedLines = true
		}
		if a == "-f" || a == "--follow" {
			return deny("journalctl 禁止使用 --follow (-f)")
		}
		if strings.HasPrefix(a, "--vacuum") || a == "--rotate" || a == "--flush" || a == "--sync" || a == "--relinquish-var" || a == "--setup-keys" {
			return destructive("journalctl 禁止清理或修改日誌")
		}
	}

	if hasDiskUsage {
		return allow()
	}
	if !hasNoPager || !hasBoundedLines {
		return deny("journalctl 必須包含 --no-pager 與行數限制 (-n 1~500) 或 --disk-usage")
	}
	return allow()
}

func validateAptReadonly(args []string) PolicyDecision {
	for _, a := range args {
		switch strings.ToLower(a) {
		case "remove", "purge", "autoremove", "upgrade", "full-upgrade", "dist-upgrade", "install", "reinstall", "update", "edit-sources", "autoclean", "clean":
			return destructive("apt %s 會變更套件或系統，禁止執行", a)
		}
	}
	if len(args) == 2 && args[0] == "list" && (args[1] == "--upgradable" || args[1] == "--installed") {
		return allow()
	}
	if len(args) == 2 && args[0] == "policy" && pkgNameRe.MatchString(args[1]) {
		return allow()
	}
	return deny("apt 僅允許 apt list --upgradable、apt list --installed、apt policy <套件>")
}

var dockerMutating = map[string]bool{
	"rm": true, "rmi": true, "prune": true, "kill": true, "stop": true, "start": true, "restart": true,
	"run": true, "exec": true, "create": true, "pause": true, "unpause": true, "update": true, "rename": true,
	"commit": true, "cp": true, "build": true, "push": true, "pull": true, "load": true, "save": true,
	"import": true, "export": true, "login": true, "logout": true, "attach": true, "up": true, "down": true,
}

func validateDockerReadonly(args []string) PolicyDecision {
	if len(args) == 0 {
		return deny("docker 需指定唯讀子指令")
	}
	sub := args[0]
	if dockerMutating[sub] {
		return destructive("docker %s 為變更或執行操作，禁止透過唯讀 API 執行", sub)
	}
	for _, a := range args[1:] {
		if dockerMutating[a] && (sub == "container" || sub == "image" || sub == "system" || sub == "volume" || sub == "network" || sub == "compose" || sub == "builder") {
			return destructive("docker %s %s 為變更操作，禁止執行", sub, a)
		}
	}
	switch sub {
	case "ps", "info", "version", "images", "top", "port":
		return allow()
	case "inspect":
		return allow()
	case "container", "image", "volume", "network", "compose":
		if len(args) >= 2 && (args[1] == "ls" || args[1] == "list" || args[1] == "ps" || args[1] == "inspect") {
			return allow()
		}
		return deny("docker %s 僅允許 ls / ps / inspect", sub)
	case "system":
		if len(args) >= 2 && (args[1] == "df" || args[1] == "info") {
			return allow()
		}
		return deny("docker system 僅允許 df / info")
	case "stats":
		if _, ok := hasFlag(args[1:], "--no-stream"); ok {
			return allow()
		}
		return deny("docker stats 必須加上 --no-stream")
	case "logs":
		hasTail := false
		for i := 1; i < len(args); i++ {
			a := args[i]
			if a == "-f" || a == "--follow" {
				return deny("docker logs 禁止使用 --follow (-f)")
			}
			if a == "--tail" || a == "-n" {
				if i+1 >= len(args) {
					return PolicyDecision{false, ErrCodeInvalidRequest, "docker logs --tail 缺少行數"}
				}
				n, err := strconv.Atoi(args[i+1])
				if err != nil || n <= 0 || n > 500 {
					return deny("docker logs --tail 必須介於 1～500")
				}
				hasTail = true
				i++
			} else if strings.HasPrefix(a, "--tail=") {
				n, err := strconv.Atoi(strings.TrimPrefix(a, "--tail="))
				if err != nil || n <= 0 || n > 500 {
					return deny("docker logs --tail 必須介於 1～500")
				}
				hasTail = true
			}
		}
		if !hasTail {
			return deny("docker logs 必須加上 --tail (1~500) 限制行數")
		}
		return allow()
	default:
		return deny("docker 子指令 %q 不在唯讀白名單內", sub)
	}
}

func validateNginxReadonly(args []string) PolicyDecision {
	if len(args) == 1 && (args[0] == "-t" || args[0] == "-v" || args[0] == "-V") {
		return allow()
	}
	if len(args) == 1 && (args[0] == "-s" || strings.HasPrefix(args[0], "-s")) {
		return destructive("nginx -s 會送出控制訊號，禁止透過唯讀 API 執行")
	}
	return deny("nginx 僅允許 -t、-v 或 -V")
}

func validatePhpFpmReadonly(args []string) PolicyDecision {
	if len(args) == 1 && (args[0] == "-t" || args[0] == "-v") {
		return allow()
	}
	return deny("php-fpm 僅允許 -t 或 -v")
}

func validateOpensslReadonly(args []string) PolicyDecision {
	if len(args) < 2 || args[0] != "x509" {
		return deny("openssl 僅允許執行 openssl x509 讀取憑證資訊")
	}
	for _, a := range args[1:] {
		al := strings.ToLower(a)
		if al == "-out" || al == "-signkey" || al == "-key" || al == "-cakey" || al == "-req" {
			return deny("openssl x509 僅允許唯讀查詢，禁止寫出或讀取私鑰")
		}
	}
	return allow()
}

// FormatPOSIXArgv safely quotes each argument with POSIX single quotes so no shell interpolation occurs.
func FormatPOSIXArgv(argv []string) string {
	quoted := make([]string, len(argv))
	for i, a := range argv {
		quoted[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}

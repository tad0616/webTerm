package api

import (
	"strings"
	"testing"
)

func TestAllowlistDocExamplesMatchPolicy(t *testing.T) {
	for _, e := range allowlistDoc {
		for _, ex := range e.Examples {
			if d := ValidateReadonlyArgv(ex); !d.Allowed {
				t.Errorf("[%s] documented example %q rejected: %s %s", e.Command, strings.Join(ex, " "), d.ErrorCode, d.Reason)
			}
		}
		for _, ex := range e.Blocked {
			if d := ValidateReadonlyArgv(ex); d.Allowed {
				t.Errorf("[%s] documented blocked example %q was allowed", e.Command, strings.Join(ex, " "))
			}
		}
	}
}

func TestIssuesReadonlyCommandsNowAllowed(t *testing.T) {
	// ISSUES.md 2026-12-19 P1 observations 1–4.
	for _, argv := range [][]string{
		{"ufw", "status", "verbose"},
		{"ufw", "status"},
		{"grep", "-E", "^(A|B|C)", "/etc/ssh/sshd_config"},
		{"docker", "ps", "--format", "{{.Names}}|{{.Image}}|{{.Status}}"},
		{"hostname"},
		{"crontab", "-l"},
		{"php", "-v"},
		{"mysqld", "--version"},
		{"ip", "-brief", "address"},
		{"ip", "-brief", "route"},
		{"ip", "route"},
		{"nginx", "-v"},
		{"nginx", "-t"},
		{"/usr/sbin/nginx", "-t"},
		{"/www/server/php/82/bin/php", "-v"},
		{"grep", "-c", "$HOME;rm -rf /", "/var/log/syslog"}, // literal, not a shell
	} {
		if d := ValidateReadonlyArgv(argv); !d.Allowed {
			t.Errorf("%q should be allowed: %s %s", strings.Join(argv, " "), d.ErrorCode, d.Reason)
		}
	}
}

func TestPolicyStillBlocksMutationsAndPreviousGaps(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		code string
	}{
		{[]string{"ufw", "disable"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"ufw", "allow", "22/tcp"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"ufw", "--force", "reset"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"date", "-s", "2020-01-01"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"date", "010100002020"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"hostname", "evil"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"hostnamectl", "set-hostname", "evil"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"timedatectl", "set-time", "2020-01-01"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"mount", "-o", "remount,rw", "/"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"ss", "-K", "dst", "1.2.3.4"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"ss", "-tK"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"ip", "link", "set", "eth0", "down"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"ip", "addr", "flush", "dev", "eth0"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"crontab", "-r"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"systemctl", "restart", "nginx"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"systemctl", "--no-pager", "stop", "nginx"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"docker", "restart", "web"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"docker", "container", "rm", "web"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"docker", "exec", "web", "sh"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"sysctl", "-w", "a=b"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"sysctl", "vm.swappiness=1"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"apt", "update"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"kill", "-9", "1"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"/usr/bin/rm", "-rf", "/"}, ErrCodeDestructiveCommandBlocked},
		{[]string{"tail", "-f", "/var/log/syslog"}, ErrCodeCommandNotAllowed},
		{[]string{"tail", "-fn", "10", "/var/log/syslog"}, ErrCodeCommandNotAllowed},
		{[]string{"grep", "-r", "pass", "/etc"}, ErrCodeCommandNotAllowed},
		{[]string{"grep", "-rn", "pass", "/etc"}, ErrCodeCommandNotAllowed},
		{[]string{"bash", "-c", "id"}, ErrCodeCommandNotAllowed},
		{[]string{"awk", "BEGIN{system(\"id\")}"}, ErrCodeCommandNotAllowed},
		{[]string{"find", "/", "-delete"}, ErrCodeCommandNotAllowed},
		{[]string{"/tmp/cat", "x"}, ErrCodeCommandNotAllowed},
		{[]string{"/usr/bin/../../tmp/cat"}, ErrCodeCommandNotAllowed},
		{[]string{"uptime;id"}, ErrCodeCommandNotAllowed},
		{[]string{"ps", "aux", "|", "grep", "nginx"}, ErrCodeCommandNotAllowed},
		{[]string{"cat", "/etc/hosts\nid"}, ErrCodeCommandNotAllowed},
		{[]string{"php", "-r", "system('id');"}, ErrCodeCommandNotAllowed},
		{[]string{"php", "-i"}, ErrCodeCommandNotAllowed},
		{[]string{"mysql", "-e", "drop database x"}, ErrCodeCommandNotAllowed},
		{[]string{"vmstat", "1", "1000"}, ErrCodeCommandNotAllowed},
		{[]string{"cat", "/proc/1/environ"}, ErrCodeSensitivePathBlocked},
		{[]string{"cat", "/root/.my.cnf"}, ErrCodeSensitivePathBlocked},
		{[]string{"cat", "/etc/shadow"}, ErrCodeSensitivePathBlocked},
	} {
		d := ValidateReadonlyArgv(tc.argv)
		if d.Allowed || d.ErrorCode != tc.code {
			t.Errorf("%q: want %s, got allowed=%v code=%s (%s)", strings.Join(tc.argv, " "), tc.code, d.Allowed, d.ErrorCode, d.Reason)
		}
	}
}

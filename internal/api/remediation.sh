# WebTerm remediation script (第三期：具名寫入動作). Fixed content, embedded in
# the WebTerm binary; bump RemediationScriptVersion when it changes.
#
# Invoked by WebTerm as root (directly or via `sudo -n`):
#   sh -s -- direct <action> [args...]     short actions, output on stdout
#   sh <file> run <job_id> <action>        long actions, detached; output in <file>.log
#   sh -s -- preflight <action> [args...]  dry-run: read-only checks only, changes nothing
# Every argument has already been validated by WebTerm (enums, strict path
# rules); arguments are only ever used quoted. Nothing here deletes files,
# packages, containers or accounts. Output protocol: "@@key value" lines.
export LC_ALL=C
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
JOBDIR=/var/lib/webterm-actions

# ---------- services ----------
MGR=""; UNIT=""
resolve_service() {
  CANDS=""; INITD=""
  case "$1" in
    nginx) CANDS="nginx.service"; INITD="nginx" ;;
    php-fpm-83) CANDS="php8.3-fpm.service php-fpm-83.service"; INITD="php-fpm-83" ;;
    php-fpm-85) CANDS="php8.5-fpm.service php-fpm-85.service"; INITD="php-fpm-85" ;;
    php-fpm-86) CANDS="php8.6-fpm.service php-fpm-86.service"; INITD="php-fpm-86" ;;
    mysql) CANDS="mysql.service mysqld.service mariadb.service"; INITD="mysqld" ;;
    redis) CANDS="redis-server.service redis.service"; INITD="redis" ;;
    docker) CANDS="docker.service" ;;
    systemd-journald) CANDS="systemd-journald.service" ;;
    cron) CANDS="cron.service crond.service"; INITD="cron" ;;
    ssh) CANDS="ssh.service sshd.service" ;;
    *) return 1 ;;
  esac
  if command -v systemctl >/dev/null 2>&1; then
    for u in $CANDS; do
      if [ "$(systemctl show -p LoadState --value "$u" 2>/dev/null)" = "loaded" ]; then MGR="systemd"; UNIT="$u"; return 0; fi
    done
  fi
  if [ -n "$INITD" ] && [ -x "/etc/init.d/$INITD" ]; then MGR="initd"; UNIT="$INITD"; return 0; fi
  return 1
}

service_state() {
  if [ "$MGR" = "systemd" ]; then
    A="$(systemctl is-active "$UNIT" 2>/dev/null)"
    echo "@@result unit=$UNIT"
    echo "@@result manager=systemd"
    if [ "$A" = "active" ]; then echo "@@result active_after=true"; else echo "@@result active_after=false"; fi
    echo "@@result sub_state=$(systemctl show -p SubState --value "$UNIT" 2>/dev/null)"
  else
    echo "@@result unit=/etc/init.d/$UNIT"
    echo "@@result manager=initd"
    if "/etc/init.d/$UNIT" status >/dev/null 2>&1; then
      echo "@@result active_after=true"; echo "@@result sub_state=running"
    else
      echo "@@result active_after=false"; echo "@@result sub_state=not-running"
    fi
  fi
}

do_service() { # $1 restart|reload  $2 enum
  if ! resolve_service "$2"; then echo "@@error service_not_found"; echo "找不到服務 $2（systemd unit 或 /etc/init.d 腳本）"; return 3; fi
  case "$2" in
    nginx)
      N="$(command -v nginx 2>/dev/null)"; [ -z "$N" ] && [ -x /www/server/nginx/sbin/nginx ] && N=/www/server/nginx/sbin/nginx
      if [ -n "$N" ] && ! "$N" -t; then echo "@@error precheck_failed"; return 4; fi ;;
  esac
  if [ "$MGR" = "systemd" ]; then systemctl "$1" "$UNIT"; RC=$?; else "/etc/init.d/$UNIT" "$1"; RC=$?; fi
  sleep 2
  service_state
  return $RC
}

# ---------- move-file ----------
do_move() { # $1 src $2 dst (already validated by WebTerm; re-checked here)
  SRC="$1"; DST="$2"; DPARENT="$(dirname -- "$DST")"
  if [ ! -e "$SRC" ] && [ ! -L "$SRC" ]; then echo "@@error src_not_found"; return 3; fi
  if [ -L "$SRC" ] || [ ! -f "$SRC" ]; then echo "@@error src_not_regular_file"; return 3; fi
  if [ ! -d "$DPARENT" ]; then echo "@@error dst_parent_missing"; return 3; fi
  if [ -e "$DST" ] || [ -L "$DST" ]; then echo "@@error dst_exists"; return 3; fi
  if [ "$(stat -c %d -- "$SRC")" != "$(stat -c %d -- "$DPARENT")" ]; then echo "@@error cross_filesystem"; return 3; fi
  mv -n -T -- "$SRC" "$DST"; RC=$?
  echo "@@result src=$SRC"
  echo "@@result dst=$DST"
  if [ "$RC" = "0" ] && [ -f "$DST" ] && [ ! -e "$SRC" ]; then echo "@@result moved=true"; return 0; fi
  echo "@@result moved=false"; return 1
}

# ---------- apt ----------
apt_common_result() {
  if [ -e /var/run/reboot-required ]; then echo "@@result reboot_required=true"; else echo "@@result reboot_required=false"; fi
  echo "@@result kernel_running=$(uname -r)"
  dpkg-query -W -f='${Status} ${Package}\n' 'linux-image-[0-9]*' 2>/dev/null | awk '$3=="installed"{print "@@result kernel_installed=" $4}'
}

do_apt_update() {
  apt-get -o DPkg::Lock::Timeout=300 update; RC=$?
  return $RC
}

do_apt_upgrade() {
  DEBIAN_FRONTEND=noninteractive apt-get -y -o Dpkg::Options::=--force-confold -o DPkg::Lock::Timeout=300 upgrade; RC=$?
  return $RC
}

# ---------- preflight (dry-run; read-only, changes nothing) ----------
apt_busy() {
  P="$(pgrep -x -l 'apt-get|apt|dpkg|unattended-upgr|aptitude' 2>/dev/null | head -n 5 | tr '\n' ' ')"
  if [ -n "$P" ]; then echo "@@result apt_processes=$P"; echo "@@error apt_locked"; return 1; fi
  echo "@@result apt_processes="
  return 0
}

preflight() {
  A="$1"; shift
  case "$A" in
    service-restart|service-reload)
      if ! resolve_service "$1"; then echo "@@error service_not_found"; return 3; fi
      if [ "$MGR" = "systemd" ]; then
        echo "@@result unit=$UNIT"; echo "@@result manager=systemd"
        echo "@@result active_now=$(systemctl is-active "$UNIT" 2>/dev/null)"
        echo "@@result sub_state=$(systemctl show -p SubState --value "$UNIT" 2>/dev/null)"
        if [ "$A" = "service-reload" ]; then
          CR="$(systemctl show -p CanReload --value "$UNIT" 2>/dev/null)"
          echo "@@result can_reload=$CR"
          [ "$CR" = "no" ] && echo "@@error reload_not_supported"
        fi
      else
        echo "@@result unit=/etc/init.d/$UNIT"; echo "@@result manager=initd"
        if "/etc/init.d/$UNIT" status >/dev/null 2>&1; then echo "@@result active_now=active"; else echo "@@result active_now=inactive"; fi
      fi
      case "$1" in
        nginx)
          N="$(command -v nginx 2>/dev/null)"; [ -z "$N" ] && [ -x /www/server/nginx/sbin/nginx ] && N=/www/server/nginx/sbin/nginx
          if [ -n "$N" ]; then
            if "$N" -t; then echo "@@result config_test=ok"; else echo "@@result config_test=failed"; echo "@@error precheck_failed"; fi
          fi ;;
        ssh)
          if command -v sshd >/dev/null 2>&1; then
            if sshd -t; then echo "@@result config_test=ok"; else echo "@@result config_test=failed"; echo "@@error precheck_failed"; fi
          fi ;;
      esac
      return 0 ;;
    move-file)
      SRC="$1"; DST="$2"; DPARENT="$(dirname -- "$DST")"
      if [ ! -e "$SRC" ] && [ ! -L "$SRC" ]; then echo "@@error src_not_found"; return 3; fi
      if [ -L "$SRC" ] || [ ! -f "$SRC" ]; then echo "@@error src_not_regular_file"; return 3; fi
      if [ ! -d "$DPARENT" ]; then echo "@@error dst_parent_missing"; return 3; fi
      if [ -e "$DST" ] || [ -L "$DST" ]; then echo "@@error dst_exists"; return 3; fi
      if [ "$(stat -c %d -- "$SRC")" != "$(stat -c %d -- "$DPARENT")" ]; then echo "@@error cross_filesystem"; return 3; fi
      echo "@@result src=$SRC"; echo "@@result dst=$DST"
      echo "@@result src_bytes=$(stat -c %s -- "$SRC")"
      echo "@@result would_move=true"
      return 0 ;;
    logrotate-debug)
      if command -v logrotate >/dev/null 2>&1; then echo "@@result logrotate=$(command -v logrotate)"; else echo "@@error logrotate_missing"; fi
      return 0 ;;
    reboot)
      echo "@@result boot_id=$(cat /proc/sys/kernel/random/boot_id 2>/dev/null)"
      echo "@@result kernel_running=$(uname -r)"
      echo "@@result uptime_sec=$(cut -d. -f1 /proc/uptime 2>/dev/null)"
      echo "@@result logged_in_users=$(who 2>/dev/null | wc -l)"
      if [ -e /var/run/reboot-required ]; then echo "@@result reboot_required=true"; else echo "@@result reboot_required=false"; fi
      apt_busy
      return 0 ;;
    apt-update)
      apt_busy
      echo "@@result var_free_kb=$(df -Pk /var/lib/apt 2>/dev/null | awk 'NR==2{print $4}')"
      return 0 ;;
    apt-upgrade)
      apt_busy
      echo "@@result var_free_kb=$(df -Pk /var/cache/apt 2>/dev/null | awk 'NR==2{print $4}')"
      AUD="$(dpkg --audit 2>&1 | grep -v '^[[:space:]]*$' | head -n 20)"
      if [ -n "$AUD" ]; then echo "@@result dpkg_audit_clean=false"; printf '%s\n' "$AUD" | sed 's/^/@@dpkg_audit /'; else echo "@@result dpkg_audit_clean=true"; fi
      # Simulation only (-s): uses the current package lists, takes no lock, installs nothing.
      SIM="$(apt-get -s -o Debug::NoLocking=1 upgrade 2>&1)"
      echo "@@result simulate_summary=$(printf '%s\n' "$SIM" | grep -E '^[0-9]+ upgraded, [0-9]+ newly installed' | tail -n 1)"
      printf '%s\n' "$SIM" | grep '^Inst ' | head -n 200 | awk '{print "@@would_upgrade " $2}'
      printf '%s\n' "$SIM" | grep '^Remv ' | head -n 50 | awk '{print "@@would_remove " $2}'
      printf '%s\n' "$SIM" | grep -qE '^Remv ' && echo "@@error packages_removed"
      return 0 ;;
    *) echo "@@error unknown_action"; return 2 ;;
  esac
}

# ---------- dispatch ----------
MODE="$1"; shift
case "$MODE" in
  direct)
    ACTION="$1"; shift
    case "$ACTION" in
      service-restart) do_service restart "$1"; RC=$? ;;
      service-reload) do_service reload "$1"; RC=$? ;;
      move-file) do_move "$1" "$2"; RC=$? ;;
      logrotate-debug)
        OUT="$(logrotate --debug /etc/logrotate.conf 2>&1)"; RC=$?
        printf '%s\n' "$OUT" | grep -i 'error' | head -n 200 | sed 's/^/@@logrotate_error /'
        printf '%s\n' "$OUT" | tail -n 40 ;;
      reboot)
        DELAY="$1"
        case "$DELAY" in ''|*[!0-9]*) echo "@@error invalid_delay"; echo "@@exit 2"; exit 0 ;; esac
        echo "@@result boot_id_before=$(cat /proc/sys/kernel/random/boot_id 2>/dev/null)"
        echo "@@result kernel_before=$(uname -r)"
        # Detached so this SSH session returns before the machine goes down.
        setsid nohup sh -c "sleep $((DELAY + 2)); systemctl reboot || /sbin/shutdown -r now" >/dev/null 2>&1 < /dev/null &
        echo "@@issued"; RC=0 ;;
      probe)
        echo "@@result boot_id=$(cat /proc/sys/kernel/random/boot_id 2>/dev/null)"
        echo "@@result kernel_running=$(uname -r)"; RC=0 ;;
      dpkg-audit)
        OUT="$(dpkg --audit 2>&1)"; RC=$?
        printf '%s\n' "$OUT" | grep -v '^[[:space:]]*$' | head -n 100 | sed 's/^/@@dpkg_audit /'
        pgrep -x -l 'apt-get|apt|dpkg|unattended-upgr' 2>/dev/null | sed 's/^/@@apt_process /' ;;
      *) echo "@@error unknown_action"; RC=2 ;;
    esac
    echo "@@exit $RC"
    exit 0 ;;
  preflight)
    preflight "$@"; RC=$?
    echo "@@exit $RC"
    exit 0 ;;
  run)
    JOB="$1"; ACTION="$2"
    exec > "$JOBDIR/$JOB.log" 2>&1 < /dev/null
    echo $$ > "$JOBDIR/$JOB.pid"
    echo "@@started $(date -u +%Y-%m-%dT%H:%M:%SZ) pid=$$"
    case "$ACTION" in
      apt-update) do_apt_update; RC=$? ;;
      apt-upgrade) do_apt_upgrade; RC=$? ;;
      *) echo "@@error unknown_action"; RC=2 ;;
    esac
    # Summaries are printed last so they are always inside the 8 KB tail WebTerm reads.
    if [ "$ACTION" = "apt-upgrade" ]; then
      echo "@@result apt_summary=$(grep -E '^[0-9]+ upgraded, [0-9]+ newly installed' "$JOBDIR/$JOB.log" | tail -n 1)"
    fi
    if [ "$ACTION" = "apt-update" ]; then
      echo "@@result apt_errors=$(grep -cE '^(E:|Err:)' "$JOBDIR/$JOB.log")"
      echo "@@result apt_warnings=$(grep -cE '^W:' "$JOBDIR/$JOB.log")"
    fi
    apt_common_result
    echo "@@exit $RC"
    echo "$RC" > "$JOBDIR/$JOB.rc"
    exit 0 ;;
esac
echo "@@error unknown_mode"
exit 0

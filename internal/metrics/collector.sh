# WebTerm metrics collector (read-only). Version is reported by the server as
# metrics.CollectorVersion; bump it whenever this file changes.
#
# Contract:
#   * Fixed content, embedded in the WebTerm binary; fed to `sh -s` over SSH stdin.
#     No value from API requests is ever concatenated into it.
#   * Reads /proc and runs read-only status commands only. Writes no files,
#     sleeps nowhere (CPU / per-process deltas are computed server-side from the
#     previous round's snapshot).
#   * Output: sections introduced by "@@<name>" lines, parsed by parse.go.
export LC_ALL=C
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH
TO=""
command -v timeout >/dev/null 2>&1 && TO="timeout 5"

echo "@@format 1"
echo "@@self"; echo "$$"
echo "@@hostname"; cat /proc/sys/kernel/hostname 2>/dev/null
echo "@@uptime"; cat /proc/uptime 2>/dev/null
echo "@@nproc"; grep -c '^processor' /proc/cpuinfo 2>/dev/null
echo "@@sysconf"; echo "clk_tck $(getconf CLK_TCK 2>/dev/null)"; echo "pagesize $(getconf PAGESIZE 2>/dev/null)"
echo "@@loadavg"; cat /proc/loadavg 2>/dev/null
echo "@@stat"; head -n 1 /proc/stat 2>/dev/null
echo "@@meminfo"; grep -E '^(MemTotal|MemAvailable|MemFree|Buffers|Cached|SwapTotal|SwapFree):' /proc/meminfo 2>/dev/null
echo "@@psi_cpu"; cat /proc/pressure/cpu 2>/dev/null
echo "@@psi_io"; cat /proc/pressure/io 2>/dev/null
echo "@@psi_memory"; cat /proc/pressure/memory 2>/dev/null
echo "@@df"; $TO df -P -T -k 2>/dev/null
echo "@@route"; cat /proc/net/route 2>/dev/null
echo "@@netdev"; cat /proc/net/dev 2>/dev/null
echo "@@tcp_established"
TCPF=""; for f in /proc/net/tcp /proc/net/tcp6; do [ -r "$f" ] && TCPF="$TCPF $f"; done
[ -n "$TCPF" ] && awk 'FNR>1 && $4=="01"{n++} END{print n+0}' $TCPF 2>/dev/null
echo "@@reboot_required"; if [ -e /var/run/reboot-required ]; then echo 1; else echo 0; fi
if command -v systemctl >/dev/null 2>&1; then
  echo "@@failed_units"; $TO systemctl list-units --state=failed --no-legend --plain --no-pager 2>/dev/null | awk '{print $1}'
  echo "@@units"; $TO systemctl show -p Id -p LoadState -p ActiveState nginx.service mysql.service mysqld.service mariadb.service redis-server.service redis.service docker.service 2>/dev/null
  echo "@@php_units"; $TO systemctl list-units --all --type=service --no-legend --plain --no-pager 'php*fpm*' 2>/dev/null | awk '{print $1, $2, $3}'
fi
echo "@@procs"
for p in nginx mysqld mariadbd redis-server dockerd; do n=$(pgrep -x -c "$p" 2>/dev/null); echo "$p ${n:-0}"; done
n=$(pgrep -c '^php-fpm' 2>/dev/null); echo "php-fpm ${n:-0}"
echo "@@php_masters"; ps -eo args= 2>/dev/null | grep '^php-fpm: master process' | sed -n 's/.*(\(.*\)).*/\1/p'
echo "@@bins"
for b in nginx mysqld mariadbd redis-server dockerd; do
  if command -v "$b" >/dev/null 2>&1; then echo "$b 1"; else echo "$b 0"; fi
done
for f in /www/server/nginx/sbin/nginx /www/server/mysql/bin/mysqld /www/server/redis/src/redis-server; do
  [ -x "$f" ] && echo "$(basename "$f") 1"
done
ls /usr/sbin/php-fpm* /www/server/php/*/sbin/php-fpm >/dev/null 2>&1 && echo "php-fpm 1"
echo "@@procstat"; cat /proc/[0-9]*/stat 2>/dev/null | cut -d' ' -f1-30
echo "@@end"
exit 0

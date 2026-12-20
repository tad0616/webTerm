# WebTerm Remediation Actions API（第三期：具名寫入動作）實作說明

對應規格：「WebTerm Remediation Actions API 規格（第三期）」，含 2026-12-20 規格異動（§6 L3 採維護窗口，已定案）。
本文件是規格要求的實作說明與 §8 自測回報。可機器讀取的規格見 `GET /api/v1/openapi.json`（1.2.0）與 `GET /api/v1/actions`。

> 取代關係：前一輪在 AUTOMATION-API.md 中提的 `service.restart` 等動作（Idempotency-Key 標頭、同步回應、環境變數開關）已由本期設計完全取代，程式已移除，不保留兩套。

## 1. 部署後要做的事

1. 重新建置並重啟 WebTerm；資料表 `action_jobs`、`remediation_settings` 會自動建立。
2. **修復動作預設是停用的**：到「帳號與安全設定 → 修復動作」勾選「允許 API 執行修復動作」。
3. 在同一頁設定 L3 維護窗口（可多組星期/時段，Asia/Taipei）。沒設窗口時，reboot 與 ssh/mysql/docker 重啟一律拒絕。
4. Muse 的金鑰「主機王巡檢用」已有 `exec:remediate`，不需換金鑰。
5. 主機上的登入帳號需為 root，或有免密碼 sudo；否則 job 會以 `permission_denied` 失敗。

## 2. 動作清單（actions_version `2026.12.20-r3.1`）

| 動作 | 參數 | 主機端固定行為 | 類型 / timeout | 風險 |
|---|---|---|---|---|
| `apt-update` | 無 | `apt-get -o DPkg::Lock::Timeout=300 update` | job 300 s | L1 |
| `apt-upgrade` | `mode`: `upgrade`（唯一允許值） | `DEBIAN_FRONTEND=noninteractive apt-get -y -o Dpkg::Options::=--force-confold -o DPkg::Lock::Timeout=300 upgrade`（不做 full-upgrade / autoremove） | job 1800 s | L2 |
| `reboot` | `delay_sec` 0–300 | `sleep delay+2; systemctl reboot`（背景執行，讓 SSH 先正常返回）；之後監測主機恢復 | job，恢復監測 20 分鐘 | L3 |
| `service-restart` | `unit` enum | systemd unit；若沒有，改用寶塔 `/etc/init.d/<name>`；nginx 先跑 `nginx -t` | 同步 120 s | L2；ssh/mysql/docker 為 L3 |
| `service-reload` | `unit` enum | 同上（reload） | 同步 60 s | L1 |
| `move-file` | `src`、`dst` | 不覆寫、不跨檔案系統的 `mv`，見 §4 | 同步 60 s | L1 |
| `logrotate-debug` | 無 | `logrotate --debug /etc/logrotate.conf`，回傳 error 行（不會輪替） | 同步 60 s | L1（唯讀） |

### service enum 對映

依主機實況，先找 systemd unit，再找 init.d 腳本：

| enum | systemd unit（依序嘗試） | /etc/init.d 腳本 |
|---|---|---|
| `nginx` | nginx.service | nginx |
| `php-fpm-83` | php8.3-fpm.service、php-fpm-83.service | php-fpm-83（寶塔） |
| `php-fpm-85` | php8.5-fpm.service、php-fpm-85.service | php-fpm-85（寶塔） |
| `php-fpm-86` | php8.6-fpm.service、php-fpm-86.service | php-fpm-86（寶塔） |
| `mysql` | mysql、mysqld、mariadb | mysqld（寶塔） |
| `redis` | redis-server、redis | redis |
| `docker` | docker | — |
| `systemd-journald` | systemd-journald | — |
| `cron` | cron、crond | cron |
| `ssh` | ssh、sshd | — |

### 結構化結果（`result`）

- **apt-upgrade**：`upgraded`、`newly_installed`、`removed`、`not_upgraded`、`reboot_required`、`kernel_running`、`kernels_installed`。
  - 數字取自 apt 的 summary 行（例如「3 upgraded, 0 newly installed, 0 to remove and 2 not upgraded.」）。
  - `removed` 不是 0 時，job 會加上 `warnings` 與 `error_code: packages_removed`，`result.warning` 也會說明。
- **apt-update**：`errors`、`warnings`、`reboot_required`、`kernel_running`、`kernels_installed`。
- **reboot**：`reboot_issued_at`、`host_recovered_at`、`downtime_sec`、`kernel_running`、`kernel_before`、`delay_sec`。
- **service-restart / service-reload**：`unit`、`manager`（systemd/initd）、`active_after`、`sub_state`。
- **move-file**：`src`、`dst`、`moved`。
- **logrotate-debug**：`error_count`、`errors[]`。logrotate 回報設定錯誤只是「發現問題」，job 本身仍是 succeeded。

## 3. API

| 端點 | 說明 |
|---|---|
| `POST /api/v1/hosts/{id}/actions[?wait_sec=0–60]` | Body：`{action, params, idempotency_key, reason}`。新建回 202，回應帶 `job_id`、`status`（queued/running）。`wait_sec` 內完成則回 200 與完整結果 |
| `GET /api/v1/jobs/{job_id}` | `act_…` 為 action job，`job_…` 為唯讀 async exec job。回傳 status、時間軸、exit_code、`output_tail`（最後 8 KB，含 `output_truncated`）、`error_code`、`host_recovered_at`、`result`、`warnings` |
| `GET /api/v1/hosts/{id}/jobs?limit=20` | 該主機最近的 job（同 endpoint 的所有項目） |
| `GET /api/v1/actions` | 動作清單、參數 schema、service enum、風險等級、限制、維護窗口、下一個窗口時間、`actions_version` |

- **`reason`**：必填，1–500 字。
- **`idempotency_key`**：必填，最多 128 字元。
  - 同一個 key 再送，回傳同一個 job（`replayed: true`、標頭 `Idempotent-Replayed: true`），絕不重跑。
  - 同一個 key 但主機、動作或參數不同，回 422 `idempotency_key_reused`。
  - 為了相容，也接受 `Idempotency-Key` 標頭。

## 3.1 dry-run（待修改清單第 3 項，r3.1）

在同一個端點加 `"dry_run": true`：

```json
POST /api/v1/hosts/{id}/actions
{"action": "apt-upgrade", "params": {}, "reason": "確認本週升級範圍", "dry_run": true}
```

- 一律回 200（結構 `ActionDryRun`），**不建立 job、不改主機、不佔每分鐘 job 配額**；不需要 `idempotency_key`。
- 照常驗證：`reason` 必填、參數驗證、Token 群組範圍、排除清單（這些不合格仍回 400／403）。
- `would_execute`：現在送出真正的請求會不會被擋。`blocked_by` 列出所有會擋下的原因：`actions_disabled`（kill switch 關閉時 dry-run 仍可用）、`outside_maintenance_window`（附下一個窗口）、`host_busy`、`rate_limited`、`host_unreachable`，以及主機預檢的錯誤碼。
- `preflight`：在主機上以 `remediation.sh preflight` 做唯讀檢查：
  - service-restart / reload：解析出的 unit、目前狀態、是否支援 reload、`nginx -t` / `sshd -t`。
  - move-file：與實際搬移相同的五項檢查（不執行 mv），附來源大小。
  - apt-upgrade：apt/dpkg 是否在跑、/var 剩餘空間、`dpkg --audit`、`apt-get -s upgrade` 模擬結果（`would_upgrade[]`、`would_remove[]`；會移除套件時列為 `packages_removed`）。模擬只用主機現有的套件清單，不更新、不鎖定、不安裝。
  - apt-update：apt/dpkg 是否在跑、剩餘空間。
  - reboot：boot_id、核心版本、uptime、目前登入人數、是否 reboot-required、apt 是否在跑。
- 每次 dry-run 都寫一筆 audit：`dry-run action <動作> params=… reason=… would_execute=… blocked_by=…`。
- 實際執行時主機狀態可能已改變，dry-run 結果只代表當下。

## 4. 安全護欄

- **身分與範圍**：需 `exec:remediate`，主機須在 Token 分組內。排除清單（與 metrics 共用同一份設定，預設 .199、.51、.53）回 403 `host_excluded`，不建立 job。
- **參數**：enum 與型別嚴格驗證，未知參數一律拒絕（400 `invalid_params`）。
- **move-file 路徑**（照 §5 建議的限縮版）：
  - src 只允許 `/etc/logrotate.d/*.bak-*`、`/etc/nginx/…`、`/www/server/…`。
  - dst 只允許 `/root/…`，且不可是 `/root/.*` 隱藏路徑。
  - 必須是絕對路徑，不可含 `.` 或 `..`，不可有空白、引號、萬用字元；沿用唯讀 exec 的敏感路徑規則（私鑰、.env、shadow…）。
  - 主機端會再檢查一次：src 必須是一般檔案（不能是 symlink）、dst 父目錄存在、dst 不存在、同一檔案系統（不會自動改成複製加刪除）。最後用 `mv -n -T`，絕不覆寫。
  - 主機端拒絕時，job 為 failed，`error_code` 為 `src_not_found` / `src_not_regular_file` / `dst_parent_missing` / `dst_exists` / `cross_filesystem`，檔案不會被動到。
- **不刪除**：沒有任何動作會刪除檔案、套件、容器或帳號。apt 固定不帶 autoremove。
- **併發與速率**：
  - 每台主機（endpoint）同時只能有 1 個寫入 job，第二個回 409 `host_busy`（附正在執行的 job_id）。logrotate-debug 是唯讀，不受此限。
  - 全域最多 2 個寫入 job 同時執行，其餘排隊（`queued`）。
  - 每個 Token 每分鐘最多建立 10 個 job，超過回 429 `rate_limited`，帶 `Retry-After` 與 `X-RateLimit-*` 標頭。
  - 每分鐘配額（`rate_limited`）與同時進行數（`concurrency_limited`）是不同錯誤碼；全部限制整理在 OpenAPI 的 `x-webterm-limits`。
- **長時間 apt 與中斷**：
  - apt 以 systemd-run（沒有 systemd 時用 setsid+nohup）在主機背景執行，輸出寫在主機的 `/var/lib/webterm-actions/<job_id>.log`（同目錄還有 .sh/.pid/.rc，權限 700）。WebTerm 只是定期以 SSH 讀取狀態。
  - SSH 斷線、WebTerm 逾時或 WebTerm 重啟，都不會中止 dpkg。
  - 逾時時 job 標 `timed_out`，並附 `dpkg --audit` 結果、仍在執行的 apt/dpkg 程序，以及 `remote_process: still_running`。
  - WebTerm 重啟時，未完成的 job 標 `failed` + `error_code: server_restarted`，不會自動重跑。主機上的實際結果仍保留在上述 log。
- **稽核**：
  - 每個 job 一列 `action_jobs`：token、主機、動作、參數、reason、idempotency_key、來源 IP、建立／開始／結束時間、exit_code、output_tail、result。結束後只有 `host_recovered_at` 可能再補記，其他欄位不再更改。
  - 另在 `api_audit_logs` 記錄建立、拒絕（含原因碼）、完成。
  - UI「修復動作」分頁可唯讀查詢。
- **Kill switch**：UI 一鍵停用，之後所有 POST 回 503 `actions_disabled`；唯讀 exec 與 metrics 不受影響。

## 5. 風險分級與維護窗口（§6，2026-12-20 定案）

- L1：apt-update、logrotate-debug、service-reload、move-file。
- L2：apt-upgrade、service-restart（一般 unit）。
- L3：reboot，以及 service-restart 的 ssh、mysql、docker。
- **L3 只能在維護窗口內執行**：
  - 窗口在 UI 設定，可設多組星期與時段，一律以 Asia/Taipei 判斷，與伺服器時區無關。
  - 結束時間早於開始時間代表跨午夜。
  - 窗口外回 403 `outside_maintenance_window`，`error.details` 附 `next_window_start`、`next_window_end`、`timezone`，訊息中也寫明下一個窗口。沒設任何窗口時 `next_window_start` 為 null。
- `l3_mode` 只接受 `maintenance_window`。UI 二次批准（pending_approval）本期不做；狀態 `rejected` 為它預留。

## 6. 與 metrics 的整合（§7）

- reboot job 從建立到結束後 5 分鐘內，該主機標為維護中。
- 維護中 collector 照常收集，但**不產生也不解除告警**，所以不會誤報 `host_unreachable`。
- `/api/v1/metrics` 會帶 `maintenance: true` 與 `maintenance_reason`；health 端點計算 stale 時不算維護中的主機。
- 唯讀 exec allowlist、metrics 收集與告警規則本身都未更動。

## 7. §8 驗收自測（2026-12-20）

- **測試方式**：
  - 單元測試：用模擬主機，跑 `go test -race ./...` 全數通過。
  - 真實 OpenSSH 整合測試：以 root 登入一台拋棄式測試主機。主機上放了**假的** `/usr/local/sbin/apt-get` 與假的 `/etc/init.d/cron`，不會動到真的套件。
  - 端對端：編譯好的 WebTerm 執行檔加瀏覽器 UI。
- **尚未在校網正式主機上跑過。**

| # | 項目 | 結果 |
|---|---|---|
| 1 | `GET /api/v1/actions` 清單與版本；無 `exec:remediate` → 403 | ✅ |
| 2 | 排除清單主機 → 403 `host_excluded`，未建立 job | ✅ 單元與端對端都驗證 job 數為 0 |
| 3 | apt-upgrade 非同步完成、數字一致、removed=0、同 key 不重跑 | ✅ 真實 SSH：job 在背景執行，SSH session 結束後仍繼續。result 為 upgraded=3、removed=0、not_upgraded=2，與假 apt 輸出一致；輸出超過 8 KB 時有截斷標記；同 key 重送回同一 job，沒有再執行。另測 removed=2 會產生警告 |
| 4 | 同主機第二個寫入 job → 409 `host_busy` | ✅ 唯讀的 logrotate-debug 不受影響；全域併發 2 時第 3 個 job 排隊 |
| 5 | reboot 記錄 issued/recovered/downtime；不恢復 → failed | ⚠️ 只用模擬主機驗證：恢復時 boot_id 改變，記錄 downtime 與 kernel；縮短監測時間後正確標 `failed`/`host_not_recovered`；主機之後恢復會補記 `host_recovered_at`，狀態維持 failed；重開期間不產生告警。**真正的 reboot 只能在正式環境驗證**，建議第一次在維護窗口內挑一台寶塔主機，以 `delay_sec: 60` 試跑 |
| 6 | move-file 合法成功；dst 已存在、`..`、敏感路徑、跨檔案系統都被拒且檔案未動 | ✅ 真實 SSH：成功搬移；`dst_exists`、`cross_filesystem`（src 在 tmpfs）、`src_not_found` 都失敗且檔案原封不動；`..`、敏感路徑、範圍外路徑在 API 層就回 400 |
| 7 | 白名單外 unit 被拒；白名單內回 active_after | ✅ `bt`、注入字串回 400；cron 走 init.d 路徑，回 `active_after: true` |
| 8 | Kill switch 開 → 503，唯讀 exec 與 metrics 不受影響 | ✅ 預設即為停用，啟用前回 503，同時唯讀 exec 回 200 |
| 9 | 稽核看得到每一筆，含 reason 與來源 IP | ✅ `action_jobs`、`api_audit_logs`、UI 分頁都看得到 |
| 10 | 窗口外 L3 → 403 | ✅ reboot、ssh/mysql 重啟回 403 並附下一個窗口時間；nginx 重啟（L2）不受限；跨午夜與時區換算另有測試 |

另外驗證：apt 逾時後不中止程序（假 apt 仍在執行），並附 `dpkg --audit` 結果；非 root 且沒有 sudo 時回 `permission_denied`；WebTerm 重啟後未完成的 job 標 `server_restarted`。

## 8. §9 其餘待確認事項的預設值

| 項目 | 預設值 | 如何調整 |
|---|---|---|
| move-file 路徑範圍 | §5 建議的限縮版 | 放寬需改程式（`validateMoveParams`），並更新 actions_version |
| service 白名單 | 照規格清單，未加 `bt` 面板服務 | 要加入需改 `serviceEnum` 與 `remediation.sh` 的對映 |
| 併發與速率 | 全域 2、每台主機 1、每 Token 每分鐘 10 個 job | 前兩項與重開機恢復監測時間可用 `PUT /api/remediation/settings` 調整 |

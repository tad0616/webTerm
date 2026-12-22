# WebTerm Metrics API（第二期：即時監測）實作說明

對應規格：「WebTerm Metrics API 規格（第二期：即時監測）」。本文件是規格要求的「實作說明」與 §9 自測回報。

## 1. 架構摘要

```
WebTerm 主程式
 ├─ internal/metrics   collector（排程、SSH 連線池、唯讀腳本、解析、告警引擎）
 │    └─ collector.sh  固定唯讀收集腳本（go:embed 內嵌，版本 = collector_version）
 ├─ internal/store/metrics.go  metrics_* 資料表、歷史查詢、彙總與保留
 └─ internal/api/v1_metrics.go  /api/v1/metrics*、/api/v1/alerts、管理端設定 API
```

- 啟動時 `main.go` 呼叫 `Init()` + `Start()`；關閉時 `Stop()` 等待進行中的收集並關閉所有 SSH 連線。
- 設 `WEBTERM_METRICS_DISABLED=true` 可不啟動 collector（開發或除錯用）。也可在 UI「安全設定 → 即時監測」取消勾選「啟用」。
- 查詢 API 只讀 WebTerm 自己的 DB／記憶體快取，**不會**連線到主機。

## 2. 監測範圍與設定

設定存在 `metrics_settings` 表（單列 JSON），UI：「帳號與安全設定 → 即時監測」，或 `GET/PUT /api/metrics/settings`（需瀏覽器登入 session，Bearer Token 不能改設定）。

| 設定 | 預設值 | 說明 |
|---|---|---|
| `monitored_groups` | `["tn"]` | 監測分組（前綴比對，`tn` 涵蓋 `tn / bt / 74` 等子分組） |
| `fast_groups` | `["tn/集中式"]` | 高頻分組，每 `fast_interval_sec`（30 秒）收集 |
| `normal_interval_sec` | 60 | 其他主機（寶塔 8 台、OMV）收集週期 |
| `excluded_addresses` | 空白；或取自環境變數 `WEBTERM_METRICS_EXCLUDE`（逗號／空白分隔） | 排除清單，可填 IP（所有埠）或 `IP:port`；實際位址**不寫在程式碼**，在 UI 設定後存在資料庫。修復動作共用同一份清單 |
| `concurrency` / `timeout_sec` | 3 / 10 | 同時收集台數、單台逾時 |
| `backoff_after_failures` / `backoff_interval_sec` | 3 / 300 | 連續失敗 3 次後改每 5 分鐘試一次 |
| `raw_retention_days` / `rollup_retention_days` | 7 / 30 | 原始資料 7 天；5 分鐘彙總 30 天 |
| `alerts.*` | §7 草案 | 門檻、持續秒數、遲滯比例，見 §6 |

**endpoint 去重**：以 `endpoint_key`（`小寫位址:埠`，與 v1 hosts API 相同）合併。同一 endpoint 有多個 WebTerm 項目時（例如 .74 有 13 個網站項目），使用「分組層級最淺、ID 最小」的項目之帳密連線（例如 `74寶塔`，而非 `tn / bt / 74` 底下的網站帳號）。API 回應的 `host_id` 是該項目，`host_ids` 列出所有共用此 endpoint 的項目；用任一 id 查 `/hosts/{id}/metrics` 都得到同一份資料。

以 2026-12-20 的主機表驗證：`tn` 範圍去重並排除三台後恰為 **18 個 endpoint**（集中式 9 台 30 秒、寶塔 8 台 + OMV 60 秒），`.88` 由 `192.0.2.88-matrix` 代表。

## 3. Collector

- **單一固定腳本**：`internal/metrics/collector.sh`，經 SSH stdin 送進 `/bin/sh -s` 執行；沒有任何 API 參數會被拼進腳本或指令。主機清單、位址、帳號只來自 WebTerm 既有資料。
- **唯讀**：只讀 `/proc/*`、執行 `df`、`systemctl show/list-units`、`pgrep`、`ps`、`getconf`；**不在主機寫入任何檔案、不 sleep**。單元測試 `TestCollectorScriptIsReadOnly` 會擋下重導寫檔、`rm`、`kill`、`systemctl start/stop/restart`、`sleep` 等字樣。
  - 唯一的副作用是 SSH 登入本身會讓 sshd 寫 auth log（與 v1 exec 相同）；因為連線重用，每台每次連線只登入一次，而不是每輪一次。
- **主機負載**：實測單輪腳本約 0.07 秒 CPU（遠低於 1 秒上限），輸出約 13 KB。`df` 以 `timeout 5` 包住，避免 NFS 卡住拖住整輪。
- **SSH 連線重用**：每個 endpoint 保持一條持久 SSH 連線，每輪只開一個新 session（channel）。實測首輪 ~210 ms（含握手），之後每輪 ~70 ms。連線失效時自動重連一次；主機帳密在 WebTerm 被修改後會自動改用新連線。
- **逾時**：單台 10 秒（含 TCP 連線、SSH 握手與認證、腳本執行）。順手修正 `internal/ssh/client.go`：原本 `ClientConfig.Timeout` 只限制 TCP 連線，SSH 握手卡住時可能無限等待；現在握手也受同一逾時限制（對終端機、SFTP、v1 exec 一樣有益）。
- **CPU / iowait / 單一程序 CPU%**：用上一輪 `/proc/stat` 與 `/proc/[pid]/stat` 快照算差值，間隔即收集週期。第一輪 `cpu_pct`、`iowait_pct` 為 `null`。CPU 快照存在 `metrics_latest`，WebTerm 重啟後不會遺失；單一程序快照只在記憶體，重啟後第一輪 `top_processes` 以程序生命期平均計算。
- **排程**：每秒檢查一次到期主機，依到期時間排序，同時最多 3 台；新加入的主機在第一個週期內均勻錯開（不會 18 條連線同一秒）。`/api/v1/metrics/health` 的 `queue_backlog` 是「已到期但等待並發名額」的數量。
- **錯誤碼**：`ssh_timeout`、`ssh_auth_failed`、`ssh_unreachable`、`parse_error`、`collector_error`；從未收集過的主機為 `pending`。
- **退避**：連續失敗 3 次後 `in_backoff=true`、`next_attempt_at` 為 5 分鐘後；成功一次即恢復正常週期。`consecutive_failures` 會跨 WebTerm 重啟保留。

## 4. 欄位說明（補充規格 §5）

- 取不到的值一律 `null`，不用 0 冒充（例如舊 kernel 沒有 PSI → `psi_*` 為 `null`）。
- `mem_used_bytes = MemTotal − MemAvailable`（無 MemAvailable 的舊 kernel 改用 Free+Buffers+Cached 估算）。
- `disks[].pct = used / (used + available)`，與 `df` 的 Capacity 同基準（不含 root 保留區）。
- `disks` 排除的虛擬檔案系統：`tmpfs, devtmpfs, overlay, squashfs, proc, sysfs, cgroup, cgroup2, devpts, mqueue, debugfs, tracefs, securityfs, pstore, efivarfs, bpf, autofs, fusectl, configfs, hugetlbfs, nsfs, ramfs, binfmt_misc, rpc_pipefs, fuse.lxcfs, fuse.gvfsd-fuse, fuse.portal, iso9660, udf, none, aufs, shm`、`fuse.snapfuse*` 與 `/snap/*` 掛載。**NFS（nfs/nfs4）保留**。collector 1.0.1 起也排除唯讀快照掛載（路徑含 `.snapshot`、`.snapshots` 或 `.zfs/snapshot`），它們恆為 100%，只會造成磁碟誤報。另外加了 `disk_max_pct` 方便儀表板。
- 網卡：取預設路由（`/proc/net/route` 目的 00000000）的介面，找不到則取流量最大的非 lo 介面；回傳 `net_iface`。
- `tcp_established`：`/proc/net/tcp` + `tcp6` 中狀態 01 的數量（主機停用 IPv6 時只算 IPv4）。
- `services`：寶塔用 init script 啟動 nginx／mysql，systemd 可能不認得，所以判斷順序是「有在跑的程序 → active；有 systemd unit → 依 unit 狀態；有執行檔（含 `/www/server/...`）→ inactive；都沒有 → not_installed」。`php_fpm_versions` 列出各版本（systemd unit 的 `php8.2-fpm` 或寶塔 master process 的 `/www/server/php/82` → `8.2`）。
- `top_processes[].comm` 只有程式名（`/proc/[pid]/stat` 的 comm，最多 15 字元），**不含 cmdline**；`cpu_pct` 是「單核百分比」（與 top 相同，多執行緒程式可超過 100）。collector 自己的 sh／cat 程序已排除。
- Tier 2 欄位（nginx stub_status、php-fpm status、MySQL、Redis、apt、憑證）已預留，固定回 `null`。

## 5. API

| 端點 | 說明 |
|---|---|
| `GET /api/v1/metrics?group=tn` | 範圍內每台最新一筆；收集失敗的主機仍列出（`ok=false`、`error_code`、`metrics` 為最後一次成功值） |
| `GET /api/v1/hosts/{id}/metrics` | 單台最新；不在監測範圍回 404 `not_monitored` |
| `GET /api/v1/hosts/{id}/metrics/history?range=1h\|6h\|24h\|7d\|30d&step=auto` | 降採樣：1h→30s、6h→2m、24h→5m、7d→1h、30d→6h（30d 讀 5 分鐘彙總）。每點含平均值與 `load_per_core_max`、`iowait_pct_max`、`mem_used_pct`、`swap_used_pct`、`net_*_bytes_per_sec`；空區間不回傳 |
| `GET /api/v1/alerts?since=&limit=&state=` | 依「最後狀態變更時間」新到舊；用上一次回應的 `next_since` 輪詢即可只拿到新觸發或新解除的事件 |
| `GET /api/v1/metrics/health` | collector 是否運行、上次成功時間、佇列、SSH 連線數、各台摘要，並給 `status`（ok/degraded/down/disabled）與中文 `diagnosis` 判斷「沒資料是主機問題還是 collector 問題」 |

- 時間格式為 RFC 3339，時區為 WebTerm 主機的本地時區（台灣為 `+08:00`）。
- `stale` = `age_sec > 3 × interval_sec`、或最近一輪失敗、或從未收集。
- **跨 group 行為**：`?group=` 指定 Token 授權外的分組 → **403 `group_not_in_scope`**；以 UUID 查授權外主機 → **403 `host_not_in_scope`**（與 v1 exec 一致）；未指定 group 時只回授權範圍內的主機。
- **權限**：新 scope `metrics:read`。既有 Token 可直接加授（UI：API 金鑰列表的 ✏️ 編輯權限；或 `PATCH /api/auth/tokens/{id}`，需瀏覽器 session），金鑰字串不變、Muse 端不用換。新建金鑰預設勾選 `metrics:read`。
- **Rate limit**：metrics 與 exec 分開計算配額。metrics：每 Token 每分鐘 60 次、同時 10 個；exec：維持每分鐘 60 次、同時 2 個。所有回應都帶 `X-RateLimit-Limit/Remaining/Reset`；429 帶 `Retry-After` 與 `error.details`（`quota`、`limit_type: rate|concurrency`、`limit_per_min`、`remaining`、`max_concurrent`、`retry_after_sec`、`reset_at`）。2026-12-20 起（待修改清單第 4 項）：每分鐘配額用完回 `rate_limited`；同時進行中的請求／job 達上限回 **`concurrency_limited`**（`limit_type: concurrency`），兩者分開；`error.details.scope` 標示限制範圍（token／host）。完整的 per-token／per-host／global 限制表見 OpenAPI 的 description 與 `x-webterm-limits`。
- **稽核**：所有 metrics API 存取（含 403／429）寫入既有 `api_audit_logs`（Token 名稱、端點、時間、來源 IP）。
- **OpenAPI**：`/api/v1/openapi.json` 版本 1.1.0，已含新端點、所有欄位 schema、錯誤碼、rate limit 與 header。

## 6. 告警引擎

| rule | 嚴重度 | 觸發 | 解除 |
|---|---|---|---|
| `load_per_core_warning` | warning | load/核心 > 1.5 持續 3 分鐘 | < 1.2（80%）連續 2 筆 |
| `load_per_core_critical` | critical | > 2.5 持續 2 分鐘 | < 2.0 連續 2 筆 |
| `iowait_warning` / `iowait_critical` | warning / critical | > 20% 持續 3 分 / > 40% 持續 2 分 | < 16% / < 32% |
| `psi_io_warning` | warning | PSI io some avg10 > 30% 持續 3 分 | < 24% |
| `disk_warning` / `disk_critical` | warning / critical | 任一掛載 ≥ 90% / ≥ 95%（2026-12-20 起預設，可調） | < 88% / < 93% |
| `failed_units` | warning | systemd failed unit 非空 | 清空連續 2 筆 |
| `swap_rising` | warning | swap > 50% 且 10 分鐘內上升超過 swap 大小 1% | < 40% 或停止上升 |
| `critical_service_failed` | critical | nginx 或 mysql 為 `failed` | 恢復 |
| `host_unreachable` | critical | 連續收集失敗 ≥ 3 次 | 下一次成功 |

- **磁碟門檻（待修改清單第 1 項）**：預設 warning ≥ 90%、critical ≥ 95%，可在「安全設定 → 即時監測」或 `PUT /api/metrics/settings` 的 `alerts.disk_pct_warning` / `alerts.disk_pct_critical` 調整（1–100，warning 必須低於 critical，否則回 400）。告警訊息裡的「門檻 N%」一律取自事件目前記錄的門檻。
  - 改門檻時，進行中的磁碟事件立即重新判斷（以最後一次數值，不必等下一輪收集）：已不符合新門檻的事件標記為 resolved（保留在歷史，不刪除）；仍符合的事件保留原本的 started_at，只把門檻改成新值。正在收集中的主機會在下一次收集時套用同樣規則。
  - 舊版存下的設定若仍是舊預設 80／90，WebTerm 啟動時自動升級為 90／95（`settings_version: 2`），並同樣處理既有事件；手動設過的其他數值不會被改動。
- 持續時間換算成筆數：`ceil(秒數 / 收集週期)`（30 秒主機 3 分鐘 = 6 筆；60 秒主機 = 3 筆）。收集失敗的那一輪視為「沒資料」，不會中斷也不會延長連續計數。
- 同一主機同一 rule 同時只有一個 firing 事件；落在「解除門檻 ~ 觸發門檻」之間的遲滯區會維持 firing。
- `started_at` 是條件開始成立的時間（第一筆超標樣本往前推一個週期；`host_unreachable` 為第一次失敗時間）。
- 事件附 `context`（觸發當下的 load、CPU、iowait、PSI、記憶體、`top_processes`、services），以及 `hint`（初步處理建議），方便儀表板判讀原因。
- `message` 在查詢時即時產生，例如：
  - 「schoolweb3 load/核心 2.8（load 22.4 / 8 核），已持續 3 分鐘」
  - 「[已解除] schoolweb3 load/核心 已降至 0.6（峰值 3.4），共持續 12 分鐘」
  - 名稱使用 WebTerm 項目名稱（去掉開頭的「IP-」），因為 OS hostname 常常不具辨識度。
- WebTerm **不發通知**；通知時段與管道由 Muse 決定。WebTerm 重啟後會從 DB 載回 firing 事件，不會重複產生。

## 7. 儲存

- `metrics_samples`：每次收集一筆（含失敗），18 個數值欄位 + ok/error_code，索引 `(user_id, endpoint_key, collected_at)`。
- `metrics_rollup_5m`：每小時把超過 7 天的原始資料彙總成 5 分鐘平均（另存區間最大 load/核心 與 iowait），然後刪除原始資料；彙總保留 30 天；已解除超過 30 天的告警一併清除。只刪 WebTerm 自己的資料。
- `metrics_latest`：每台最後一次嘗試與最後一次成功的完整 metrics JSON（含 disks、top_processes 等非數值欄位）。
- 容量估算（以實際 schema 灌 272,160 筆測得）：7 天原始資料約 **70 MB**，30 天 5 分鐘彙總約 35 MB，合計穩定在約 100 MB。

## 8. 安全

- Bearer Token 須有 `metrics:read`；只看得到 `allowed_groups` 內的主機；不能修改設定、不能觸發收集以外的任何主機操作。
- 回應不含備註、帳號密碼、私鑰；`top_processes` 不含 cmdline；`failed_units` 只有 unit 名稱。測試會掃描回應確認沒有備註與密碼字串。
- 收集腳本固定、版控、無外部輸入拼接；位址與帳號不接受 API 參數覆寫。

## 9. 驗收自測結果（2026-12-20）

測試環境：Go 1.27.5（與 go.mod 相同）、單元測試（`go test -race ./...` 全數通過）、真實 OpenSSH 伺服器整合測試，以及把實際編譯出的 WebTerm 執行檔跑起來、透過 HTTP 呼叫 API 的端對端測試。**尚未在校網正式主機上跑**——那需要部署後由 Wu 進行。

| # | 項目 | 結果 |
|---|---|---|
| 1 | 回 18 台、排除三台、欄位單位、`collected_at` 新鮮 | ✅ 以正式主機表的分組結構建測試資料：恰 18 個 endpoint、9 台 30 秒、排除三台不在內。端對端：`age_sec` 2 秒、`stale=false`。正式環境的 18 台需部署後確認 |
| 2 | 停掉一台 SSH：`ok=false`、`error_code`、其他不受影響、退避 | ✅ 指向關閉的埠：`ssh_unreachable`、`consecutive_failures` 逐次累加、第 3 次後 `in_backoff=true` 且 `next_attempt_at` +5 分；同時其他主機正常。另測：密碼錯 → `ssh_auth_failed`；接受連線但不回應 → 2 秒內 `ssh_timeout` |
| 3 | history 1h/24h/7d 有資料、點數合理、`load_per_core_max ≥ 平均` | ✅ 1h（30 秒一點）、24h、7d、30d 皆回 200；單元測試以 2 小時資料驗證 24 個 5 分鐘區間，短暫尖峰在 max 看得到、在平均被稀釋；7 天後彙總保留區間 max |
| 4 | 人為高 load：3 分鐘內 warning、降下後 resolved、不重複 | ✅（縮短參數）用 8 個忙碌程序壓 2 核主機、門檻持續時間暫設 30 秒／週期 10 秒：壓力開始後 60 秒出現 warning、80 秒出現 critical，停止後依遲滯陸續 resolved；每台每 rule 只有一個事件。⚠️ 以正式預設值（持續 3 分鐘），warning 會在 load/核心 **超過 1.5 之後**再 3 分鐘才出現；加上 load average 本身爬升需要時間，從「開始壓力測試」算起通常要 4–5 分鐘，不會在 3 分鐘內 |
| 5 | 無 `metrics:read` → 403；跨 group | ✅ 403 `forbidden_scope`；跨 group 清單 403 `group_not_in_scope`、跨 group 主機 403 `host_not_in_scope` |
| 6 | 429 帶 `Retry-After` | ✅ 帶 `Retry-After`、`X-RateLimit-*` 與 `error.details`；metrics 配額用完時 exec／hosts 配額不受影響 |
| 7 | 24 小時資源檢查 | ⏳ 只跑了約 6 分鐘：WebTerm RSS 約 20 MB、8 個執行緒、無殭屍程序；關閉後 SSH 連線全部釋放。**24 小時測試需部署後進行**；DB 成長預估見 §7 |
| 8 | 回應中沒有備註、密碼、金鑰 | ✅ 自動測試掃描 metrics、單台、health 回應 |

## 10. 部署與後續

1. 照舊執行 `.\rebuild-and-restart.ps1`（或 `build.ps1` / `build-linux.ps1`）重新建置前端與執行檔；DB 會自動建立新表，不影響既有資料。
2. 啟動後到「帳號與安全設定 → 即時監測」確認 18 台都出現；若有 `ssh_auth_failed`，代表該 endpoint 的代表項目帳號無法登入 shell（可在 WebTerm 調整該項目帳密，或把無法登入的子項目移到其他分組）。
3. 「API 金鑰」分頁對 Muse 用的金鑰按 ✏️ 加勾 `metrics:read`。
4. 建議 Muse：清單每 30 秒打一次 `/api/v1/metrics?group=tn`；告警每分鐘打 `/api/v1/alerts?since=<next_since>`；看到大量 stale 時先看 `/api/v1/metrics/health` 的 `status`。

待 Wu 決定的事項（不影響第一版運作）：白天即時通知時段（Muse 端）；Tier 2（nginx stub_status、php-fpm status、MySQL/Redis 帳號）；試跑後依誤報率調整 §6 門檻（`PUT /api/metrics/settings` 的 `alerts` 欄位，不需重新編譯）。

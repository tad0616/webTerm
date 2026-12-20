# WebTerm Automation API 改善說明（ISSUES.md 2026-12-19 項目）

本文件說明 2026-12-20 針對 ISSUES.md 各項的處理。Metrics API（第二期）另見 [METRICS.md](METRICS.md)。
完整、可機器讀取的規格在 `GET /api/v1/openapi.json`（1.2.0）。

## 1. P1 allowlist 誤判合法唯讀指令 → 已改為「指令＋子指令＋參數型態」精確比對

- **argv 不經過 shell**：每個參數都以單引號原樣傳給指令，所以參數裡的 `|`、`$`、`;`、`{{…}}` 都是字面值，不再被擋。
  - `grep -E '^(A|B|C)' 檔案`、`docker ps --format '{{.Names}}|{{.Image}}'` 現在可以用。
  - 只有「單獨一個」`|`、`&&`、`>` 這類參數會被拒絕（表示呼叫端以為有 shell 管線），錯誤訊息會說明要拆成多次呼叫。
- **`ufw` 改為依子指令判斷**：`ufw status`、`ufw status verbose|numbered`、`ufw version`、`ufw app list`、`ufw show …` 開放；`enable/disable/allow/deny/delete/reset…` 仍回 `destructive_command_blocked`。
- **新增唯讀指令**：`hostname`、`crontab -l [-u user]`、`ip`（address/route/link/neigh/rule 的 show 與 `route get`，可加 `-brief -4 -6 -j`）、`php -v/-m/--ini`（含 `php8.2`、寶塔 `/www/server/php/82/bin/php`）、`mysqld/mariadbd/mysql/redis-server --version`、`vmstat`/`iostat`（有上限的取樣）、`w`、`who`、`last -n`、`sysctl`（只讀）、`netstat`、`apt policy`、`docker images/top/port/system df`、`systemctl is-failed/list-unit-files/cat…`。
- **順手修正原本會被放行的變更操作**：`date -s`、`hostnamectl set-*`、`timedatectl set-*`、`mount <裝置>`、`ss -K`、`tail -f`、`grep -r`（遞迴可能讀到敏感檔）、以 `/tmp/cat` 之類非系統路徑偽裝的指令。
- **敏感路徑補強**：`/proc/*/environ`、`.my.cnf`、`.pgpass`、`.netrc`、`.git-credentials`、`/etc/mysql/debian.cnf`。
- **版本與清單**：`AllowlistVersion = 2026.12.20`，每個 exec 回應帶 `allowlist_version`；`GET /api/v1/exec/allowlist` 回傳規則、每個指令允許的形式、範例、限制與 changelog。文件中的每個範例都由測試實際驗證，不會與程式脫節。

## 2. P1 有 `exec:remediate` scope 但沒有修復 API → 已由第三期取代

第一次處理時做的 `service.restart` 等動作 API，已由「第三期：具名寫入動作」完整取代並移除。現在的端點、動作清單、維護窗口、kill switch 與稽核方式見 [REMEDIATION.md](REMEDIATION.md)。

## 3. P2 長指令 timeout 後缺少 job 狀態與取消機制 → 已新增 request ID、async job、取消與增量輸出

- **每個回應都有 `X-Request-ID`**：exec 回應帶 `request_id`（`req_…`），稽核紀錄也記錄同一個 ID。
- **逾時會真的終止遠端程序**：WebTerm 先取得遠端 PID，逾時時以另一個 session 對該程序群組送 TERM→KILL，並確認是否還在。504 回應的 `error.details` 帶：
  - `remote_process`：`terminated` / `still_running` / `unknown`
  - `stdout_partial`、`stderr_partial`、`request_id`
- **Async**：`{"argv": [...], "async": true, "timeout_sec": 300}` → 202 回傳 `job_id`。
  - `timeout_sec` 上限 600。每個 Token 最多同時 4 個 job。
  - 同一台主機已有相同 argv 在跑時回 409 `job_already_running`，並附上該 job 的 ID，避免 certbot 這類鎖競爭。
- **查詢與取消**：
  - `GET /api/v1/jobs/{id}`：狀態、exit_code、`remote_process`、目前輸出
  - `GET /api/v1/jobs/{id}/output?stdout_offset=&stderr_offset=`：增量輸出
  - `POST /api/v1/jobs/{id}/cancel`：終止遠端程序並回報結果
  - `GET /api/v1/jobs`：列出 job
- **限制**：job 只存在記憶體，結束後保留 1 小時；WebTerm 重啟後 job 紀錄會消失，但稽核紀錄有 job ID 與遠端 PID。

## 4. P2 OpenAPI 未文件化 allowlist、錯誤碼與限制 → 已補齊

`/api/v1/openapi.json` 1.2.0 已補上：
- 錯誤碼表（依 HTTP 狀態分組）
- 兩組 rate limit 配額與 `X-RateLimit-*` / `Retry-After` 標頭；2026-12-20 起並發上限為獨立錯誤碼 `concurrency_limited`，每 Token／每主機／全域上限表在 description 與 `x-webterm-limits`
- 同步／非同步 timeout 上限
- 64 KB 輸出截斷規則（`truncated`）
- exec 的完整 allowlist（含版本）
- jobs，以及第三期 actions 的規則（見 REMEDIATION.md）
- 各回應的 schema（ExecResult、Job、ActionJob、Host、HostMetadata、Metrics…）

## 5. P2 主機中繼資料不足 → 已新增 tags 與 metadata

- **欄位**：`tags`（最多 16 個）與 `metadata`：
  - `role`：db / web / panel / backup…
  - `cluster`
  - `internal_ip`（會驗證格式）
  - `shared_storage_id`：共用同一 NFS 的主機填相同值
  - `depends_on`
- **在哪裡編輯**：站臺管理員 → 編輯主機 →「自動化中繼資料」區塊，或 `PATCH /api/hosts/{id}/metadata`（需瀏覽器登入）。
- **API 回應與篩選**：`GET /api/v1/hosts` 回傳 `tags` 與 `metadata`（備註仍不回傳），並支援 `?tag=`、`?role=`、`?cluster=` 篩選。
- **加密備份**：匯出／還原會一併保存 tags 與 metadata。一般的主機編輯若沒帶這兩個欄位，不會清掉既有值。
- **注意**：這些資料會提供給 API 呼叫端，請勿填入密碼等機密。
- 建議填法（依 ISSUES 描述）：

| 主機 | role | cluster | shared_storage_id |
|---|---|---|---|
| schoolweb、schoolweb2/3/4 | `web` | `schoolweb` | `nfs-schoolweb`（共用 NFS 設定） |
| matrix | `web` | `schoolweb` | 共用 NFS 就填 `nfs-schoolweb` |
| schooldb1–5 | `db` | — | 不填（各自 datadir） |

  schoolweb 的 `depends_on` 可填它連線的 schooldb。

## 6. 驗證

- 單元測試（`go test -race ./...`）全數通過。涵蓋：
  - allowlist：ISSUES 中所有被誤擋的指令、所有應擋的變更操作、文件範例
  - async job 生命週期、去重、取消、逾時、跨群組不可見
  - 修復動作的測試已改由第三期涵蓋（REMEDIATION.md §7）
  - metadata 的驗證、篩選、不外洩備註、一般更新不清除
  - OpenAPI 內容
- 真實 OpenSSH 整合測試：
  - 逾時後遠端的 `sleep` 及其子程序確實被終止
  - 取消 job 後遠端程序消失
  - action 腳本走寶塔式 `/etc/init.d` 路徑：dry run 不改主機；實際執行前後狀態正確
  - 非 root 帳號實際執行回 `permission_denied`
- 以編譯好的 WebTerm 執行檔跑端對端：
  - `ufw status verbose`、帶 `|` 的 `grep -E`、`hostname`、`crontab -l`、`ip -brief address` 都通過白名單
  - `date -s` 被擋
  - 同步逾時回 504 且 `remote_process=terminated`
  - async job 可讀到部分輸出，取消後遠端 vmstat 已結束
- 尚未在校網正式主機上驗證。修復動作（第三期）的驗證見 REMEDIATION.md §7。

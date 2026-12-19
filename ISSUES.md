# WebTerm 改善／Bug 追蹤


## 2026-12-19 校網集中平台盤點時發現

### P1：唯讀 exec 逐指令呼叫太慢，不適合即時儀表板

- 觀察：9 台集中式主機、每台 29 個唯讀指令、2 台並行，整批約 10 分鐘；平均每個 API exec 約數秒，主要成本應是每次重新建立 SSH 連線與等待輸出。
- 影響：每日巡檢可接受，但手機即時儀表板、負載突升診斷會太慢，也會對 WebTerm 與目標主機造成不必要的連線負擔。
- 建議：新增批次 metrics API（例如 `GET /api/v1/metrics?group=tn`），伺服器端以 SSH 連線池／multiplexing 逐台收集、短時間快取（30–60 秒），一次回傳結構化 load、CPU/iowait、記憶體/swap、磁碟、failed units、關鍵服務、連線數、reboot/security 更新與資料時間。另提供單台即時刷新與收集失敗原因。

### P1：allowlist 把合法唯讀診斷誤判為危險指令

- 觀察 1：`ufw status verbose` 回傳 403 `destructive_command_blocked`，理由是防火牆政策修改；但此子指令只是讀取狀態。
- 觀察 2：`grep -E '^(A|B|C)' ...` 回傳 403，理由是包含 shell 控制字元 `|`；但 API 已使用 argv 陣列，`|` 只是 grep pattern 的一部分，不會經過 shell。
- 觀察 3：`docker ps --format '{{.Names}}|{{.Image}}|...'` 同樣因 `|` 被擋。
- 觀察 4：`hostname`、`crontab -l`、`php -v`、`mysqld --version`、`ip -brief address` 等唯讀診斷不在 allowlist。
- 影響：資安檢查無法直接確認 UFW 規則、排程與版本資訊，只能改用較迂迴的方法。
- 建議：allowlist 改為「指令＋子指令＋參數型態」精確比對；argv 模式下不要把參數內容當 shell 語法。開放 `ufw status`、`ufw status verbose`、`hostname`、`crontab -l`、`ip -brief address/route`、`php -v`、`mysqld --version`、`nginx -v/-t` 等唯讀形式，同時繼續封鎖所有變更型子指令。

### P1：有 `exec:remediate` scope，但沒有修復 API

- 觀察：Token 已有 `exec:remediate`，OpenAPI 仍只有 ping、hosts、readonly exec 三個端點。
- 影響：巡檢發現低風險問題時仍需改用瀏覽器終端機，無法做到具名、可稽核、可重試的修復。
- 建議：新增具名 action API，例如 restart/reload service、restart container、reset-failed；每個 action 做參數 allowlist、Idempotency-Key、dry-run、執行前後狀態、audit log。刪除、reboot、套件升級、防火牆/SSH 政策變更維持封鎖或走明確核准流程。

### P2：長指令 timeout 後缺少 job 狀態與取消機制

- 觀察：`certbot certificates` 在部分校網 Web 主機回傳 504 或因另一實例執行中而失敗；API 沒有 request/job ID 可追蹤遠端程序是否仍在跑。
- 影響：呼叫端不知道 timeout 是已取消、仍在執行，還是已完成但回應遺失；重試可能造成重複執行或鎖競爭。
- 建議：exec 回傳 request ID；長指令支援 async job、狀態查詢、取消與串流輸出；timeout 時明確標示遠端程序處置結果。

### P2：OpenAPI 未文件化 allowlist、錯誤碼與限制

- 觀察：OpenAPI 只寫 allowlisted readonly argv，未列允許指令、參數限制、rate limit、輸出截斷、timeout 與錯誤碼語意。
- 影響：整合端只能試錯，容易把設計限制誤判為 bug。
- 建議：在 OpenAPI 補上 allowlist 版本、錯誤碼表、rate limit、timeout/truncation 欄位與範例；allowlist 變更時提供版本號或 changelog。

### P2：主機中繼資料不足以表達叢集與共享儲存

- 觀察：hosts API 有 group、endpoint_key，但沒有角色、叢集、內網 IP、共享儲存、相依關係等欄位。
- 影響：儀表板與巡檢無法自動判斷 schoolweb 共用 NFS、schooldb 各自 datadir、matrix/schoolweb 同端點等風險與維護順序。
- 建議：新增非敏感 tags/metadata，例如 role=db/web、cluster=schoolweb、internal_ip、shared_storage_id、depends_on；維持不回傳備註與憑證。

### P1：rate limit 沒有可依循的回退資訊

- 觀察：第二階段盤點以 3 台並行呼叫唯讀 exec，219 次中有 29 次回傳 429 `rate_limited`，訊息只說超過每分鐘速率或同時並發上限；回應 body 沒有 `Retry-After`、剩餘額度、重置時間，也分不清是分鐘額度還是並發上限。
- 影響：呼叫端只能猜測等待時間與並行數；巡檢容易出現部分主機資料缺漏，儀表板即時刷新更難設計。
- 建議：回傳標準 `Retry-After` 與 rate-limit headers（limit/remaining/reset），錯誤碼區分 `rate_limited` 與 `concurrency_limited`，OpenAPI 明確文件化每 Token／每主機／全域上限。批次 metrics API 也能大幅減少 exec 呼叫數。

## 待確認

- WebTerm UI 本身的 bug 尚未系統性測試；之後在瀏覽器操作中若遇到 session、終端機輸出、主機清單或安全設定問題，再逐項補登。

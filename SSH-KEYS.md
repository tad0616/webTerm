# WebTerm 專用 SSH 登入金鑰（待修改清單第 2 項，2026-12-20）

WebTerm 可以用自己的 Ed25519 金鑰登入主機，取代儲存的 root 密碼。終端機、SFTP、即時監測 collector、唯讀巡檢（exec / async job）、修復動作和跳板機都走同一個連線參數，所以每台主機會一起切換。

## 1. 設計

**設定單位是主機的登入帳號（帳號@位址:port），不是站台。** 同一台主機在 WebTerm 裡建了多個站台時，它們共用同一份 `authorized_keys`，所以只列一列、只需設定一次：安裝、驗證、登入方式和移除都會套用到該帳號的所有站台，之後新增的站台也會自動沿用。位址相同但登入帳號不同、port 不同或經由不同跳板機的，會分開列出。舊資料中同一帳號各站台設定不一致時，只要有一個是「金鑰優先」，就整個視為「金鑰優先」（仍可退回密碼）。站台改到別的位址、port 或帳號時，原本的金鑰狀態會清除，改用新帳號的設定。

| 項目 | 做法 |
|---|---|
| 金鑰 | Ed25519，由 WebTerm 產生。公鑰註解為 `webterm-managed YYYY-MM-DD` |
| 私鑰 | 只以 WebTerm 主金鑰（AES-256-GCM）加密存在 `ssh_keys` 表。所有 API、畫面、備份匯出都不會回傳私鑰；作廢時會清除私鑰欄位 |
| 每台主機的登入方式 | `密碼`：原設定，不變。`金鑰優先，失敗退回密碼`（`key_preferred`）：先試 WebTerm 金鑰，被拒才用密碼，並記錄這次退回。`只用金鑰`（`key_only`）：完全不送密碼 |
| 安裝公鑰 | 逐台按「安裝公鑰」並確認。WebTerm 用現有登入資訊連線，在 `~/.ssh/authorized_keys` **末端追加**公鑰：已存在就略過，不修改、不刪除其他行；如果 .ssh 或 authorized_keys 是 symlink 就拒絕。接著實際用金鑰登入驗證。驗證成功且主機原本是「密碼」時，自動改為「金鑰優先」 |
| 退回紀錄 | 每次連線都會更新該主機「最近登入方式／指紋／時間」。退回密碼會累計次數，並寫入「登入方式事件」。只用金鑰卻登入失敗也會記錄 |
| 輪替 | 先產生新金鑰（輪替中），逐台安裝，按「升級為使用中」（舊金鑰改為退役中，仍會被嘗試），逐台「移除舊金鑰」，最後「作廢舊金鑰」 |
| 防止鎖死 | 在使用中的金鑰於該主機驗證成功前，不能切成「只用金鑰」。還有使用金鑰的主機沒驗證新金鑰時，不能升級（可用 `force` 強制）。「移除舊金鑰」會先確認使用中的金鑰能登入、主機的 authorized_keys 裡有它，並先備份原檔（`authorized_keys.webterm-bak.<時間>`） |

主機備份（匯出／還原）不包含 WebTerm 金鑰與登入方式；還原到另一套 WebTerm 後主機會回到「密碼」，需在那邊重新產生並安裝金鑰。

金鑰登入時，WebTerm 依序提供：使用中 → 輪替中 → 退役中的 WebTerm 金鑰，再提供主機自己設定的私鑰（如果有）。

## 2. 操作（安全設定 → SSH 金鑰）

1. 按「產生登入金鑰」。
2. 在主機表逐台按「安裝公鑰」，看完確認說明後按「確認安裝」。結果會顯示新增幾把、驗證是否成功；失敗時附主機 `sshd -T` 的 PubkeyAuthentication／AuthorizedKeysFile／PermitRootLogin 供判斷。
3. 確認一段時間沒有「退回密碼」後，可把穩定的主機改成「只用金鑰」。
4. 也可以按「複製公鑰」，自行用其他方式放到主機上，再按「測試」。

> 主機表的「最近登入」欄（含退回密碼次數）就是驗收依據：方式顯示「WebTerm 金鑰」，且主機的 auth log 出現 `Accepted publickey for root … ED25519 SHA256:<指紋>`。

## 3. API（僅限登入的瀏覽器 session，不開放給 API Token）

| 方法 | 路徑 | 說明 |
|---|---|---|
| GET | `/api/ssh-keys` | 金鑰（公鑰、指紋、狀態）、每台主機（登入帳號）的登入方式／安裝驗證／最近登入與共用的站台 `sites`、最近 100 筆事件 |
| POST | `/api/ssh-keys` | 產生金鑰。沒有使用中的金鑰時產生的就是使用中，否則為輪替中；已有輪替中的金鑰時回 409 |
| POST | `/api/ssh-keys/{id}/promote` | `{"force": false}`，輪替中 → 使用中 |
| POST | `/api/ssh-keys/{id}/retire` | 作廢輪替中或退役中的金鑰（清除私鑰） |
| POST | `/api/hosts/{id}/ssh-key/install` | `{"confirm": true}` 必填 |
| POST | `/api/hosts/{id}/ssh-key/test` | 每把可用金鑰各試一次（只用該金鑰） |
| PUT | `/api/hosts/{id}/ssh-key/mode` | `{"mode": "" \| "key_preferred" \| "key_only"}` |
| POST | `/api/hosts/{id}/ssh-key/remove-old` | `{"confirm": true}` 必填 |

產生、升級、作廢、安裝、移除和改登入方式都會寫入 API 稽核（`api_audit_logs`）。

`/api/hosts/{id}/ssh-key/*` 的 `{id}` 可以是該主機任一站台的 ID，結果會套用到同一登入帳號的所有站台。

## 4. 資料表

- `hosts.key_mode`
- `ssh_keys`
- `host_key_installs`：每台主機、每把金鑰的安裝、驗證、移除時間
- `host_auth_status`：最近登入方式、指紋、退回次數
- `host_auth_events`：保留 90 天

## 5. 自測（2026-12-20，測試用 sshd）

- 安裝後重複安裝：第二次新增 0 把、已存在 1 把，不會重複寫入。
- 唯讀巡檢連線的 sshd log 出現 `Accepted publickey for root … ED25519 SHA256:…`，指紋與 WebTerm 顯示的相同；主機狀態記為 WebTerm 金鑰。
- 輪替流程：產生新金鑰 → 安裝 → 升級 → 移除舊金鑰（移除 1 行並留備份）→ 新金鑰登入成功。
- 手動把金鑰從主機移除後，「金鑰優先」自動退回密碼，退回次數加 1 並產生 `key_fallback_password` 事件；「只用金鑰」則連線失敗，不會送出密碼。
- 列表 API 的回應不含任何 PRIVATE KEY 內容、加密欄位或主機備註。

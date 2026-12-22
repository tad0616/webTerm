# WebTerm — 網頁版 SSH 終端機、SFTP 與目錄同步管理系統

**WebTerm** 是一套專為網管與開發者設計的輕量級網頁管理系統，將 **WindTerm（多分頁 SSH 終端機）**、**FileZilla（左右雙欄 SFTP）**、**FreeFileSync（目錄比對同步）**、**內網網頁代理** 與 **自動化巡檢 API** 整合於單一瀏覽器介面。

後端以 **Go** 編寫（純 Go SQLite，零 CGO 與外部資料庫依賴），前端採用 **React 19 + TypeScript + xterm.js + CodeMirror 6** 並直接內嵌於**單一執行檔**中，下載即可執行，支援 Windows、Linux 與手機 PWA 安裝。

> 內建說明文件（亦同步顯示於系統首頁「說明中心」）：[安裝說明](web/src/docs/INSTALL.md)｜[使用教學](web/src/docs/USER-GUIDE.md)

---

## 核心功能

### 1. 帳號安全與驗證
- **管理員登入保護**：首次啟動自動引導建立管理員帳號（bcrypt 密碼雜湊）、HttpOnly Session Cookie、登入失敗限流防護與登入日誌查詢。
- **TOTP 兩步驟驗證（2FA）**：支援離線產生 QR Code，相容 Google Authenticator、Microsoft Authenticator 等驗證器。
- **憑證加密儲存**：所有主機密碼、SSH 私鑰與 Passphrase 皆以 **AES-256-GCM** 加密保存於本地 SQLite，介面與 API 絕不回傳明碼。

### 2. 站臺管理、跳板機與匯入備份
- **FileZilla 風格站臺管理員**：左側分組樹狀管理（支援預設合起、全部展開／合起、批次修改分組名稱、複製站臺）＋右側詳細表單與「測試 SSH 連線」。
- **多層跳板機（ProxyJump）**：可指定其他已儲存主機作為跳板（最多 5 層，內建循環偵測），SSH 與 SFTP 皆可透過跳板連線。
- **多格式匯入與加密備份**：
  - 匯入 **WindTerm** `user.sessions`（自動篩選 SSH、重複偵測、未存密碼即時提示）。
  - 匯入 **FileZilla** `sitemanager.xml`（一併匯入帳密、本地與遠端預設目錄；同網域不同遠端路徑自動依網域建立分組）。
  - **WebTerm 加密備份匯出／還原**：以自訂密碼（PBKDF2 + AES-256-GCM）匯出完整站臺清單，方便跨主機轉移。

### 3. 多分頁 SSH 終端機
- **流暢分頁操作**：支援頁籤拖曳排序、滑鼠中鍵快速關閉、右鍵選單（重連／關閉其他／關閉右側／關閉全部）、隨時切換回「首頁」且背景不斷線、**F5 重新整理自動還原分頁與檢視模式**。
- **PuTTY 經典滑鼠模式（可在設定開關）**：反白選取即自動複製、右鍵直接貼上（多行貼上會先跳出預覽確認防呆；`Shift + 右鍵` 保留瀏覽器原生選單）。
- **底部群發指令列**：可將同一行指令一次送至「全部已連線分頁」、「目前分頁」或「指定勾選分頁」，支援 `↑/↓` 歷史指令與一鍵群發 `Ctrl+C`。
- **常用指令庫（Snippets）與手機 PWA 優化**：內建指令片段庫；手機版提供觸控快捷鍵列（含 `Fn` 切換 `F1`～`F12`、`PgUp/Dn`、`Home/End/Del`）與 PWA 桌面安裝。

### 4. FileZilla 風格雙欄 SFTP 與語法高亮編輯器
- **三種檢視模式**：每個分頁皆可切換 **「終端機」／「左右分割（終端機 + SFTP）」／「SFTP」**，拖曳分隔線調整比例並自動記憶。
- **左右雙欄與差異對齊**：左側本地資料夾（File System Access API，需 Chrome／Edge）搭配右側遠端資料夾，支援 **左右連動**、**檔案大小差異標示**、**逐列對齊** 與「只看差異」篩選。
- **完整遠端檔案操作**：支援 `Ctrl`／`Shift`／`Ctrl+A` 多選檔案與資料夾整包上下傳、拖曳上傳、新建遠端檔案（建立後自動開啟編輯器）、新建資料夾、重新命名、批次刪除、**權限設定（chmod，含 3×3 核取方塊與資料夾遞迴套用）** 與 **一鍵複製完整遠端路徑**。
- **分割模式雙向路徑同步**：左邊終端機執行 `cd` 時右側 SFTP 自動跟著切換（可按「路徑同步」暫停）；點擊右側 SFTP 工具列的終端機圖示，也能一鍵送出 `cd` 讓終端機切換至該目錄。
- **CodeMirror 6 線上編輯器**：自動偵測 19 種常見格式語法高亮（含 **PHP、Smarty / TPL（支援 XOOPS `<{...}>` 與標準 `{...}`）、HTML、JS/TS、CSS/SCSS、JSON、SQL、Nginx `.conf`、INI/`.env`/`.service`、Shell、YAML、Markdown、Python、Go** 等），支援 `Ctrl+S` 存檔、`Ctrl+F` 搜尋取代、程式碼摺疊、自動換行與全螢幕切換（單檔上限 2 MB）。

### 5. FreeFileSync 風格目錄同步
- 支援 **更新（本地→遠端）**、**鏡像（本地→遠端並刪除遠端多餘檔）**、**雙向（較新覆蓋較舊）** 三種模式。
- 支援萬用字元（`*`、`?`）排除規則（例如 `node_modules`、`*.log`、`.git`）、執行前差異預覽表與即時進度／中止按鈕。

### 6. 內網網頁代理與雲端偏好設定
- **內網網頁代理**：可建立書籤（例如僅限辦公室網段的 aaPanel 或內網管理系統），透過 WebTerm 所在主機代理瀏覽，支援自簽 HTTPS 憑證與 WebSocket／AJAX 轉發。
- **偏好設定雲端同步**：提供 6 套深／淺色主題（午夜藍、Dracula、Nord、深林翠綠、日光清灰、暖紙護眼）、介面／終端機／編輯器字體大小、首頁最近連線顯示數量與滑鼠模式，自動同步存於後端資料庫，跨裝置登入即刻套用。

### 7. 自動化巡檢 API v1（支援 AI 代理／排程腳本）
- 免關閉 2FA，於「安全 → API 金鑰」建立 `wt_live_` 金鑰，可分層勾選 `hosts:read`、`exec:readonly`、`exec:remediate`、綁定授權分組（如只限 `tn`）、設定有效期限、一鍵輪替與撤銷。
- 提供 `/api/v1/ping`、`/api/v1/hosts`（穩定 UUID、含 `endpoint_key` 去重、絕不回傳備註與憑證）、`/api/v1/hosts/{id}/exec`（`argv` 陣列＋唯讀指令白名單＋硬規則封鎖刪除與敏感路徑）與 `/api/v1/openapi.json`。
- 內建每分鐘 60 次／並發 2 次限流與唯讀 **API 稽核日誌**。

### 8. 手機主機儀表板（選用，預設關閉）
- 以 `WEBTERM_DASHBOARD=true` 啟用後，開啟 `/dashboard` 即可看到主機群的即時燈號、進行中告警、各主機趨勢與初步診斷建議；手機瀏覽器可「加到主畫面」當成 App 全螢幕使用。
- 唯讀頁面：沿用 WebTerm 登入（不需 API 金鑰），不提供任何會改動主機的操作。
- 詳細設定見下方〈手機主機儀表板（選用）〉。

---

## 安裝與部署說明

WebTerm 為**單一執行檔**（已內嵌前端與 SQLite），執行機器**不需安裝 Go、Node.js 或資料庫**。

### 🤖 讓 AI 幫你自動安裝（最簡單）

如果你有使用 **Antigravity、Claude Code、Codex、Cursor** 等 AI 開發助手，直接複製下方任一段提示詞貼給 AI，就能自動完成下載、環境檢查、編譯與啟動：

**Windows 本機安裝提示詞：**

```text
請幫我安裝並啟動 WebTerm（https://github.com/tad0616/webTerm.git）：
1. 先問我要安裝在哪個資料夾（預設 C:\webTerm），再用 git clone 下載專案。
2. 檢查電腦是否已安裝 Go（版本依 go.mod）與 Node.js 20+，若缺少請協助安裝。
3. 執行 .\build.ps1 編譯前端與 webterm.exe。
4. 問我只要單機本機使用（直接啟動 .\webterm.exe），還是要安裝開機自動啟動的工作匣圖示與反向通道（若需要，協助複製 webterm.local.example.ps1 為 webterm.local.ps1 並執行 .\install-autostart.ps1）。
5. 啟動完成後確認 http://localhost:8080 可正常回應，並提醒我首次開啟要建立管理員帳號與啟用 2FA。
```

**Linux（Ubuntu / Debian）伺服器部署提示詞：**

```text
請幫我在這台 Linux 主機安裝並部署 WebTerm（https://github.com/tad0616/webTerm.git），請參考專案內的 web/src/docs/INSTALL.md：
1. 取得或編譯 webterm-linux-amd64，放到 /opt/webterm/webterm（確認是檔案且 chmod +x），並建立 /opt/webterm/data。
2. 建立並啟用 /etc/systemd/system/webterm.service（監聽 127.0.0.1:8080、設定 WEBTERM_SECURE_COOKIE=true），以 curl -I http://127.0.0.1:8080/ 確認回傳 200 OK。
3. 詢問我的網域名稱與偏好的網頁伺服器（Caddy、Nginx 或 aaPanel），協助設定 HTTPS 反向代理與 WebSocket 轉發（client_max_body_size 512M）。
4. 驗證 https://<網域>/ 回傳 text/html 後回報給我，並提醒我建立管理員帳號與啟用 2FA。
```

### 一、取得或編譯執行檔

- **直接執行**：取得已編譯的 `webterm.exe`（Windows）或 `webterm-linux-amd64`（Linux x86_64）。
- **從原始碼自行編譯**（編譯機需安裝 Go 與 Node.js 20+）：

```powershell
git clone https://github.com/tad0616/webTerm.git
cd webTerm

# 編譯前端與 Windows 執行檔 (webterm.exe)
.\build.ps1

# 交叉編譯 Linux x86_64 執行檔 (webterm-linux-amd64)
.\build-linux.ps1
```

### 二、在 Windows 上執行

1. 將 `webterm.exe` 放入任一資料夾（例如 `C:\webTerm\`）。
2. 執行：
   ```powershell
   .\webterm.exe
   ```
3. 以瀏覽器開啟 `http://localhost:8080`，**首次進入會引導建立管理員帳號**。
4. 資料庫（`webterm.db`）與加密主金鑰（`.master.key`）會自動建立在執行檔旁的 `data/` 目錄。

#### Windows 工作匣開機自啟（選用）

專案附有工作匣管理腳本（綠／黃／紅燈狀態顯示，右鍵可啟動、停止、重啟與重新編譯）：

```powershell
.\install-autostart.ps1      # 註冊開機自動啟動
.\uninstall-autostart.ps1    # 移除開機自動啟動
```

> **注意**：`start-webterm-tunnel.ps1` 與 `webterm-tray.ps1` 會讀取本機設定檔 `webterm.local.ps1`（已加入 `.gitignore`，不進 Git）。若要啟用反向通道，請先複製 `webterm.local.example.ps1` 為 `webterm.local.ps1` 並填入你的 `$WebTermTunnelHost` 與 `$WebTermPublicUrl`；單機本機使用直接執行 `webterm.exe` 即可。

### 三、在 Linux（Ubuntu / Debian）上部署

#### 1. 上傳執行檔並設定權限

```bash
sudo mkdir -p /opt/webterm/data
# 將 webterm-linux-amd64 上傳並命名為 /opt/webterm/webterm
sudo chmod +x /opt/webterm/webterm
```

#### 2. 建立 systemd 常駐服務

建立 `/etc/systemd/system/webterm.service`：

```ini
[Unit]
Description=WebTerm Web SSH & SFTP
After=network.target

[Service]
Type=simple
WorkingDirectory=/opt/webterm
Environment="WEBTERM_ADDR=127.0.0.1:8080"
Environment="WEBTERM_DATA_DIR=/opt/webterm/data"
Environment="WEBTERM_SECURE_COOKIE=true"
ExecStart=/opt/webterm/webterm
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

啟動並確認服務：

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now webterm
sudo systemctl status webterm --no-pager
curl -I http://127.0.0.1:8080/
```

#### 3. 掛載 HTTPS / WSS 反向代理（強烈建議）

> 對外公開務必透過 HTTPS，確保帳密與終端機連線加密，且瀏覽器剪貼簿右鍵貼上、SFTP 本地資料夾存取與 PWA 安裝皆需要 HTTPS（或 `localhost`）。

**Caddy 範例（自動申請 SSL 憑證）：**

```caddy
ssh.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

**Nginx 範例（含 WebSocket 與大檔上傳）：**

```nginx
location / {
    proxy_pass http://127.0.0.1:8080;
    proxy_http_version 1.1;
    proxy_set_header Host $host;
    proxy_set_header X-Real-IP $remote_addr;
    proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_read_timeout 3600s;
    client_max_body_size 512M;
}
```

> **aaPanel（寶塔）提示**：於網站「反向代理」新增目標 `http://127.0.0.1:8080` 後，請確認該網站 Nginx 設定檔已包含 `include /www/server/panel/vhost/nginx/proxy/<網域>/*.conf;`，否則可能會出現瀏覽器下載檔案而非顯示網頁的狀況。

### 四、環境變數一覽

| 環境變數 | 預設值 | 說明 |
| :--- | :--- | :--- |
| `WEBTERM_ADDR` | `:8080` | 監聽位址與埠號（放於反向代理後方建議設 `127.0.0.1:8080`） |
| `WEBTERM_DATA_DIR` | `./data` | SQLite 資料庫（`webterm.db`）與主金鑰（`.master.key`）存放目錄 |
| `WEBTERM_MASTER_KEY` | 自動產生 | 選填，64 字元十六進位字串（32 bytes），加密憑證用 |
| `WEBTERM_SECURE_COOKIE` | `false` | 設為 `true` 時強制 Session Cookie 僅透過 HTTPS 傳送 |
| `WEBTERM_UPDATE_CHECK` | `true` | 設為 `false` 關閉檢查更新（不再連線 GitHub） |
| `WEBTERM_UPDATE_REPO` / `WEBTERM_UPDATE_BRANCH` | `tad0616/webTerm` / `master` | 檢查更新時比對的 GitHub 專案與分支（fork 使用者可改成自己的） |
| `WEBTERM_DASHBOARD` | `false` | 設為 `true` 啟用選用的手機主機儀表板（`/dashboard`）；未啟用時相關頁面與 API 都不存在 |
| `WEBTERM_METRICS_DISABLED` | `false` | 設為 `true` 時不啟動即時監測 collector |
| `WEBTERM_METRICS_EXCLUDE` | 空白 | 即時監測與修復動作共用的預設排除清單（逗號分隔 IP 或 IP:port）；在介面儲存設定後以資料庫為準 |

### 五、更新版本

**檢查更新**：WebTerm 會比對「編譯這個執行檔時的 git commit」與 GitHub 上的最新 commit（每 6 小時一次，只送出查詢、不會下載或安裝任何東西）。有新版時，左下角「說明」按鈕會出現小圓點、首頁會顯示一條可關閉的提示；在「說明 → 關於與更新」可看到新版內容、完整差異連結與「立即檢查」。版本是 `go build` 在 git 專案資料夾內編譯時自動記錄的（需要安裝 git）；不想連線 GitHub 可設 `WEBTERM_UPDATE_CHECK=false`。

**以原始碼（git clone）安裝的更新方式**：在專案資料夾執行 `git pull`，Windows 再按工作匣「重新編譯並更新」；Linux 則重新編譯後依下列步驟替換執行檔。

1. 停止服務（Linux 執行 `sudo systemctl stop webterm`；Windows 工作匣右鍵「停止」）。
2. 以新版執行檔覆蓋舊檔（**請保留 `data/` 目錄**）。
3. 重新啟動服務，資料庫結構會自動升級。

### 六、手機主機儀表板（選用）

儀表板預設關閉，不啟用時 `/dashboard` 與 `/api/dashboard/*` 都回 404，主選單也不會出現入口，沒有任何額外負擔。

**啟用步驟**

1. 先在「安全 → 即時監測」開啟 collector，並設定要監測的分組。儀表板的資料全部來自即時監測；collector 沒開時，頁面只會顯示「需先啟用 metrics」。
2. 啟動 WebTerm 時加上環境變數 `WEBTERM_DASHBOARD=true`：
   - Linux（systemd）：在 `[Service]` 加 `Environment=WEBTERM_DASHBOARD=true`，再 `sudo systemctl daemon-reload && sudo systemctl restart webterm`。
   - Windows（PowerShell，目前視窗）：`$env:WEBTERM_DASHBOARD="true"; .\webterm.exe`；要長期生效可設為使用者環境變數：`[Environment]::SetEnvironmentVariable("WEBTERM_DASHBOARD","true","User")`，再重新啟動 WebTerm。
3. 用手機瀏覽器開啟 `https://你的網址/dashboard`，登入後會自動回到儀表板。
   - Android Chrome：右上選單 →「加到主畫面」或「安裝應用程式」。
   - iPhone Safari：分享按鈕 →「加入主畫面」。
   之後從主畫面圖示開啟即為全螢幕。手機安裝需要 HTTPS（見上方反向代理說明）。
4. 啟用後，WebTerm 左下角選單會多一個「儀表板」入口。

**畫面內容**

- 頂部摘要：紅／黃／正常台數、資料時間與延遲秒數、collector 狀態。
- 進行中告警：紅色在前，點一下開啟該主機詳情。
- 主機磚牆：依 WebTerm 分組顯示，異常的分組與主機排最前；每格顯示 load/核、CPU、記憶體、磁碟最高使用率。
- 主機詳情：1／6／24 小時趨勢、CPU 與 iowait、記憶體與 swap、各掛載點磁碟、失敗的服務、最忙的程序，以及依規則產生的初步診斷（例如 load 高且 iowait 高 → 多半在等 NFS／磁碟 I/O；load 高且 CPU 高 → 多半是流量或爬蟲）。
- 頁面在前景時每 30 秒更新，切到背景自動暫停。

**設定（儀表板右上角齒輪）**

| 設定 | 預設 | 說明 |
| :--- | :--- | :--- |
| 要顯示的分組 | 全部 | 勾選上層分組會包含其下子分組 |
| 磁碟黃燈／紅燈 | 90％／95％ | 只影響儀表板燈號；告警本身依「即時監測」門檻 |
| load/核 黃燈／紅燈 | 1.5／2.5 | |
| iowait 偏高、CPU 忙碌、記憶體黃燈 | 20％、80％、90％ | 用於燈號與診斷建議 |
| 更新間隔 | 30 秒 | 15–300 秒 |
| 不顯示的主機 | 空白 | 每行一個主機名稱、IP 或 IP:port |
| 已知事項 | 空白 | 每行「主機關鍵字 \| 說明」，會標示在符合的主機上 |

唯讀快照掛載（`.snapshot`、`.snapshots`、`.zfs/snapshot`）永遠顯示 100％，collector 1.0.1 起不再收集，也不會觸發磁碟告警。

---

## 快速使用指南

1. **初始化與強化安全**：
   - 開啟網址建立管理員帳號並登入。
   - 點左下角 **「安全」** 啟用 **2FA 兩步驟驗證**。
   - 點左下角 **「設定」** 調整配色主題、字體大小與滑鼠操作習慣。
2. **建立或匯入主機**：
   - 點左上角 **「站臺管理員」** 新增主機、設定分組、預設本地／遠端目錄與跳板機。
   - 或到 **「設定 → 資料匯入與備份」** 匯入現有的 WindTerm／FileZilla 設定檔。
3. **終端機與 SFTP 作業**：
   - 從首頁「最近連線主機」或左側清單點擊主機開啟分頁。
   - 右上角可隨時切換 **「終端機」／「分割」／「SFTP」**。
   - 需要對多台主機下同一道指令時，點分頁列最右側的 **「群發指令」**。
   - 隨時點分頁列最左側的 **「首頁」** 或左上角 `WebTerm` 標題即可返回儀表板（已開分頁維持背景連線）。
4. **串接自動化巡檢 API v1**：
   - 點左下角 **「安全 → API 金鑰」** 產生 `wt_live_` 金鑰（建議勾選 `hosts:read`、`exec:readonly` 並填入授權分組）。
   - 點「一鍵複製串接說明」即可直接交給 AI 代理或排程腳本呼叫，並可於 **「安全 → API 稽核」** 檢視所有允許與被封鎖的呼叫紀錄。

---

## 安全注意事項與常見問題

- **務必備份 `data/` 目錄（尤其是 `.master.key`）**：遺失 `.master.key` 將無法解密資料庫內已儲存的主機密碼與私鑰。
- **瀏覽器變成下載檔案**：反向代理未正確套用，請檢查 Nginx 設定是否載入 proxy 設定檔。
- **網頁打得開但終端機無畫面**：反向代理未轉發 WebSocket，請確認已設定 `Upgrade` 與 `Connection "upgrade"`。
- **Linux 服務出現 `status=203/EXEC`**：確認 `/opt/webterm/webterm` 是檔案（非資料夾）且已執行 `chmod +x`。
- **測試 SSH 連線逾時**：代表 WebTerm 所在主機連不到目標 IP 的 22 埠，請先在 WebTerm 主機執行 `nc -zv <目標IP> 22` 確認網路與白名單。

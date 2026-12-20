# WebTerm — 網頁版 SSH 終端機（類 WindTerm）

一個可部署在網路主機、透過瀏覽器直接操作的輕量級 Web SSH 管理系統。後端採用 **Go**（純 Go SQLite + 原生 SSH + WebSocket，無外部執行環境依賴），前端採用 **React + TypeScript + xterm.js** 並內嵌於單一執行檔中。

> **文件**：[安裝說明](web/src/docs/INSTALL.md)｜[使用教學](web/src/docs/USER-GUIDE.md)（同樣的內容也在系統首頁的「使用教學／安裝說明」可直接閱讀）

## 主要功能

- **系統安全與登入保護**：管理員帳號（bcrypt 雜湊）、TOTP 2FA 雙重驗證、HttpOnly Session Cookie、登入失敗限流與登入日誌查詢。
- **站臺管理員與多格式匯入／備份**：支援分組管理、多層跳板機（ProxyJump，最多 5 層）、匯入 WindTerm `user.sessions` 與 FileZilla `sitemanager.xml`（含帳密與本地／遠端目錄），以及 AES-256-GCM 加密備份匯出／還原。
- **多分頁 SSH 終端機**：頁籤拖曳排序、右鍵批次關閉、F5 重整自動還原分頁、底部群發指令列、常用指令庫、PuTTY 經典滑鼠模式（反白自動複製／右鍵貼上＋多行防呆）與手機 PWA 觸控快捷列。
- **FileZilla 風格雙欄 SFTP 與線上編輯器**：左右雙欄連動、檔案大小差異對齊、Ctrl／Shift／Ctrl+A 檔案與資料夾批次上下傳與刪除、遠端檔案新建、權限設定（chmod 含遞迴）、複製遠端路徑、分割模式雙向路徑同步，以及內建 CodeMirror 6 多語言語法高亮編輯器（含 PHP、Smarty/TPL、conf、全螢幕、搜尋取代）。
- **FreeFileSync 風格目錄同步**：支援更新／鏡像／雙向三種模式、萬用字元排除規則與執行前差異預覽。
- **即時監測 Metrics API（第二期）**：伺服器端以固定唯讀腳本定時 SSH 收集主機 load／CPU／iowait／PSI／記憶體／磁碟／服務狀態（不需安裝 agent），保存 7 天原始資料＋30 天 5 分鐘彙總，內建門檻告警引擎；Muse 以 `metrics:read` 權限查詢 `/api/v1/metrics`、`/api/v1/alerts`。詳見 [METRICS.md](METRICS.md)。
- **Automation API**：唯讀診斷白名單（版本化、可查詢）、非同步 job（狀態／取消／增量輸出）、具名修復動作（apt 升級、reboot、服務重啟等；預設停用、L3 需維護窗口、逐筆稽核，見 [REMEDIATION.md](REMEDIATION.md)）、主機標籤與中繼資料。詳見 [AUTOMATION-API.md](AUTOMATION-API.md)。
- **WebTerm 專用 SSH 金鑰登入**：WebTerm 產生 Ed25519 金鑰（私鑰加密保存、不可匯出），逐台確認後一鍵安裝公鑰；每台可選密碼／金鑰優先（失敗退回密碼並記錄）／只用金鑰，支援金鑰輪替。詳見 [SSH-KEYS.md](SSH-KEYS.md)。
- **內網網頁代理與雲端偏好設定**：透過 WebTerm 主機代理瀏覽網段受限面板（如 aaPanel）；6 套深／淺色主題與字體大小設定同步儲存於後端資料庫。

---

## 本機執行（Windows）

```powershell
# 重新建置前端與 Windows 執行檔
.\build.ps1

# 啟動 WebTerm（預設監聽 http://localhost:8080）
.\webterm.exe
```

啟動後在瀏覽器開啟 `http://localhost:8080`，首次進入會要求建立管理員帳號。

---

## 部署到 Linux 網路主機

### 1. 在 Windows 交叉編譯 Linux 單一執行檔

```powershell
.\build-linux.ps1
```

會產生 `webterm-linux-amd64`（單一執行檔，已內嵌前端介面，Linux 主機不需安裝 Go 或 Node.js）。

### 2. 上傳至 Linux 主機並設定權限

```bash
mkdir -p /opt/webterm/data
# 將 webterm-linux-amd64 上傳至 /opt/webterm/webterm
chmod +x /opt/webterm/webterm
```

### 3. 設定 systemd 常駐服務

建立 `/etc/systemd/system/webterm.service`：

```ini
[Unit]
Description=WebTerm Web SSH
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

啟用服務：

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now webterm
```

### 4. 搭配 Nginx 或 Caddy 掛載 HTTPS / WSS（強烈建議）

> 對外公開時務必使用 HTTPS / WSS，確保登入帳密與 SSH 終端機內容全程加密。

**Caddy 範例（自動申請 SSL 憑證，最簡單）：**

```caddy
ssh.yourdomain.com {
    reverse_proxy 127.0.0.1:8080
}
```

**Nginx 範例（含 WebSocket 轉發）：**

```nginx
server {
    listen 443 ssl http2;
    server_name ssh.yourdomain.com;

    # ssl_certificate ...
    # ssl_certificate_key ...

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
    }
}
```

---

## 環境變數說明

| 環境變數 | 預設值 | 說明 |
| :--- | :--- | :--- |
| `WEBTERM_ADDR` | `:8080` | 監聽位址與埠號（部署在反向代理後方建議設 `127.0.0.1:8080`） |
| `WEBTERM_DATA_DIR` | `./data` | SQLite 資料庫與加密主金鑰（`.master.key`）存放目錄 |
| `WEBTERM_MASTER_KEY` | 自動產生 | 選填，64 位十六進位字串（32 bytes），用於加密儲存的主機帳密與私鑰 |
| `WEBTERM_SECURE_COOKIE` | `false` | 設為 `true` 強制 Cookie 僅透過 HTTPS 傳送（自動也會偵測 `X-Forwarded-Proto: https`） |
| `WEBTERM_METRICS_DISABLED` | `false` | 設為 `true` 時不啟動即時監測 collector（監測範圍、排除清單等其餘設定在 UI「安全設定 → 即時監測」） |

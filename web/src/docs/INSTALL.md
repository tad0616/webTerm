# WebTerm 安裝說明

WebTerm 是**單一執行檔**（已內嵌前端介面、內建 SQLite 資料庫），**不需要**安裝 Node.js、Go、MySQL 或任何執行環境，下載或編譯後直接執行即可。

> [!NOTE] 以下步驟中的 `webterm.exe` 為 Windows 版、`webterm-linux-amd64` 為 Linux 版，兩者功能完全相同。

## 零、讓 AI 幫你自動安裝（複製提示詞）

如果你有使用 **Antigravity、Claude Code、Codex、Cursor** 等 AI 助手，直接複製下方提示詞貼給 AI 即可自動完成安裝：

**Windows 本機安裝：**

```text
請幫我安裝並啟動 WebTerm（https://github.com/tad0616/webTerm.git）：
1. 先問我要安裝在哪個資料夾（預設 C:\webTerm），再用 git clone 下載專案。
2. 檢查電腦是否已安裝 Go（版本依 go.mod）與 Node.js 20+，若缺少請協助安裝。
3. 執行 .\build.ps1 編譯前端與 webterm.exe。
4. 問我只要單機本機使用（直接啟動 .\webterm.exe），還是要安裝開機自動啟動的工作匣圖示與反向通道（若需要，協助複製 webterm.local.example.ps1 為 webterm.local.ps1 並執行 .\install-autostart.ps1）。
5. 啟動完成後確認 http://localhost:8080 可正常回應，並提醒我首次開啟要建立管理員帳號與啟用 2FA。
```

**Linux 伺服器部署：**

```text
請幫我在這台 Linux 主機安裝並部署 WebTerm（https://github.com/tad0616/webTerm.git），請參考專案內的 web/src/docs/INSTALL.md：
1. 取得或編譯 webterm-linux-amd64，放到 /opt/webterm/webterm（確認是檔案且 chmod +x），並建立 /opt/webterm/data。
2. 建立並啟用 /etc/systemd/system/webterm.service（監聽 127.0.0.1:8080、設定 WEBTERM_SECURE_COOKIE=true），以 curl -I http://127.0.0.1:8080/ 確認回傳 200 OK。
3. 詢問我的網域名稱與偏好的網頁伺服器（Caddy、Nginx 或 aaPanel），協助設定 HTTPS 反向代理與 WebSocket 轉發（client_max_body_size 512M）。
4. 驗證 https://<網域>/ 回傳 text/html 後回報給我，並提醒我建立管理員帳號與啟用 2FA。
```

## 一、取得執行檔

### 方式 A：直接取得已編譯好的執行檔（最簡單）

向提供者索取下列任一檔案即可：

- Windows：`webterm.exe`
- Linux（x86_64）：`webterm-linux-amd64`

### 方式 B：自行從原始碼編譯

編譯環境需安裝 **Go（版本以 `go.mod` 為準）** 與 **Node.js 20 以上**（只有編譯的電腦需要，執行的電腦不需要）。

```powershell
# Windows：產生 webterm.exe
.\build.ps1

# Windows：交叉編譯 Linux 版 webterm-linux-amd64
.\build-linux.ps1
```

## 二、在 Windows 上執行

1. 將 `webterm.exe` 放到任一資料夾（例如 `C:\webterm\`）。
2. 雙擊或在 PowerShell 執行：

```powershell
.\webterm.exe
```

3. 用瀏覽器開啟 `http://localhost:8080`。
4. **首次進入會要求建立管理員帳號**，設定完成後即可登入使用。

資料（資料庫與加密金鑰）會存放在執行檔旁的 `data` 資料夾。

### 常駐與工作匣（選用，進階）

專案內附 `install-autostart.ps1`，可建立 Windows 開機自動啟動的工作匣圖示（綠／黃／紅燈顯示狀態，右鍵可啟動、停止、重新啟動與重新編譯）。

```powershell
.\install-autostart.ps1      # 安裝開機自動啟動
.\uninstall-autostart.ps1    # 移除
```

> [!WARNING] 工作匣腳本同時會維持一條「SSH 反向通道」，請先將 `webterm.local.example.ps1` 複製為 `webterm.local.ps1` 並填入你的 `$WebTermTunnelHost` 與 `$WebTermPublicUrl`（此檔已加入 `.gitignore`，不會進 Git）。只想在本機單機使用，直接執行 `webterm.exe` 即可，不需要這一節。

### 搭配反向通道讓外網使用（選用，進階）

若 WebTerm 所在的電腦在內網（例如辦公室桌機），又想從外面連回來：在可對外的主機上設定好 HTTPS 反向代理（見下方「三、Linux」第 3 項），再讓內網電腦主動建立 `ssh -N -R 8080:127.0.0.1:8080 使用者@公開主機` 的反向通道即可。公開主機的反向代理要轉發到 `127.0.0.1:8080`。

## 三、在 Linux（Ubuntu / Debian 等）上執行

### 1. 上傳並設定權限

```bash
sudo mkdir -p /opt/webterm/data
# 將 webterm-linux-amd64 上傳為 /opt/webterm/webterm
sudo chmod +x /opt/webterm/webterm
```

> [!WARNING] 請確認 `/opt/webterm/webterm` 是**檔案**而不是資料夾；若出現 `status=203/EXEC` 通常就是路徑或權限錯誤。

### 2. 建立 systemd 常駐服務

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

啟用並確認狀態：

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now webterm
sudo systemctl status webterm --no-pager
curl -I http://127.0.0.1:8080/
```

### 3. 用 Nginx / Caddy 提供 HTTPS（強烈建議）

> [!IMPORTANT] 對外公開時務必使用 **HTTPS**，否則登入密碼與終端機內容會以明碼傳輸，且部分功能（例如右鍵貼上、安裝成 App）需要 HTTPS 才能運作。

**Caddy（自動申請憑證，最簡單）：**

```caddy
ssh.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

**Nginx（必須轉發 WebSocket）：**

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

> [!TIP] 使用 aaPanel（寶塔）時，請在網站的「反向代理」新增目標 `http://127.0.0.1:8080`，並確認網站設定檔有載入 `vhost/nginx/proxy/<網域>/*.conf`，否則可能出現「下載檔案而不是顯示網頁」的狀況。

## 四、環境變數

| 環境變數 | 預設值 | 說明 |
| :--- | :--- | :--- |
| `WEBTERM_ADDR` | `:8080` | 監聽位址與埠號。放在反向代理後面建議用 `127.0.0.1:8080` |
| `WEBTERM_DATA_DIR` | `./data` | 資料庫與加密主金鑰存放目錄 |
| `WEBTERM_MASTER_KEY` | 自動產生 | 選填，64 字元十六進位（32 bytes），用來加密儲存的帳密與私鑰 |
| `WEBTERM_SECURE_COOKIE` | `false` | 設為 `true` 時 Cookie 只經由 HTTPS 傳送 |

## 五、安全注意事項

- **請備份 `data` 資料夾**（特別是 `.master.key`）：遺失金鑰會導致已儲存的主機密碼與私鑰無法解密。
- 建議首次登入後立刻到左下角 **「安全」** 啟用 **2FA 雙重驗證**。
- 若只想給自己人使用，可再用防火牆或反向代理限制可連入的 IP 網段。
- 「內網網頁」代理功能會透過 WebTerm 所在主機轉送請求，請只讓可信任的使用者擁有 WebTerm 帳號。

## 六、更新版本

1. 停止服務（`sudo systemctl stop webterm`，或工作匣右鍵「停止」）。
2. 以新的執行檔覆蓋舊檔（**不要動 `data` 資料夾**）。
3. 重新啟動服務。資料庫會在啟動時自動升級。

## 七、常見問題

| 狀況 | 處理方式 |
| :--- | :--- |
| 瀏覽器變成下載檔案 | 反向代理沒有生效，檢查 Nginx 是否載入了代理設定 |
| 連得上網頁但終端機沒反應 | 反向代理未轉發 WebSocket（缺少 `Upgrade` 標頭） |
| `status=203/EXEC` | 執行檔路徑錯誤、不是檔案或沒有執行權限 |
| 「測試 SSH 連線」逾時 | WebTerm 所在主機本身連不到目標主機，請從該主機執行 `nc -zv 目標IP 22` 確認 |
| 忘記管理員密碼 | 停止服務、備份後刪除 `data/webterm.db`，重新建立管理員（**主機清單會一併清空**，請先匯出備份） |

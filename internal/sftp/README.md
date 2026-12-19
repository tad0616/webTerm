# internal/sftp (V2 預留模組)

規劃用於 FileZilla 風格的 SFTP 檔案瀏覽與傳輸功能：
- 複用 `internal/ssh.Dial(...)` 建立 SSH 連線並開啟 `github.com/pkg/sftp` Client。
- 複用 `internal/store` 的主機憑證與 `internal/auth` 的權限驗證。
- 預計提供：目錄瀏覽、拖拉上傳／下載串流、重新命名／刪除／建立資料夾、雙遠端主機對傳與傳輸佇列進度回報。

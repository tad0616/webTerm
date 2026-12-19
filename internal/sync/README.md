# internal/sync (V3 預留模組)

規劃用於 FreeFileSync 風格的目錄比對與檔案同步引擎：
- 複用 `internal/ssh` 與 `internal/sftp` 抽象檔案系統介面（支援本機、遠端 SFTP、以及雙遠端主機）。
- 預計提供：目錄遞迴掃描、時間／大小／雜湊差異比對預覽（新增、覆蓋、刪除）、單向鏡像與雙向同步策略、goroutine 併發傳輸與即時進度串流。

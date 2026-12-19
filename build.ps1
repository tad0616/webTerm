$ErrorActionPreference = "Stop"
$env:Path = "C:\Program Files\Go\bin;$env:Path"

Write-Host "[1/2] 建置前端介面 (web/dist)..." -ForegroundColor Cyan
Push-Location "$PSScriptRoot\web"
npm run build
Pop-Location

Write-Host "[2/2] 編譯 Windows 單一執行檔 (webterm.exe)..." -ForegroundColor Cyan
$env:CGO_ENABLED = "0"
go build -ldflags="-s -w" -o "$PSScriptRoot\webterm.exe" ./cmd/webterm

Write-Host "完成！可直接執行 .\webterm.exe 啟動服務 (預設 http://localhost:8080)" -ForegroundColor Green

$ErrorActionPreference = "Stop"
$env:Path = "C:\Program Files\Go\bin;$env:Path"

Write-Host "[1/2] 建置前端介面 (web/dist)..." -ForegroundColor Cyan
Push-Location "$PSScriptRoot\web"
npm run build
Pop-Location

Write-Host "[2/2] 交叉編譯 Linux amd64 單一執行檔 (webterm-linux-amd64)..." -ForegroundColor Cyan
$env:CGO_ENABLED = "0"
$env:GOOS = "linux"
$env:GOARCH = "amd64"
go build -ldflags="-s -w" -o "$PSScriptRoot\webterm-linux-amd64" ./cmd/webterm

Remove-Item Env:GOOS -ErrorAction SilentlyContinue
Remove-Item Env:GOARCH -ErrorAction SilentlyContinue

Write-Host "完成！請將 webterm-linux-amd64 上傳至 Linux 主機即可執行。" -ForegroundColor Green

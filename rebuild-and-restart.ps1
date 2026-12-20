# 一鍵停止服務 -> 執行 build.ps1 -> 重新啟動 WebTerm 與反向通道
$ErrorActionPreference = "Stop"
$RootDir = $PSScriptRoot
$BuildScript = Join-Path $RootDir "build.ps1"
$TunnelScript = Join-Path $RootDir "start-webterm-tunnel.ps1"
$ExePath = Join-Path $RootDir "webterm.exe"
$DataDir = Join-Path $RootDir "data"

# 本機設定（不進 git）
$LocalConfig = Join-Path $RootDir "webterm.local.ps1"
if (Test-Path $LocalConfig) { . $LocalConfig }
$TunnelHostName = if ($WebTermTunnelHost) { ($WebTermTunnelHost -split "@")[-1] } else { "" }

Write-Host "=== WebTerm 一鍵重新編譯與更新 ===" -ForegroundColor Cyan

Write-Host "[1/3] 正在停止現有 WebTerm 與通道服務..." -ForegroundColor Yellow
Stop-ScheduledTask -TaskName "WebTerm-Tunnel" -ErrorAction SilentlyContinue
Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" -ErrorAction SilentlyContinue |
    Where-Object { $_.CommandLine -like "*start-webterm-tunnel.ps1*" } |
    ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
Get-CimInstance Win32_Process -Filter "Name='ssh.exe'" -ErrorAction SilentlyContinue |
    Where-Object { $TunnelHostName -and $_.CommandLine -like "*$TunnelHostName*" -and $_.CommandLine -like "*-R *" } |
    ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
Get-Process -Name "webterm" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
Start-Sleep -Milliseconds 600

Write-Host "[2/3] 正在執行 build.ps1..." -ForegroundColor Cyan
try {
    & $BuildScript
    if ($LASTEXITCODE -ne 0) {
        throw "build.ps1 結束碼為 $LASTEXITCODE"
    }
} catch {
    Write-Host "`n編譯失敗：$($_.Exception.Message)" -ForegroundColor Red
    Read-Host "請按 Enter 鍵關閉視窗"
    exit 1
}

Write-Host "[3/3] 編譯完成，正在重新啟動服務..." -ForegroundColor Green
$env:WEBTERM_ADDR = "127.0.0.1:8080"
$env:WEBTERM_DATA_DIR = $DataDir
Start-Process -FilePath $ExePath -WorkingDirectory $RootDir -WindowStyle Hidden
Start-Sleep -Milliseconds 400
Start-Process -FilePath "powershell.exe" `
    -ArgumentList "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$TunnelScript`"" `
    -WorkingDirectory $RootDir `
    -WindowStyle Hidden

Write-Host "`n更新與重啟完成！2 秒後自動關閉視窗..." -ForegroundColor Green
Start-Sleep -Seconds 2

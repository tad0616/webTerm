# 註冊開機自動啟動「WebTerm 工作匣圖示」（含自動啟動 webterm.exe 與反向通道，無黑窗）
$ErrorActionPreference = "Stop"

$TaskName = "WebTerm-Tray"
$OldTaskName = "WebTerm-Tunnel"
$VbsPath = Join-Path $PSScriptRoot "webterm-tray.vbs"

if (-not (Test-Path $VbsPath)) {
    throw "找不到 $VbsPath"
}

# 移除舊的純通道任務，改由工作匣統一管理
Stop-ScheduledTask -TaskName $OldTaskName -ErrorAction SilentlyContinue
Unregister-ScheduledTask -TaskName $OldTaskName -Confirm:$false -ErrorAction SilentlyContinue

$action = New-ScheduledTaskAction `
    -Execute "wscript.exe" `
    -Argument "`"$VbsPath`"" `
    -WorkingDirectory $PSScriptRoot

$trigger = New-ScheduledTaskTrigger -AtLogOn -User $env:USERNAME
$settings = New-ScheduledTaskSettingsSet `
    -AllowStartIfOnBatteries `
    -DontStopIfGoingOnBatteries `
    -ExecutionTimeLimit (New-TimeSpan -Days 0) `
    -MultipleInstances IgnoreNew

Register-ScheduledTask `
    -TaskName $TaskName `
    -Action $action `
    -Trigger $trigger `
    -Settings $settings `
    -Description "登入時自動啟動 WebTerm 工作匣圖示、本機服務與 SSH 反向通道" `
    -Force | Out-Null

Write-Host "已註冊開機自動啟動：$TaskName" -ForegroundColor Green
Write-Host "正在啟動工作匣圖示..." -ForegroundColor Cyan
Start-ScheduledTask -TaskName $TaskName
Write-Host "完成！請查看螢幕右下角工作匣的 >_ 小圖示。" -ForegroundColor Green

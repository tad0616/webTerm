# 停止並移除 WebTerm 開機自動啟動任務
foreach ($name in @("WebTerm-Tray", "WebTerm-Tunnel")) {
    Stop-ScheduledTask -TaskName $name -ErrorAction SilentlyContinue
    Unregister-ScheduledTask -TaskName $name -Confirm:$false -ErrorAction SilentlyContinue
}
Write-Host "已移除 WebTerm 開機自動啟動任務。" -ForegroundColor Yellow

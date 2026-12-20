# WebTerm System Tray Controller (Windows 11)
# 右下角工作匣小圖示：即時顯示狀態燈號、一鍵啟動／停止／重啟 WebTerm 與 SSH 反向通道。

Add-Type -AssemblyName System.Windows.Forms
Add-Type -AssemblyName System.Drawing

$RootDir = $PSScriptRoot
$ExePath = Join-Path $RootDir "webterm.exe"
$TunnelScript = Join-Path $RootDir "start-webterm-tunnel.ps1"
$RebuildScript = Join-Path $RootDir "rebuild-and-restart.ps1"
$DataDir = Join-Path $RootDir "data"
$LogFile = Join-Path $DataDir "tunnel.log"
$LocalUrl = "http://localhost:8080"

# 本機設定（不進 git）：$WebTermTunnelHost、$WebTermPublicUrl，範本見 webterm.local.example.ps1
$LocalConfig = Join-Path $RootDir "webterm.local.ps1"
if (Test-Path $LocalConfig) { . $LocalConfig }
$RemoteUrl = $WebTermPublicUrl
$TunnelHostName = if ($WebTermTunnelHost) { ($WebTermTunnelHost -split "@")[-1] } else { "" }

# Prevent duplicate tray instances using a named Mutex
$createdNew = $false
$mutex = New-Object System.Threading.Mutex($true, "Global\WebTermTrayControllerMutex", [ref]$createdNew)
if (-not $createdNew) {
    exit 0
}

function New-StatusIcon([System.Drawing.Color]$BgColor) {
    $bmp = New-Object System.Drawing.Bitmap(32, 32)
    $g = [System.Drawing.Graphics]::FromImage($bmp)
    $g.SmoothingMode = [System.Drawing.Drawing2D.SmoothingMode]::AntiAlias
    $g.Clear([System.Drawing.Color]::Transparent)

    $brush = New-Object System.Drawing.SolidBrush($BgColor)
    $g.FillEllipse($brush, 2, 2, 28, 28)

    $pen = New-Object System.Drawing.Pen([System.Drawing.Color]::FromArgb(220, 255, 255, 255), 2)
    $g.DrawEllipse($pen, 3, 3, 26, 26)

    # Draw ">_" terminal symbol
    $font = New-Object System.Drawing.Font("Consolas", 12, [System.Drawing.FontStyle]::Bold)
    $textBrush = New-Object System.Drawing.SolidBrush([System.Drawing.Color]::White)
    $sf = New-Object System.Drawing.StringFormat
    $sf.Alignment = [System.Drawing.StringAlignment]::Center
    $sf.LineAlignment = [System.Drawing.StringAlignment]::Center
    $g.DrawString(">_", $font, $textBrush, (New-Object System.Drawing.RectangleF(0, 0, 32, 32)), $sf)

    $g.Dispose()
    $brush.Dispose()
    $pen.Dispose()
    $font.Dispose()
    $textBrush.Dispose()

    $hIcon = $bmp.GetHicon()
    $icon = [System.Drawing.Icon]::FromHandle($hIcon)
    return $icon
}

$IconGreen  = New-StatusIcon ([System.Drawing.Color]::FromArgb(255, 16, 185, 129))  # Running + Tunnel
$IconYellow = New-StatusIcon ([System.Drawing.Color]::FromArgb(255, 245, 158, 11))  # WebTerm only
$IconRed    = New-StatusIcon ([System.Drawing.Color]::FromArgb(255, 239, 68, 68))   # Stopped

function Get-TunnelDaemonProcs {
    Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" -ErrorAction SilentlyContinue |
        Where-Object { $_.CommandLine -like "*start-webterm-tunnel.ps1*" }
}

function Get-TunnelSshProcs {
    Get-CimInstance Win32_Process -Filter "Name='ssh.exe'" -ErrorAction SilentlyContinue |
        Where-Object { $TunnelHostName -and $_.CommandLine -like "*$TunnelHostName*" -and $_.CommandLine -like "*-R *" }
}

function Get-ServiceState {
    $webRunning = [bool](Get-Process -Name "webterm" -ErrorAction SilentlyContinue)
    $tunnelRunning = [bool](Get-TunnelSshProcs)
    return [pscustomobject]@{
        WebTerm = $webRunning
        Tunnel  = $tunnelRunning
    }
}

function Start-AllServices {
    if (-not (Get-Process -Name "webterm" -ErrorAction SilentlyContinue)) {
        if (Test-Path $ExePath) {
            $env:WEBTERM_ADDR = "127.0.0.1:8080"
            $env:WEBTERM_DATA_DIR = $DataDir
            Start-Process -FilePath $ExePath -WorkingDirectory $RootDir -WindowStyle Hidden
        }
    }
    if (-not (Get-TunnelDaemonProcs)) {
        if (Test-Path $TunnelScript) {
            Start-Process -FilePath "powershell.exe" `
                -ArgumentList "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File `"$TunnelScript`"" `
                -WorkingDirectory $RootDir `
                -WindowStyle Hidden
        }
    }
}

function Stop-AllServices {
    Stop-ScheduledTask -TaskName "WebTerm-Tunnel" -ErrorAction SilentlyContinue
    foreach ($p in (Get-TunnelDaemonProcs)) {
        Stop-Process -Id $p.ProcessId -Force -ErrorAction SilentlyContinue
    }
    foreach ($p in (Get-TunnelSshProcs)) {
        Stop-Process -Id $p.ProcessId -Force -ErrorAction SilentlyContinue
    }
    Get-Process -Name "webterm" -ErrorAction SilentlyContinue | Stop-Process -Force -ErrorAction SilentlyContinue
}

# Build Tray Icon & Context Menu
$notify = New-Object System.Windows.Forms.NotifyIcon
$notify.Icon = $IconYellow
$notify.Text = "WebTerm — 檢查狀態中..."
$notify.Visible = $true

$menu = New-Object System.Windows.Forms.ContextMenuStrip

$miStatus = New-Object System.Windows.Forms.ToolStripMenuItem("狀態：檢查中...")
$miStatus.Enabled = $false

$miOpenLocal = New-Object System.Windows.Forms.ToolStripMenuItem("開啟本機網頁 (localhost:8080)")
$miOpenLocal.Add_Click({ Start-Process $LocalUrl })

$remoteLabel = if ($RemoteUrl) { "開啟線上網址 ($(([uri]$RemoteUrl).Host))" } else { "開啟線上網址（未設定 webterm.local.ps1）" }
$miOpenRemote = New-Object System.Windows.Forms.ToolStripMenuItem($remoteLabel)
$miOpenRemote.Enabled = [bool]$RemoteUrl
$miOpenRemote.Add_Click({ if ($RemoteUrl) { Start-Process $RemoteUrl } })

$miStart = New-Object System.Windows.Forms.ToolStripMenuItem("啟動服務 (WebTerm + 通道)")
$miStart.Add_Click({
    Start-AllServices
    Start-Sleep -Milliseconds 600
    & $updateUI
})

$miStop = New-Object System.Windows.Forms.ToolStripMenuItem("停止服務")
$miStop.Add_Click({
    Stop-AllServices
    Start-Sleep -Milliseconds 400
    & $updateUI
})

$miRestart = New-Object System.Windows.Forms.ToolStripMenuItem("重新啟動服務")
$miRestart.Add_Click({
    Stop-AllServices
    Start-Sleep -Milliseconds 500
    Start-AllServices
    Start-Sleep -Milliseconds 600
    & $updateUI
})

$miRebuild = New-Object System.Windows.Forms.ToolStripMenuItem("重新編譯並更新 (build.ps1)")
$miRebuild.Add_Click({
    if (Test-Path $RebuildScript) {
        Start-Process -FilePath "powershell.exe" `
            -ArgumentList "-NoProfile -ExecutionPolicy Bypass -File `"$RebuildScript`"" `
            -WorkingDirectory $RootDir
    } else {
        [System.Windows.Forms.MessageBox]::Show("找不到 rebuild-and-restart.ps1", "WebTerm", "OK", "Error") | Out-Null
    }
})

$miLog = New-Object System.Windows.Forms.ToolStripMenuItem("查看通道日誌 (tunnel.log)")
$miLog.Add_Click({
    if (Test-Path $LogFile) {
        Start-Process "notepad.exe" -ArgumentList "`"$LogFile`""
    } else {
        [System.Windows.Forms.MessageBox]::Show("目前尚未產生日誌檔。", "WebTerm", "OK", "Information") | Out-Null
    }
})

$miExit = New-Object System.Windows.Forms.ToolStripMenuItem("關閉工作匣圖示")
$miExit.Add_Click({
    $timer.Stop()
    $notify.Visible = $false
    $notify.Dispose()
    [System.Windows.Forms.Application]::Exit()
})

$menu.Items.Add($miStatus) | Out-Null
$menu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator)) | Out-Null
$menu.Items.Add($miOpenLocal) | Out-Null
$menu.Items.Add($miOpenRemote) | Out-Null
$menu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator)) | Out-Null
$menu.Items.Add($miStart) | Out-Null
$menu.Items.Add($miStop) | Out-Null
$menu.Items.Add($miRestart) | Out-Null
$menu.Items.Add($miRebuild) | Out-Null
$menu.Items.Add((New-Object System.Windows.Forms.ToolStripSeparator)) | Out-Null
$menu.Items.Add($miLog) | Out-Null
$menu.Items.Add($miExit) | Out-Null

$notify.ContextMenuStrip = $menu
$notify.Add_DoubleClick({ Start-Process $LocalUrl })

$updateUI = {
    $st = Get-ServiceState
    if ($st.WebTerm -and $st.Tunnel) {
        $notify.Icon = $IconGreen
        $notify.Text = "WebTerm：執行中 (遠端通道已連線)"
        $miStatus.Text = "狀態：執行中 ● 本機 + 遠端通道"
        $miStart.Enabled = $false
        $miStop.Enabled = $true
    } elseif ($st.WebTerm) {
        $notify.Icon = $IconYellow
        $notify.Text = "WebTerm：僅本機執行中 (通道未連線)"
        $miStatus.Text = "狀態：僅本機執行（通道未連線）"
        $miStart.Enabled = $true
        $miStop.Enabled = $true
    } else {
        $notify.Icon = $IconRed
        $notify.Text = "WebTerm：已停止"
        $miStatus.Text = "狀態：已停止"
        $miStart.Enabled = $true
        $miStop.Enabled = $false
    }
}

# Auto-start services on tray launch
Start-AllServices
Start-Sleep -Milliseconds 500
& $updateUI

$timer = New-Object System.Windows.Forms.Timer
$timer.Interval = 3000
$timer.Add_Tick($updateUI)
$timer.Start()

[System.Windows.Forms.Application]::Run()
$mutex.ReleaseMutex()
$mutex.Dispose()

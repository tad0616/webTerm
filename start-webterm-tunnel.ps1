# WebTerm + SSH Reverse Tunnel Auto-Reconnect Daemon (Win11)
# 同時守護本機 webterm.exe (127.0.0.1:8080) 與連往 webterm.example.com 的 SSH 反向通道。

param(
    [string]$RemoteHost = "root@webterm.example.com",
    [int]$LocalPort = 8080,
    [int]$RemotePort = 8080,
    [string]$KeyPath = "$env:USERPROFILE\.ssh\id_ed25519",
    [int]$RetrySeconds = 5
)

$ErrorActionPreference = "Continue"
$RootDir = $PSScriptRoot
$ExePath = Join-Path $RootDir "webterm.exe"
$DataDir = Join-Path $RootDir "data"
$LogFile = Join-Path $DataDir "tunnel.log"

if (-not (Test-Path $DataDir)) {
    New-Item -ItemType Directory -Path $DataDir -Force | Out-Null
}

function Write-Log([string]$Message) {
    $ts = Get-Date -Format "yyyy-MM-dd HH:mm:ss"
    $line = "[$ts] $Message"
    try {
        if ((Test-Path $LogFile) -and (Get-Item $LogFile).Length -gt 1MB) {
            Move-Item -Force $LogFile "$LogFile.old"
        }
        Add-Content -Path $LogFile -Value $line -Encoding UTF8
    } catch {}
    Write-Host $line
}

function Ensure-WebTermRunning {
    $running = Get-Process -Name "webterm" -ErrorAction SilentlyContinue
    if (-not $running) {
        if (-not (Test-Path $ExePath)) {
            Write-Log "錯誤：找不到 $ExePath"
            return
        }
        Write-Log "啟動本機 webterm.exe (127.0.0.1:$LocalPort)..."
        $env:WEBTERM_ADDR = "127.0.0.1:$LocalPort"
        $env:WEBTERM_DATA_DIR = $DataDir
        Start-Process -FilePath $ExePath -WorkingDirectory $RootDir -WindowStyle Hidden
        Start-Sleep -Seconds 1
    }
}

Write-Log "=== WebTerm 反向通道守護腳本啟動 ($RemoteHost : $RemotePort -> 127.0.0.1:$LocalPort) ==="

while ($true) {
    Ensure-WebTermRunning

    $sshArgs = @(
        "-N",
        "-o", "BatchMode=yes",
        "-o", "ExitOnForwardFailure=yes",
        "-o", "ServerAliveInterval=30",
        "-o", "ServerAliveCountMax=3",
        "-o", "TCPKeepAlive=yes",
        "-o", "ConnectTimeout=15",
        "-R", "${RemotePort}:127.0.0.1:${LocalPort}"
    )

    if ($KeyPath -and (Test-Path $KeyPath)) {
        $sshArgs = @("-i", $KeyPath) + $sshArgs
    }
    $sshArgs += $RemoteHost

    Write-Log "正在建立 SSH 反向通道至 $RemoteHost ..."
    & ssh @sshArgs
    $code = $LASTEXITCODE
    Write-Log "SSH 通道已中斷 (ExitCode=$code)，將在 $RetrySeconds 秒後自動重連..."
    Start-Sleep -Seconds $RetrySeconds
}

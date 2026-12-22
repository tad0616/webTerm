# WebTerm 本機設定範本
# 複製成 webterm.local.ps1 後填入實際值。webterm.local.ps1 已列在 .gitignore，不會進 git。
# start-webterm-tunnel.ps1、webterm-tray.ps1、rebuild-and-restart.ps1 啟動時會讀取它。

# SSH 反向通道的遠端主機（user@host）
$WebTermTunnelHost = "root@webterm.example.com"

# 對外網址（工作匣選單「開啟線上網址」）
$WebTermPublicUrl = "https://webterm.example.com"

# 選用：啟用手機主機儀表板（/dashboard），詳見 README「手機主機儀表板（選用）」
# $env:WEBTERM_DASHBOARD = "true"

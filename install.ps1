$ErrorActionPreference = "Stop"

$projectRoot = Split-Path -Parent $MyInvocation.MyCommand.Path
$binary = Join-Path $projectRoot "bin\account-router.exe"
$installDir = Join-Path $env:LOCALAPPDATA "Programs\localroute"
$installBinary = Join-Path $installDir "localroute.exe"
$configDir = Join-Path $env:APPDATA "localroute"
$configFile = Join-Path $configDir "router.json"

if (-not (Test-Path -LiteralPath $binary)) {
    throw "Binary not found at $binary. Build first with: go build -o .\bin\account-router.exe .\cmd\router"
}

New-Item -ItemType Directory -Force -Path $installDir | Out-Null
New-Item -ItemType Directory -Force -Path $configDir | Out-Null
Copy-Item -LiteralPath $binary -Destination $installBinary -Force

if (-not (Test-Path -LiteralPath $configFile)) {
    Copy-Item -LiteralPath (Join-Path $projectRoot "config.example.json") -Destination $configFile
}

$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
$entries = @($userPath -split ';' | Where-Object { $_ -and $_.Trim() })
if ($entries -notcontains $installDir) {
    [Environment]::SetEnvironmentVariable("Path", (($entries + $installDir) -join ';'), "User")
}

Write-Host "Installed localroute to $installBinary" -ForegroundColor Green
Write-Host "Config: $configFile"
Write-Host "Open a new CMD or PowerShell window, then type: localroute"

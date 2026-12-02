$ErrorActionPreference = "Stop"

# One-command installer for agy-dc-ai on Windows (PowerShell).
$RepoDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$BinDir = Join-Path $env:LOCALAPPDATA "agy-dc-ai\bin"
$BinPath = Join-Path $BinDir "agy-dc-ai.exe"

if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
    Write-Error "Go 1.26+ is required to build agy-dc-ai from source."
    exit 1
}

Write-Host "==> Building agy-dc-ai.exe..."
New-Item -ItemType Directory -Force -Path $BinDir | Out-Null
Push-Location $RepoDir
try {
    & go build -trimpath -ldflags="-s -w" -o $BinPath .\cmd\agy-dc-ai
    if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
} finally {
    Pop-Location
}
Write-Host "Installed binary: $BinPath"

# Add BinDir to User PATH if missing
$UserPath = [Environment]::GetEnvironmentVariable("Path", "User")
if (-not ($UserPath -split ";" | Where-Object { $_ -eq $BinDir })) {
    $NewPath = if ([string]::IsNullOrWhiteSpace($UserPath)) { $BinDir } else { "$UserPath;$BinDir" }
    [Environment]::SetEnvironmentVariable("Path", $NewPath, "User")
    $env:Path = "$env:Path;$BinDir"
    Write-Host "Added $BinDir to User PATH."
}

Write-Host "==> Installing Startup launcher & Antigravity integration..."
& $BinPath install --sync

Write-Host "==> Installing Antigravity plugin (DC AI Studio, MCP)..."
& $BinPath install-plugin --source (Join-Path $RepoDir "plugin")

Write-Host "==> Running diagnostics..."
& $BinPath doctor

Write-Host ""
Write-Host "Ready!"
Write-Host "  1. Open Antigravity IDE -> right pane -> DC AI Studio"
Write-Host "  2. Account tab -> paste your DC AI API key -> Save key & load models"
Write-Host "     (or from a terminal: agy-dc-ai login)"

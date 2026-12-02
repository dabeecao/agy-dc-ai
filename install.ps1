param(
    [string]$Version = $env:AGY_DC_AI_VERSION,
    [switch]$FromSource,
    [switch]$Release
)

$ErrorActionPreference = "Stop"

# Universal installer for agy-dc-ai on Windows (PowerShell).
# Works both via `irm https://raw.githubusercontent.com/dabeecao/agy-dc-ai/main/install.ps1 | iex`
# and via `.\install.ps1` inside a local repository checkout.

$Repo = if ($env:AGY_DC_AI_REPO) { $env:AGY_DC_AI_REPO } else { "dabeecao/agy-dc-ai" }
$ScriptPath = $MyInvocation.MyCommand.Path
$RepoDir = if (-not [string]::IsNullOrWhiteSpace($ScriptPath)) { Split-Path -Parent $ScriptPath } else { "" }
$BinDir = if ($env:AGY_DC_AI_BIN_DIR) { $env:AGY_DC_AI_BIN_DIR } else { Join-Path $env:LOCALAPPDATA "agy-dc-ai\bin" }
$BinPath = Join-Path $BinDir "agy-dc-ai.exe"

if ($Release -and $FromSource) {
    Write-Error "-Release and -FromSource cannot be used together."
    exit 1
}

$HasLocalSource = (-not [string]::IsNullOrWhiteSpace($RepoDir)) -and `
    (Test-Path (Join-Path $RepoDir "go.mod")) -and `
    (Test-Path (Join-Path $RepoDir "cmd\agy-dc-ai\main.go"))

$UseSource = $false
if ($FromSource) {
    if (-not $HasLocalSource) {
        Write-Error "-FromSource requires running from inside a local agy-dc-ai clone."
        exit 1
    }
    $UseSource = $true
} elseif (-not $Release -and [string]::IsNullOrWhiteSpace($Version) -and $HasLocalSource) {
    $UseSource = $true
}

New-Item -ItemType Directory -Force -Path $BinDir | Out-Null

# Stop any running background gateway so Windows releases the file lock on $BinPath.
$Running = Get-Process -Name "agy-dc-ai" -ErrorAction SilentlyContinue
if ($Running) {
    Write-Host "==> Stopping running agy-dc-ai process before replacing binary..."
    $Running | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Milliseconds 300
}

$TmpDir = Join-Path ([System.IO.Path]::GetTempPath()) ("agy-dc-ai-" + [System.Guid]::NewGuid().ToString("N"))
New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null

try {
    $StagedExe = Join-Path $TmpDir "agy-dc-ai.exe"

    if ($UseSource) {
        if (-not (Get-Command go -ErrorAction SilentlyContinue)) {
            Write-Error "Go 1.26+ is required to build agy-dc-ai from source (or re-run with -Release)."
            exit 1
        }
        Write-Host "==> Syncing embedded plugin assets..."
        $DistPluginDir = Join-Path $RepoDir "internal\plugin\dist"
        if (Test-Path $DistPluginDir) { Remove-Item -Recurse -Force $DistPluginDir }
        New-Item -ItemType Directory -Force -Path $DistPluginDir | Out-Null
        Copy-Item -Recurse -Force (Join-Path $RepoDir "plugin\*") $DistPluginDir

        $PluginJson = Get-Content -Raw (Join-Path $RepoDir "plugin\plugin.json") | ConvertFrom-Json
        $BuildVer = if ($PluginJson.version) { $PluginJson.version } else { "0.2.0" }

        Write-Host "==> Building agy-dc-ai.exe v$BuildVer from source..."
        Push-Location $RepoDir
        try {
            & go build -trimpath -ldflags="-s -w -X main.version=$BuildVer" -o $StagedExe .\cmd\agy-dc-ai
            if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
        } finally {
            Pop-Location
        }
    } else {
        try {
            [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
        } catch {}

        $ArchRaw = ""
        try {
            $ArchRaw = [System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()
        } catch {
            $ArchRaw = "$env:PROCESSOR_ARCHITECTURE".ToLowerInvariant()
        }
        $Arch = switch ($ArchRaw) {
            "x64"   { "amd64" }
            "amd64" { "amd64" }
            "arm64" { "arm64" }
            default {
                Write-Error "Unsupported Windows architecture: $ArchRaw"
                exit 1
            }
        }

        $Asset = "agy-dc-ai-windows-$Arch.exe"
        if (-not [string]::IsNullOrWhiteSpace($Version)) {
            if (-not $Version.StartsWith("v")) { $Version = "v$Version" }
            $BaseUrl = "https://github.com/$Repo/releases/download/$Version"
            Write-Host "==> Downloading agy-dc-ai $Version ($Asset) from GitHub Releases..."
        } else {
            $BaseUrl = "https://github.com/$Repo/releases/latest/download"
            Write-Host "==> Downloading latest agy-dc-ai ($Asset) from GitHub Releases..."
        }

        $SumsPath = Join-Path $TmpDir "SHA256SUMS.txt"
        Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/SHA256SUMS.txt" -OutFile $SumsPath
        Invoke-WebRequest -UseBasicParsing -Uri "$BaseUrl/$Asset" -OutFile $StagedExe

        $ExpectedHash = $null
        foreach ($line in Get-Content $SumsPath) {
            if ($line -match '^\s*([0-9a-fA-F]{64})\s+\*?(.+?)\s*$') {
                if ($Matches[2] -eq $Asset) {
                    $ExpectedHash = $Matches[1].ToLowerInvariant()
                    break
                }
            }
        }
        if (-not $ExpectedHash) {
            Write-Error "SHA256SUMS.txt does not contain checksum for $Asset."
            exit 1
        }
        $ActualHash = (Get-FileHash -Algorithm SHA256 -Path $StagedExe).Hash.ToLowerInvariant()
        if ($ActualHash -ne $ExpectedHash) {
            Write-Error "SHA-256 verification failed for $Asset (got $ActualHash, expected $ExpectedHash)."
            exit 1
        }
        Write-Host "Verified SHA-256 checksum."
    }

    Move-Item -Force -Path $StagedExe -Destination $BinPath
    Write-Host "Installed binary: $BinPath"
} finally {
    if (Test-Path $TmpDir) {
        Remove-Item -Recurse -Force $TmpDir -ErrorAction SilentlyContinue
    }
}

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
if ($UseSource) {
    & $BinPath install-plugin --source (Join-Path $RepoDir "plugin")
} else {
    & $BinPath install-plugin
}

Write-Host "==> Running diagnostics..."
& $BinPath doctor

Write-Host ""
Write-Host "Ready!"
Write-Host "  1. Open Antigravity IDE -> right pane -> DC AI Studio"
Write-Host "  2. Account tab -> paste your DC AI API key -> Save key & load models"
Write-Host "     (or from a terminal: agy-dc-ai login)"
Write-Host "  3. Future updates: agy-dc-ai update"

[CmdletBinding()]
param(
    [ValidateSet('Local', 'Docker')][string]$Mode = 'Local',
    [string]$Config,
    [ValidateRange(0, 65535)][int]$Port = 0
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    if ($Mode -eq 'Docker') {
        if ($Config -or $Port) { throw 'Docker mode uses docker-compose.yml; Config/Port apply to Local mode only' }
        $null = Get-Command docker -ErrorAction Stop
        & docker compose up -d
        if ($LASTEXITCODE -ne 0) { throw 'docker compose up failed' }
        & docker compose ps
        if ($LASTEXITCODE -ne 0) { throw 'docker compose ps failed' }
        Write-Output 'Docker startup requested; health endpoint: http://localhost:8449/health'
        return
    }
    if (!$Config) {
        $Config = if (Test-Path -LiteralPath 'configs/config.yaml') { 'configs/config.yaml' } else { 'configs/config.clean.yaml' }
    }
    if (!(Test-Path -LiteralPath $Config -PathType Leaf)) { throw "Config not found: $Config" }
    # Build current source on every start; Go's cache keeps this incremental.
    & (Join-Path $PSScriptRoot 'build.ps1')
    $binary = Join-Path $root 'dist/unimap-web.exe'
    if ([Environment]::OSVersion.Platform -ne [PlatformID]::Win32NT) { $binary = Join-Path $root 'dist/unimap-web' }
    & $binary -version
    if ($LASTEXITCODE -ne 0) { throw 'Binary version check failed' }
    & $binary -config $Config -port $Port
    if ($LASTEXITCODE -ne 0) { throw "Server exited with code $LASTEXITCODE" }
} finally {
    Pop-Location
}

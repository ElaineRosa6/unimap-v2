[CmdletBinding()]
param(
    [switch]$All,
    [string]$Version = '2.0.0'
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
$output = Join-Path $root 'dist'
$savedEnv = @{}
foreach ($name in @('GOOS', 'GOARCH', 'CGO_ENABLED')) {
    $savedEnv[$name] = [Environment]::GetEnvironmentVariable($name, 'Process')
}

Push-Location $root
try {
    if ($Version -notmatch '^[A-Za-z0-9._+-]+$') { throw 'Version must be a single version identifier' }
    $null = Get-Command go -ErrorAction Stop
    $platform = (& go env GOHOSTOS GOHOSTARCH)
    if ($LASTEXITCODE -ne 0) { throw 'go env failed' }
    $targets = @("$($platform[0])/$($platform[1])")
    if ($All) { $targets = @('windows/amd64', 'windows/386', 'darwin/amd64', 'darwin/arm64', 'linux/amd64', 'linux/386', 'linux/arm64') }
    $built = [DateTime]::UtcNow.ToString('yyyy-MM-ddTHH:mm:ssZ')
    $package = 'github.com/ElaineRosa6/unimap-v2/internal/appversion'
    $flags = "-X $package.Version=$Version -X $package.BuildTime=$built"
    New-Item -ItemType Directory -Path $output -Force | Out-Null
    foreach ($target in $targets) {
        $env:GOOS, $env:GOARCH = $target.Split('/')
        $env:CGO_ENABLED = '0'
        $extension = if ($env:GOOS -eq 'windows') { '.exe' } else { '' }
        foreach ($component in @('unimap-web', 'unimap-cli')) {
            $suffix = if ($All) { "-$env:GOOS-$env:GOARCH" } else { '' }
            $binary = Join-Path $output "$component$suffix$extension"
            & go build -ldflags $flags -o $binary "./cmd/$component"
            if ($LASTEXITCODE -ne 0) { throw "Build failed: $component $target" }
            Write-Output "BUILT=$binary"
        }
    }
    $configDir = Join-Path $output 'configs'
    New-Item -ItemType Directory -Path $configDir -Force | Out-Null
    # Package only committed examples, never local credentials/config.yaml.
    foreach ($name in @('config.clean.yaml', 'config.yaml.example')) {
        Copy-Item -LiteralPath (Join-Path $root "configs/$name") -Destination (Join-Path $configDir $name) -Force
    }
    Write-Output "BUILD_OK=$output"
} finally {
    foreach ($name in $savedEnv.Keys) {
        [Environment]::SetEnvironmentVariable($name, $savedEnv[$name], 'Process')
    }
    Pop-Location
}

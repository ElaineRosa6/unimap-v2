param(
    [string]$PatchPath = 'D:\tmp\unimap-v2-closure\unimap-v2-closure.patch',
    [switch]$Apply
)

$ErrorActionPreference = 'Stop'
$root = (git rev-parse --show-toplevel 2>$null).Trim()
if ([string]::IsNullOrWhiteSpace($root)) {
    throw 'Run this script inside the UniMap repository.'
}
if (-not (Test-Path -LiteralPath $PatchPath -PathType Leaf)) {
    throw "Patch not found: $PatchPath"
}

Push-Location $root
try {
    git apply --reverse --check --whitespace=nowarn -- $PatchPath
    if ($LASTEXITCODE -ne 0) {
        throw 'Reverse patch validation failed; the worktree does not match the closure patch.'
    }
    if ($Apply) {
        git apply --reverse --whitespace=nowarn -- $PatchPath
        if ($LASTEXITCODE -ne 0) {
            throw 'Rollback apply failed.'
        }
        Write-Output "ROLLBACK_APPLIED=$PatchPath"
    } else {
        Write-Output "ROLLBACK_CHECK_OK=$PatchPath"
    }
} finally {
    Pop-Location
}

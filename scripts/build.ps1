param(
    [string]$Tag = 'local',
    [string]$Repository = $env:GITHUB_REPOSITORY,
    [string]$VersionsFile = '',
    [switch]$Signed
)
$ErrorActionPreference = 'Stop'
Push-Location (Split-Path -Parent $PSScriptRoot)
try {
    $env:CGO_ENABLED = '0'
    if (-not $Repository) { $Repository = 'FluentLauncher/FluentLauncher-plugins' }
    $signedFlag = '-signed=' + $Signed.IsPresent.ToString().ToLowerInvariant()
    $pkgArgs = @('run', './tools/package', '-tag', $Tag, '-repository', $Repository, $signedFlag)
    if ($VersionsFile) {
        $pkgArgs += @('-versions', $VersionsFile)
    }
    go @pkgArgs
    if ($LASTEXITCODE -ne 0) { throw 'Plugin packaging failed' }
} finally { Pop-Location }

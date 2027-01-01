param(
    [Parameter(Mandatory)][ValidateSet('build', 'push', 'release', 'tag')][string]$Action,
    [string]$Tag = '',
    [string]$Repository = $env:GITHUB_REPOSITORY,
    [switch]$ForceAll
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'release-functions.ps1')
$projectRoot = Split-Path -Parent $PSScriptRoot
Push-Location $projectRoot
try {
    $sha = git rev-parse HEAD
    if ($LASTEXITCODE -ne 0) { throw 'Cannot determine the build commit' }
    if ($Action -in @('push', 'release')) {
        if ($env:GITHUB_REF -ne 'refs/heads/main') { throw 'Automatic plugin releases must run from main' }
        $remoteHead = @(git ls-remote origin refs/heads/main)
        if ($LASTEXITCODE -ne 0 -or $remoteHead.Count -ne 1) { throw 'Cannot determine the current main commit' }
        if ($sha -ne ($remoteHead[0] -split '\s+')[0]) {
            Write-Output 'Skipping an outdated main build; a newer push will publish the plugins.'
            if ($env:GITHUB_OUTPUT) { Add-Content -LiteralPath $env:GITHUB_OUTPUT -Value 'skip=true' -Encoding utf8 }
            return
        }
    }
    $planArgs = @{ Action = $Action; Tag = $Tag; ForceAll = $ForceAll.IsPresent }
    $previousCatalogRel = ''
    New-Item -ItemType Directory -Force -Path build | Out-Null
    $previousCatalogAbs = Join-Path $projectRoot 'build/previous-catalog.json'
    if (Test-Path -LiteralPath $previousCatalogAbs) { Remove-Item -LiteralPath $previousCatalogAbs -Force }
    if ($Action -ne 'build') {
        $planArgs.Tags = @(git tag --list)
        if ($LASTEXITCODE -ne 0) { throw 'Cannot read collection tags' }
        $planArgs.HeadTags = @(git tag --points-at HEAD)
        if ($LASTEXITCODE -ne 0) { throw 'Cannot read tags at the build commit' }
        $planArgs.PublishedTags = @(gh api --paginate "repos/$Repository/releases?per_page=100" --jq '.[] | select(.draft == false and .prerelease == false) | .tag_name')
        if ($LASTEXITCODE -ne 0) { throw 'Cannot read published versions; refusing to guess a collection version' }
        $planArgs.PluginVersions = Read-PluginVersions
        $latestPublished = $planArgs.PublishedTags | Where-Object { $_ -cmatch '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$' } |
            Sort-Object { [version]$_.Substring(1) } -Descending | Select-Object -First 1
        if ($latestPublished) {
            gh release download $latestPublished --repo $Repository --pattern 'catalog.json' --output $previousCatalogAbs
            if ($LASTEXITCODE -ne 0 -or -not (Test-Path -LiteralPath $previousCatalogAbs -PathType Leaf)) {
                throw "Cannot read published catalog.json for $latestPublished"
            }
            $planArgs.ReleasedVersions = Convert-CatalogToPluginVersions -CatalogJSON (Get-Content -LiteralPath $previousCatalogAbs -Raw)
            $previousCatalogRel = 'build/previous-catalog.json'
            $planArgs.ChangedFiles = @(git diff --name-only "$latestPublished..HEAD")
            if ($LASTEXITCODE -ne 0) { throw "Cannot diff changes since $latestPublished" }
        }
    }
    $plan = Get-PluginReleasePlan @planArgs
    $plan | Add-Member -NotePropertyName sha -NotePropertyValue $sha
    $plan | Add-Member -NotePropertyName previousCatalog -NotePropertyValue $previousCatalogRel
    [IO.File]::WriteAllText((Join-Path $projectRoot 'build/plugin-release-plan.json'), ($plan | ConvertTo-Json -Depth 4) + "`n", [Text.UTF8Encoding]::new($false))
    if ($env:GITHUB_OUTPUT) {
        @("publish=$($plan.publish.ToString().ToLowerInvariant())", "skip=$($plan.skip.ToString().ToLowerInvariant())") |
            Add-Content -LiteralPath $env:GITHUB_OUTPUT -Encoding utf8
    }
    Write-Output "Plugin release plan: $Action $($plan.tag) at $sha (skip: $($plan.skip), changed: $($plan.changedPlugins -join ', '))"
    if ($Action -eq 'push' -and -not $plan.publish -and -not $plan.skip) {
        Write-Output 'No plugin runtime changes since the latest published release; building artifacts only.'
    }
} finally { Pop-Location }

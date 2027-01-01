# Plugin collection tags are independent of the versions in plugin.json.
function Read-PluginVersions {
    param([string]$Ref = '')
    $readJSON = {
        param([string]$Path)
        if ($Ref) {
            $json = @(git show "${Ref}:$Path")
            if ($LASTEXITCODE -ne 0) { throw "Cannot read $Path at $Ref" }
            ($json -join "`n") | ConvertFrom-Json
        } else {
            Get-Content -LiteralPath $Path -Raw | ConvertFrom-Json
        }
    }
    $versions = @{}
    foreach ($entry in (& $readJSON 'catalog.source.json')) {
        if ($entry.id -cnotmatch '^official\.[a-z0-9_-]+$' -or $versions.ContainsKey($entry.id)) { throw 'Invalid or duplicate catalogue plugin ID' }
        $manifest = & $readJSON ('plugins/' + $entry.id.Substring('official.'.Length) + '/plugin.json')
        if ($manifest.id -cne $entry.id -or $manifest.version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+$') { throw "Invalid plugin manifest: $($entry.id)" }
        $versions[$entry.id] = $manifest.version
    }
    return $versions
}

function Convert-CatalogToPluginVersions {
    param([Parameter(Mandatory)][string]$CatalogJSON)
    $doc = $CatalogJSON | ConvertFrom-Json
    if ($null -eq $doc -or $null -eq $doc.plugins) { throw 'Invalid published catalog.json' }
    $versions = @{}
    foreach ($p in $doc.plugins) {
        if ($p.id -cnotmatch '^official\.[a-z0-9_-]+$' -or $p.version -notmatch '^[0-9]+\.[0-9]+\.[0-9]+$') {
            throw "Invalid published plugin entry: $($p.id)"
        }
        $versions[$p.id] = $p.version
    }
    return $versions
}

function Get-ChangedPluginIDs {
    param(
        [string[]]$PluginIDs = @(),
        [string[]]$ChangedFiles = @(),
        [switch]$ForceAll
    )
    if ($ForceAll) {
        return @($PluginIDs | Sort-Object)
    }
    $known = @{}
    foreach ($id in $PluginIDs) { $known[$id] = $true }
    $affected = [Collections.Generic.HashSet[string]]::new([StringComparer]::Ordinal)
    foreach ($rawPath in $ChangedFiles) {
        $path = ($rawPath -replace '\\', '/').Trim()
        if (-not $path) { continue }
        # Only core JSON-RPC transport changes affect every plugin automatically.
        # Additive SDK types/helpers, test files, and go.mod edits do not force
        # unrelated plugins to bump; use -ForceAll (workflow_dispatch bump_all) when needed.
        if ($path -cmatch '^sdk/internal/rpc/.+\.go$' -and $path -cnotmatch '_test\.go$') {
            foreach ($id in $PluginIDs) { [void]$affected.Add($id) }
            break
        }
        if ($path -cmatch '^plugins/([a-z0-9_-]+)/(.+)$') {
            $id = 'official.' + $Matches[1]
            $rel = $Matches[2]
            if (-not $known.ContainsKey($id)) { continue }
            if ($rel -cmatch '(^|/)[^/]+_test\.go$' -or $rel -cmatch '\.md$') { continue }
            [void]$affected.Add($id)
        }
    }
    return @($affected | Sort-Object)
}

function Resolve-EffectivePluginVersions {
    param(
        [hashtable]$Current = @{},
        [hashtable]$Released = @{},
        [string[]]$ChangedPlugins = @()
    )
    $changedSet = @{}
    foreach ($id in $ChangedPlugins) { $changedSet[$id] = $true }
    $effective = [ordered]@{}
    $bumped = [Collections.Generic.List[string]]::new()
    foreach ($id in ($Current.Keys | Sort-Object)) {
        $manifestVer = [version]$Current[$id]
        if (-not $Released.ContainsKey($id)) {
            $effective[$id] = $Current[$id]
            $bumped.Add($id)
            continue
        }
        $releasedVer = [version]$Released[$id]
        if ($manifestVer -gt $releasedVer) {
            # Manual minor/major/patch bump in plugin.json always wins.
            $effective[$id] = $Current[$id]
            $bumped.Add($id)
        } elseif ($manifestVer.Major -lt $releasedVer.Major -or
            ($manifestVer.Major -eq $releasedVer.Major -and $manifestVer.Minor -lt $releasedVer.Minor)) {
            throw "Plugin version decreased: $id ($($Released[$id]) -> $($Current[$id]))"
        } else {
            # Same Major.Minor (manifest patch may lag behind previous CI auto-bumps).
            if ($changedSet.ContainsKey($id)) {
                $nextVer = '{0}.{1}.{2}' -f $releasedVer.Major, $releasedVer.Minor, ($releasedVer.Build + 1)
                $effective[$id] = $nextVer
                $bumped.Add($id)
            } else {
                $effective[$id] = $Released[$id]
            }
        }
    }
    return [pscustomobject]@{
        Versions = $effective
        Changed  = @($bumped)
    }
}

function Get-PluginReleasePlan {
    param(
        [ValidateSet('build', 'push', 'release', 'tag')][string]$Action,
        [string]$Tag = '',
        [string[]]$Tags = @(),
        [string[]]$HeadTags = @(),
        [string[]]$PublishedTags = @(),
        [hashtable]$PluginVersions = @{},
        [hashtable]$ReleasedVersions = @{},
        [string[]]$ChangedFiles = @(),
        [switch]$ForceAll
    )
    $plan = [pscustomobject]@{
        action         = $Action
        tag            = 'local'
        publish        = $false
        skip           = $false
        pluginVersions = [ordered]@{}
        changedPlugins = @()
    }
    if ($Action -eq 'build') { return $plan }

    $pattern = '^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$'
    $published = @($PublishedTags | Where-Object { $_ -cmatch $pattern })
    $latestPublished = $published | Sort-Object { [version]$_.Substring(1) } -Descending | Select-Object -First 1
    $changedByDiff = @(Get-ChangedPluginIDs -PluginIDs @($PluginVersions.Keys) -ChangedFiles $ChangedFiles -ForceAll:$ForceAll)
    $resolved = Resolve-EffectivePluginVersions -Current $PluginVersions -Released $ReleasedVersions -ChangedPlugins $changedByDiff
    $plan.pluginVersions = $resolved.Versions
    $plan.changedPlugins = $resolved.Changed

    if ($Action -eq 'tag') {
        if ($Tag -cnotmatch $pattern) { throw 'Plugin collection tags must be stable vX.Y.Z versions' }
        if ($latestPublished -and [version]$Tag.Substring(1) -le [version]$latestPublished.Substring(1)) {
            throw 'Published plugin releases are immutable; use a newer tag'
        }
    } else {
        # A completed push run is idempotent. A tag left before a failed
        # upload is reused, so rerunning can finish its draft at the same SHA.
        if (@($HeadTags | Where-Object { $_ -cin $published }).Count -gt 0) {
            $plan.skip = $true
            return $plan
        }
        if ($Action -eq 'push' -and $resolved.Changed.Count -eq 0) { return $plan }
        $latest = @($Tags + $PublishedTags) | Where-Object { $_ -cmatch $pattern } |
            Sort-Object { [version]$_.Substring(1) } -Descending | Select-Object -First 1
        if ($latest -and $latest -cin $HeadTags) {
            $Tag = $latest
        } elseif ($latest) {
            $v = [version]$latest.Substring(1)
            $Tag = 'v{0}.{1}.{2}' -f $v.Major, $v.Minor, ($v.Build + 1)
        } else {
            $Tag = 'v1.0.0'
        }
    }
    $plan.tag = $Tag
    $plan.publish = $true
    return $plan
}

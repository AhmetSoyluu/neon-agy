# Install the Neon plugin for the standalone Antigravity app.
[CmdletBinding(DefaultParameterSetName='Install')]
param(
    [Parameter(ParameterSetName='Install')][switch]$Update,
    [Parameter(ParameterSetName='Remove')][switch]$Remove,
    [Parameter(ParameterSetName='Install')][string]$PythonPath,
    [Parameter(ParameterSetName='Install')][string]$AgyPath
)

$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Neon requires Windows.' }

$files = @('plugin.json', 'server.py', 'panel.html', 'logo.png', 'mcp_config.json')
$source = Join-Path $PSScriptRoot 'antigravity-app'
$config = Join-Path $env:USERPROFILE '.gemini\config'
$plugins = Join-Path $config 'plugins'
$target = Join-Path $plugins 'neon'
$neon = Join-Path $env:USERPROFILE '.local\bin\neon.exe'
$state = Join-Path $env:LOCALAPPDATA 'NeonAgy'
$receipt = Join-Path $state 'antigravity-app.install.json'
$utf8 = [Text.UTF8Encoding]::new($false)

# Check each component. A junction anywhere in the path could lead to a different profile.
function Test-NeonLocation([string]$Path, [switch]$File) {
    if ($Path -notmatch '^[a-z]:[\\/][^:]*$') { throw "Expected an absolute local path: $Path" }
    $full = [IO.Path]::GetFullPath($Path)
    $found = $false
    for ($part = $full; $part; $part = [IO.Path]::GetDirectoryName($part)) {
        try { $attributes = [IO.File]::GetAttributes($part) }
        catch [IO.FileNotFoundException] { continue }
        catch [IO.DirectoryNotFoundException] { continue }
        $directory = [bool]($attributes -band [IO.FileAttributes]::Directory)
        if (($attributes -band [IO.FileAttributes]::ReparsePoint) -or
            ($directory -eq ($File -and $part -eq $full))) { throw "Unexpected path or link: $part" }
        if ($part -eq $full) { $found = $true }
    }
    return $found
}

function Resolve-NeonProgram([string]$Name, [string]$Explicit) {
    if ($Explicit) {
        if ([IO.Path]::GetFileName($Explicit) -ne $Name -or !(Test-NeonLocation $Explicit -File)) {
            throw "Expected an absolute path to $Name"
        }
        return [IO.Path]::GetFullPath($Explicit)
    }
    $dirs = @()
    if ($Name -eq 'agy.exe') { $dirs += Join-Path $env:LOCALAPPDATA 'agy\bin' }
    $dirs += $env:PATH -split ';'
    foreach ($entry in $dirs) {
        $dir = $entry.Trim().Trim('"')
        if ($dir -notmatch '^[a-z]:[\\/]' -or $dir -match '\\WindowsApps(?:\\|$)') { continue }
        try {
            $path = [IO.Path]::GetFullPath([IO.Path]::Combine($dir, $Name))
            if ([IO.Path]::GetDirectoryName($path) -in @($PSScriptRoot, (Get-Location).Path)) { continue }
            if ([IO.File]::Exists($path) -and (Test-NeonLocation $path -File)) { return $path }
        } catch { continue }
    }
    throw "Cannot find $Name. Specify its absolute path."
}

# Store just the hashes of the five installed files in a fixed order.
function Get-NeonReceipt([string]$Directory) {
    if (!(Test-NeonLocation $Directory) -or [IO.Directory]::GetFileSystemEntries($Directory).Length -ne $files.Count) {
        throw "Unexpected plugin contents. Keeping $Directory unchanged."
    }
    $hashes = foreach ($name in $files) {
        $path = Join-Path $Directory $name
        if (!(Test-NeonLocation $path -File)) { throw "Missing plugin file: $name" }
        (Get-FileHash -LiteralPath $path -Algorithm SHA256).Hash
    }
    return ([ordered]@{ format = 'neon-app-v1'; sha256 = $hashes } | ConvertTo-Json -Compress)
}

function Read-NeonReceipt {
    if (!(Test-NeonLocation $receipt -File)) { return $null }
    $data = [IO.File]::ReadAllText($receipt) | ConvertFrom-Json
    if ($data.format -cne 'neon-app-v1' -or @($data.PSObject.Properties).Count -ne 2 -or
        $data.sha256.Count -ne $files.Count -or @($data.sha256 | Where-Object { $_ -cnotmatch '^[A-F0-9]{64}$' }).Count) {
        throw 'Unrecognized Neon plugin receipt. No files changed.'
    }
    return ([ordered]@{ format = 'neon-app-v1'; sha256 = $data.sha256 } | ConvertTo-Json -Compress)
}

function New-NeonPlugin([string]$Directory) {
    if (!(Test-NeonLocation $neon -File)) { throw 'Install the Neon CLI first.' }
    $python = Resolve-NeonProgram 'python.exe' $PythonPath
    $agy = Resolve-NeonProgram 'agy.exe' $AgyPath
    foreach ($name in $files) {
        $src = Join-Path $source $name
        if (!(Test-NeonLocation $src -File)) { throw "Missing Neon source: $name" }
        [IO.File]::Copy($src, (Join-Path $Directory $name))
    }

    $mcp = Join-Path $Directory 'mcp_config.json'
    $document = [IO.File]::ReadAllText($mcp) | ConvertFrom-Json
    $servers = @($document.mcpServers.PSObject.Properties)
    $server = $servers[0].Value
    if ($servers.Count -ne 1 -or $server.command -cne 'python' -or
        ($server.args -join '|') -cne '-I|-B|-X|utf8|${PLUGIN_ROOT}/server.py') {
        throw 'Unexpected Neon MCP launch configuration.'
    }
    $server.command = $python
    if ($null -eq $server.env) { $server | Add-Member -NotePropertyName env -NotePropertyValue ([pscustomobject]@{}) }
    $server.env | Add-Member -NotePropertyName NEON_APP_EXE -NotePropertyValue $neon -Force
    [IO.File]::WriteAllText($mcp, ($document | ConvertTo-Json -Depth 32 -Compress), $utf8)

    & $python -I -B -X utf8 -c "import sys; sys.exit(sys.version_info < (3, 11))"
    if ($LASTEXITCODE -ne 0) { throw 'Python 3.11 or later is required.' }
    $previous = $env:AGY_CLI_DISABLE_AUTO_UPDATE
    try {
        $env:AGY_CLI_DISABLE_AUTO_UPDATE = 'true'
        $json = & $agy plugin validate $Directory --strict --json | Out-String
        if ($LASTEXITCODE -ne 0) { throw 'Antigravity rejected the plugin during strict validation.' }
        $report = $json | ConvertFrom-Json
        if ($report.name -cne 'neon' -or $report.manifest -cne 'plugin.json' -or $report.components.mcpServers -ne 1) {
            throw 'Validation did not find the expected Neon plugin and MCP server.'
        }
    } finally { $env:AGY_CLI_DISABLE_AUTO_UPDATE = $previous }
}

# Only the generated staging directory or a verified old copy can be deleted.
function Clear-NeonCopy([string]$Directory) {
    if ($Directory -notin @($staged, $backup) -or [IO.Path]::GetDirectoryName($Directory) -ne $config) {
        throw 'Invalid temporary directory.'
    }
    if (!(Test-NeonLocation $Directory)) { return }
    foreach ($name in $files) {
        $path = Join-Path $Directory $name
        if (Test-NeonLocation $path -File) { Remove-Item -LiteralPath $path }
    }
    [IO.Directory]::Delete($Directory, $false)
}

$nonce = [Guid]::NewGuid().ToString('N')
$staged = Join-Path $config ".neon-stage-$nonce"
$backup = Join-Path $config ".neon-old-$nonce"
$pending = Join-Path $state ".neon-receipt-$nonce"
$mutex = [Threading.Mutex]::new($false, 'Local\NeonAntigravityAppInstaller')
$locked = $false
try {
    try { $locked = $mutex.WaitOne(0) }
    catch [Threading.AbandonedMutexException] { $locked = $true }
    if (!$locked) { throw 'Another Neon plugin installer is running.' }
    $exists = Test-NeonLocation $target
    $old = Read-NeonReceipt
    if ($exists -and (!$old -or (Get-NeonReceipt $target) -cne $old)) {
        throw 'Unmanaged or modified Neon plugin. Your files were preserved.'
    }
    if ($Remove -and !$old) { Write-Host 'Neon plugin is not installed.'; return }

    if (!$Remove) {
        [void][IO.Directory]::CreateDirectory($staged)
        New-NeonPlugin $staged
        $new = Get-NeonReceipt $staged
        if ($exists -and $new -ceq $old) { Write-Host 'Neon plugin is already up to date.'; return }
        if ($exists -and !$Update) { throw 'Run again with -Update to update Neon.' }
        [void][IO.Directory]::CreateDirectory($plugins)
        [void][IO.Directory]::CreateDirectory($state)
        [IO.File]::WriteAllText($pending, $new, $utf8)

        # A running App can hold the plugin directory open. The HTML resource is
        # read on each open, so a panel-only update can safely replace one file.
        if ($exists -and $Update) {
            $before = ($old | ConvertFrom-Json).sha256
            $after = ($new | ConvertFrom-Json).sha256
            $changes = @(0..($files.Count - 1) | Where-Object { $before[$_] -cne $after[$_] })
            if ($changes.Count -eq 1 -and $files[$changes[0]] -eq 'panel.html') {
                if ((Read-NeonReceipt) -cne $old -or (Get-NeonReceipt $target) -cne $old) {
                    throw 'Neon plugin changed during installation.'
                }
                [void][IO.Directory]::CreateDirectory($backup)
                $previousPanel = Join-Path $backup 'panel.html'
                $panel = Join-Path $target 'panel.html'
                try {
                    [IO.File]::Replace((Join-Path $staged 'panel.html'), $panel, $previousPanel)
                    try {
                        if ((Get-NeonReceipt $target) -cne $new) { throw 'Neon panel copy mismatch.' }
                        [IO.File]::Replace($pending, $receipt, [NullString]::Value)
                    } catch {
                        [IO.File]::Replace($previousPanel, $panel, [NullString]::Value)
                        throw
                    }
                } finally {
                    if (!(Test-Path -LiteralPath $previousPanel)) { Clear-NeonCopy $backup }
                }
                Clear-NeonCopy $backup
                Write-Host 'Neon panel updated. Reopen Neon in Antigravity App.'
                return
            }
        }
    }

    # Stage on the same volume, outside plugins. Publish only a fully validated directory.
    $moved = $published = $false
    try {
        if ((Read-NeonReceipt) -cne $old -or (Test-NeonLocation $target) -ne $exists) {
            throw 'Neon plugin changed during installation.'
        }
        if ($exists) {
            [IO.Directory]::Move($target, $backup)
            $moved = $true
            if ((Get-NeonReceipt $backup) -cne $old) { throw 'Neon plugin changed during installation.' }
        }
        if ($Remove) {
            Remove-Item -LiteralPath $receipt
        } else {
            [IO.Directory]::Move($staged, $target)
            $published = $true
            if ((Get-NeonReceipt $target) -cne $new) { throw 'Neon plugin copy mismatch.' }
            if ($old) { [IO.File]::Replace($pending, $receipt, [NullString]::Value) }
            else { [IO.File]::Move($pending, $receipt) }
        }
    } catch {
        if ($published) { [IO.Directory]::Move($target, $staged) }
        if ($moved) { [IO.Directory]::Move($backup, $target) }
        throw
    }
    if ($moved) { Clear-NeonCopy $backup }
    if ($Remove) { Write-Host 'Neon plugin removed from Antigravity App.' }
    else { Write-Host 'Neon plugin installed. Reload Antigravity App to use Neon.' }
} finally {
    try {
        if ($locked) {
            if (Test-NeonLocation $pending -File) { Remove-Item -LiteralPath $pending }
            Clear-NeonCopy $staged
        }
    } finally {
        if ($locked) { $mutex.ReleaseMutex() }
        $mutex.Dispose()
    }
}

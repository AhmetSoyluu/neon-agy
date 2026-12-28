[CmdletBinding()]
param([switch]$Update, [switch]$NoShortcut, [switch]$NoPath, [switch]$ClaudeCode,
      [switch]$YouTube, [switch]$CliOnly, [switch]$KeepServices)

$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Neon requires Windows.' }

function Install-NeonYouTubeReader {
    # Pin the official Windows release. Never execute a downloaded script or
    # place the optional downloader on the user's global PATH.
    $version = '2026.12.12'
    $expected = '4ECF269CF8D492DF9A1E5C8B52658A2B531BB18CB7739045229707FA3D8C76B6'
    $directory = $env:LOCALAPPDATA
    if (-not [IO.Path]::IsPathRooted($directory)) { throw 'LOCALAPPDATA must be an absolute path.' }
    foreach ($part in @('NeonAgy', 'tools', 'yt-dlp')) {
        $directory = Join-Path $directory $part
        [void][IO.Directory]::CreateDirectory($directory)
        if ((Get-Item -LiteralPath $directory -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) {
            throw "Unexpected tool directory: $directory"
        }
    }
    $destination = Join-Path $directory 'yt-dlp.exe'
    if (Test-Path -LiteralPath $destination) {
        $item = Get-Item -LiteralPath $destination -Force
        if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Unexpected tool destination: $destination"
        }
        if ((Get-FileHash -LiteralPath $destination -Algorithm SHA256).Hash -ne $expected) {
            throw "A different yt-dlp already exists at $destination. Keep it by omitting -YouTube."
        }
        return
    }
    $temporary = Join-Path $directory ([IO.Path]::GetRandomFileName())
    try {
        $uri = "https://github.com/yt-dlp/yt-dlp/releases/download/$version/yt-dlp.exe"
        Write-Host "Downloading the optional YouTube reader from $uri"
        Invoke-WebRequest -Uri $uri -OutFile $temporary -UseBasicParsing -TimeoutSec 180
        if ((Get-FileHash -LiteralPath $temporary -Algorithm SHA256).Hash -ne $expected) {
            throw 'yt-dlp SHA-256 mismatch. Nothing was installed.'
        }
        [IO.File]::Move($temporary, $destination)
    } finally {
        if (Test-Path -LiteralPath $temporary -PathType Leaf) { Remove-Item -LiteralPath $temporary }
    }
}

function Install-NeonPayload([string]$From, [string]$To, [Collections.IDictionary]$Files) {
    # Same-volume staging lets Windows publish a complete file even when an
    # older executable remains mapped by an existing MCP server.
    $stageName = '.neon-update-' + [guid]::NewGuid().ToString('N')
    $stage = Join-Path $To $stageName
    if (Test-Path -LiteralPath $stage) { throw 'Unexpected staging directory.' }
    [void][IO.Directory]::CreateDirectory($stage)
    $retain = $false
    $applied = [Collections.Stack]::new()
    try {
        $plan = foreach ($name in $Files.Keys) {
            $sourcePath = Join-Path $From $name
            $destName = $Files[$name]
            $dest = Join-Path $To $destName
            $newFile = Join-Path $stage $destName
            $hash = (Get-FileHash -LiteralPath $sourcePath -Algorithm SHA256).Hash
            $oldHash = ''
            if (Test-Path -LiteralPath $dest) {
                $invalid = [IO.FileAttributes]::ReparsePoint -bor [IO.FileAttributes]::Directory
                if (!$Update -or ([IO.File]::GetAttributes($dest) -band $invalid)) {
                    throw "Cannot replace $dest."
                }
                $oldHash = (Get-FileHash -LiteralPath $dest -Algorithm SHA256).Hash
                if ($oldHash -eq $hash) { continue }
            }
            [IO.File]::Copy($sourcePath, $newFile)
            if ((Get-FileHash -LiteralPath $newFile).Hash -ne $hash) { throw "Copy verification failed: $sourcePath" }
            [pscustomobject]@{
                Source = $newFile
                Destination = $dest
                Backup = Join-Path $stage ($destName + '.previous')
                Before = $oldHash
                After = $hash
            }
        }
        try {
            foreach ($step in $plan) {
                if ($step.Before) {
                    if ((Get-FileHash -LiteralPath $step.Destination).Hash -ne $step.Before) {
                        throw "Installed file changed during staging: $($step.Destination)"
                    }
                    [IO.File]::Replace($step.Source, $step.Destination, $step.Backup)
                } else {
                    [IO.File]::Move($step.Source, $step.Destination)
                }
                $applied.Push($step)
                if ((Get-FileHash -LiteralPath $step.Destination).Hash -ne $step.After) {
                    throw "Install verification failed: $($step.Destination)"
                }
            }
        } catch {
            $problem = $_
            while ($applied.Count) {
                $step = $applied.Pop()
                try {
                    if ($step.Before) {
                        [IO.File]::Replace($step.Backup, $step.Destination, $step.Source)
                    } else {
                        [IO.File]::Move($step.Destination, $step.Source)
                    }
                } catch {
                    $retain = $true
                }
            }
            if ($retain) { throw "Rollback incomplete. The original files are retained in $stage. $problem" }
            throw $problem
        }
        # Write a cleanup receipt only for a completed transaction. An
        # incomplete rollback never receives one and is never auto-deleted.
        $retired = @{}
        foreach ($step in $plan) {
            if (!$step.Before) { continue }
            try { [IO.File]::Delete($step.Backup) }
            catch {
                $retain = $true
                $retired[[IO.Path]::GetFileName($step.Backup)] = $step.Before
            }
        }
        if ($retired.Count) {
            $text = @{ version = 1; files = $retired } | ConvertTo-Json -Compress
            $receipt = Join-Path $stage 'retired.json'
            [IO.File]::WriteAllText("$receipt.tmp", $text, [Text.UTF8Encoding]::new($false))
            [IO.File]::Move("$receipt.tmp", $receipt)
            Write-Host 'Existing processes keep their loaded version. A later Neon startup will clean up released files.'
        }
    } finally {
        if (!$retain) {
            $actual = (Resolve-Path -LiteralPath $stage).ProviderPath
            if ($actual -ne $stage -or [IO.Path]::GetDirectoryName($actual) -ne $To -or
                [IO.Path]::GetFileName($actual) -ne $stageName -or
                ([IO.File]::GetAttributes($actual) -band [IO.FileAttributes]::ReparsePoint)) {
                throw 'Installer directory identity changed. Cleanup refused.'
            }
            Remove-Item -LiteralPath $actual -Recurse -Force
        }
    }
}

$source = $PSScriptRoot
if (Test-Path -LiteralPath (Join-Path $source 'build.ps1') -PathType Leaf) {
    $source = Join-Path $PSScriptRoot 'dist'
}
if ($env:USERPROFILE -notmatch '^[a-zA-Z]:[\\/]' -or ![IO.Directory]::Exists($env:USERPROFILE)) {
    throw 'USERPROFILE must be an absolute local profile directory.'
}
$target = (Resolve-Path -LiteralPath $env:USERPROFILE).ProviderPath
foreach ($part in @('.local','bin')) {
    $target = Join-Path $target $part
    if (Test-Path -LiteralPath $target) {
        $partInfo = Get-Item -LiteralPath $target -Force
        if (!$partInfo.PSIsContainer -or ($partInfo.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Refusing redirected installation directory: $target"
        }
    }
}
$files = [ordered]@{
    'neon.exe' = 'neon.exe'
    'Neon Panel.exe' = 'Neon Panel.exe'
    'THIRD_PARTY_NOTICES.txt' = 'Neon_THIRD_PARTY_NOTICES.txt'
}
if ($CliOnly) {
    $files.Remove('Neon Panel.exe')
    $NoShortcut = $true
}
foreach ($name in $files.Keys) {
    $src = Join-Path $source $name
    $dest = Join-Path $target $files[$name]
    if (-not (Test-Path -LiteralPath $src -PathType Leaf) -or ([IO.File]::GetAttributes($src) -band [IO.FileAttributes]::ReparsePoint)) { throw "Missing $src. Extract the ZIP or run build.ps1 first." }
    if (Test-Path -LiteralPath $dest) {
        $item = Get-Item -LiteralPath $dest -Force
        if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Unexpected destination: $dest" }
        if (-not $Update) { throw "File already exists: $dest. Use -Update only to replace your Neon installation." }
    }
}
if ($KeepServices -and !$Update) { throw '-KeepServices requires -Update.' }
$open = Get-Process -Name 'neon','Neon Panel' -ErrorAction SilentlyContinue | Where-Object {
    $_.Path -and [IO.Path]::GetDirectoryName($_.Path) -eq $target -and (-not $CliOnly -or $_.Name -eq 'neon')
}
foreach ($process in $open) {
    if ($KeepServices) {
        # Match only the full service invocation. Never close or make an
        # exception for a coding terminal, visible panel or active job.
        $details = Get-CimInstance -ClassName Win32_Process -Filter "ProcessId=$($process.Id)"
        $expected = if ($process.Name -eq 'neon') { 'mcp' } else { '--tray' }
        $line = '^\s*(?:"[^"]+"|[^"\s]+)\s+"?' + [regex]::Escape($expected) + '"?\s*$'
        if ($details.ExecutablePath -eq $process.Path -and $details.CommandLine -cmatch $line) { continue }
    }
    throw 'Close active Neon terminals and the panel. For background MCP and tray processes only, use -Update -KeepServices.'
}

$panel = Join-Path $target 'Neon Panel.exe'
if (-not $NoShortcut) {
    $shortcutPath = Join-Path ([Environment]::GetFolderPath('Desktop')) 'Neon Hesap Merkezi.lnk'
    $shell = New-Object -ComObject WScript.Shell
    $shortcut = $shell.CreateShortcut($shortcutPath)
    if ((Test-Path -LiteralPath $shortcutPath) -and $shortcut.TargetPath -ne $panel) {
        throw "A different desktop shortcut uses $shortcutPath. Use -NoShortcut to keep it."
    }
}
if ($YouTube) { Install-NeonYouTubeReader }
[void][IO.Directory]::CreateDirectory($target)
$target = (Resolve-Path -LiteralPath $target).ProviderPath
$lockFile = Join-Path $target '.neon-install.lock'
$lock = [IO.FileStream]::new($lockFile, [IO.FileMode]::CreateNew, [IO.FileAccess]::Write, [IO.FileShare]::None, 1, [IO.FileOptions]::DeleteOnClose)
try {
    Install-NeonPayload -From $source -To $target -Files $files
} finally {
    $lock.Dispose()
}
if (-not $NoShortcut) {
    $shortcut.TargetPath = $panel
    $shortcut.WorkingDirectory = $target
    $shortcut.IconLocation = "$panel,0"
    $shortcut.Arguments = ''
    $shortcut.Description = 'Neon - Antigravity CLI Hesap Merkezi'
    $shortcut.Save()
}
if (-not $NoPath) {
    $path = [Environment]::GetEnvironmentVariable('Path','User')
    $parts = ($path -split ';') | ForEach-Object { [Environment]::ExpandEnvironmentVariables($_).TrimEnd([char]'\') }
    if ($parts -notcontains $target) {
        $newPath = if ([string]::IsNullOrEmpty($path)) { $target } else { $path.TrimEnd(';') + ';' + $target }
        [Environment]::SetEnvironmentVariable('Path',$newPath,'User')
    }
}
Write-Host "Neon installed in $target"
if ($ClaudeCode) {
    & (Join-Path $target 'neon.exe') claude kur
    if ($LASTEXITCODE -ne 0) { throw 'Neon installed. Could not install the Claude Code /neon skill.' }
    & (Join-Path $target 'neon.exe') kulak-goz claude kur
    if ($LASTEXITCODE -ne 0) { throw 'Neon installed. Could not install the Claude Code skill. Check the message above.' }
}
if ($CliOnly) { Write-Host 'Run "neon kulak-goz kontrol" to check media support.' }
else { Write-Host 'Open a new terminal and run "neon panel".' }

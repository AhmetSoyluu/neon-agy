[CmdletBinding()]
param([switch]$Update, [switch]$NoShortcut, [switch]$NoPath, [switch]$ClaudeCode,
      [switch]$YouTube, [switch]$CliOnly)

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

$source = $PSScriptRoot
if (Test-Path -LiteralPath (Join-Path $source 'build.ps1') -PathType Leaf) {
    $source = Join-Path $PSScriptRoot 'dist'
}
$target = Join-Path $env:USERPROFILE '.local\bin'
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
    if (-not (Test-Path -LiteralPath $src -PathType Leaf)) { throw "Missing $src. Extract the ZIP or run build.ps1 first." }
    if (Test-Path -LiteralPath $dest) {
        $item = Get-Item -LiteralPath $dest -Force
        if ($item.PSIsContainer -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw "Unexpected destination: $dest" }
        if (-not $Update) { throw "File already exists: $dest. Use -Update only to replace your Neon installation." }
    }
}
$open = Get-Process -Name 'neon','Neon Panel' -ErrorAction SilentlyContinue | Where-Object {
    $_.Path -and (Split-Path -Parent $_.Path) -eq $target -and (-not $CliOnly -or $_.Name -eq 'neon')
}
if ($open -and $CliOnly) { throw 'Wait for the current Neon CLI operation to finish, then try again.' }
if ($open) { throw 'Exit the Neon terminal, close the panel and use "neon simge kapat" before installing the update.' }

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
foreach ($name in $files.Keys) {
    $src = Join-Path $source $name
    $dest = Join-Path $target $files[$name]
    if ($src -ne $dest) { Copy-Item -LiteralPath $src -Destination $dest -Force }
    if ((Get-FileHash -LiteralPath $dest).Hash -ne (Get-FileHash -LiteralPath $src).Hash) {
        throw "Copy verification failed: $dest"
    }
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
    & (Join-Path $target 'neon.exe') kulak-goz claude kur
    if ($LASTEXITCODE -ne 0) { throw 'Neon installed. Could not install the Claude Code skill. Check the message above.' }
}
if ($CliOnly) { Write-Host 'Run "neon kulak-goz kontrol" to check media support.' }
else { Write-Host 'Open a new terminal and run "neon panel".' }

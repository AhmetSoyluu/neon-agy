[CmdletBinding()]
param([switch]$Update, [switch]$NoShortcut, [switch]$NoPath, [switch]$ClaudeCode)

$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Neon requires Windows.' }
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
$open = Get-Process -Name 'neon','Neon Panel' -ErrorAction SilentlyContinue | Where-Object { $_.Path -and (Split-Path -Parent $_.Path) -eq $target }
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
Write-Host 'Open a new terminal and run "neon panel".'

[CmdletBinding()]
param([string]$Distribution)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
if (!$Distribution) { $Distribution = Join-Path $repo 'dist' }
$parent = (Resolve-Path -LiteralPath ([IO.Path]::GetTempPath())).ProviderPath.TrimEnd('\')
$fixture = Join-Path $parent ('Neon installer test ' + [guid]::NewGuid().ToString('N'))
[void][IO.Directory]::CreateDirectory($fixture)
$priorHome = $env:USERPROFILE
$priorLocal = $env:LOCALAPPDATA
$priorCGO = $env:CGO_ENABLED
$peer = $null

function Start-NeonFixtureMcp([string]$Executable) {
    $start = [Diagnostics.ProcessStartInfo]::new()
    $start.UseShellExecute = $false
    $start.CreateNoWindow = $true
    $start.WindowStyle = 'Hidden'
    $start.WorkingDirectory = $fixture
    $start.FileName = $Executable
    $start.Arguments = 'mcp'
    $start.RedirectStandardInput = $true
    $start.RedirectStandardOutput = $true
    $start.RedirectStandardError = $true
    return [Diagnostics.Process]::Start($start)
}

function Assert-NeonFixtureMcp($Process, [int]$Id) {
    $Process.StandardInput.WriteLine(('{"jsonrpc":"2.0","id":' + $Id + ',"method":"tools/list"}'))
    $line = $Process.StandardOutput.ReadLineAsync()
    if (!$line.Wait(15000) -or !$line.Result) { throw 'The test MCP did not respond.' }
    $reply = $line.Result | ConvertFrom-Json
    if ($reply.id -ne $Id -or 'neon_status' -notin $reply.result.tools.name) {
        throw "Incorrect tools/list response to request $Id."
    }
}

function Close-NeonFixtureMcp($Process) {
    if (!$Process.HasExited) {
        $Process.StandardInput.Close()
        if (!$Process.WaitForExit(10000)) {
            $Process.Kill()
            $Process.WaitForExit()
        }
    }
    $Process.Dispose()
}

try {
    $installer = Join-Path $Distribution 'install.ps1'
    $env:CGO_ENABLED = '0'
    $previous = Join-Path $fixture 'previous.exe'
    Push-Location -LiteralPath $repo
    try {
        & go build -buildvcs=false -trimpath -o $previous .
        if ($LASTEXITCODE -ne 0) { throw 'Could not prepare the separate test build.' }
    } finally { Pop-Location }
    $env:USERPROFILE = Join-Path $fixture 'isolated profile'
    $env:LOCALAPPDATA = Join-Path $env:USERPROFILE 'local'
    [void][IO.Directory]::CreateDirectory((Join-Path $env:LOCALAPPDATA 'agy\bin'))
    # Discovery only. tools/list never invokes a model and there is no login.
    [IO.File]::WriteAllText((Join-Path $env:LOCALAPPDATA 'agy\bin\agy.exe'),'stub')
    $target = Join-Path $env:USERPROFILE '.local\bin'
    $cli = Join-Path $target 'neon.exe'
    $panel = Join-Path $target 'Neon Panel.exe'
    $expected = (Get-FileHash -LiteralPath (Join-Path $Distribution 'neon.exe')).Hash
    & $installer -NoPath -NoShortcut
    if ((Get-FileHash -LiteralPath $cli).Hash -ne $expected) { throw 'Clean install failed.' }
    $failed = $false
    try { & $installer -NoPath -NoShortcut } catch { $failed = $true }
    if (!$failed) { throw 'An existing installation was overwritten without -Update.' }

    [IO.File]::WriteAllText($cli,'previous CLI')
    [IO.File]::WriteAllText($panel,'previous panel')
    $locked = [IO.File]::Open($panel,[IO.FileMode]::Open,[IO.FileAccess]::Read,[IO.FileShare]::Read)
    $failed = $false
    try {
        & $installer -Update -NoPath -NoShortcut
    } catch {
        $failed = $true
    } finally { $locked.Dispose() }
    if (!$failed -or [IO.File]::ReadAllText($cli) -cne 'previous CLI' -or [IO.File]::ReadAllText($panel) -cne 'previous panel') {
        throw 'Failed update left a mixed CLI and panel.'
    }
    & $installer -Update -NoPath -NoShortcut -CliOnly
    if ([IO.File]::ReadAllText($panel) -cne 'previous panel') { throw 'CLI-only updated the panel.' }
    & $installer -Update -NoPath -NoShortcut
    [IO.File]::Copy($previous, $cli, $true)
    $peer = Start-NeonFixtureMcp $cli
    Assert-NeonFixtureMcp $peer 1
    $failed = $false
    try { & $installer -Update -NoShortcut -NoPath } catch { $failed = $true }
    if (!$failed) { throw 'Live update requires explicit -KeepServices.' }
    & $installer -Update -NoShortcut -NoPath -KeepServices
    if ((Get-FileHash -LiteralPath $cli).Hash -ne $expected) { throw 'Live update did not replace the CLI.' }
    Assert-NeonFixtureMcp $peer 2
    Close-NeonFixtureMcp $peer
    $peer = $null
    $peer = Start-NeonFixtureMcp $cli
    Assert-NeonFixtureMcp $peer 3
    Close-NeonFixtureMcp $peer
    $peer = $null
    if (Get-ChildItem -LiteralPath $target -Filter '.neon-update-*' -Force) {
        throw 'The next startup failed to release retired binaries.'
    }
    $redirectHome = Join-Path $fixture 'redirect demo'
    $other = Join-Path $fixture 'must remain empty'
    [void][IO.Directory]::CreateDirectory($redirectHome)
    [void][IO.Directory]::CreateDirectory($other)
    $link = Join-Path $redirectHome '.local'
    [void](New-Item -Path $link -ItemType Junction -Target $other)
    try {
        $env:USERPROFILE = $redirectHome
        $failed = $false
        try { & $installer -NoPath -NoShortcut } catch { $failed = $true }
        if (!$failed -or (Get-ChildItem -LiteralPath $other -Force)) { throw 'Installer followed a redirected destination.' }
    } finally {
        if ([IO.File]::GetAttributes($link) -band [IO.FileAttributes]::ReparsePoint) {
            [IO.Directory]::Delete($link)
        }
    }
    Write-Host 'Verified isolated clean install, rollback, CLI-only update, running MCP replacement, cleanup and redirected path refusal.'
} finally {
    if ($peer) { Close-NeonFixtureMcp $peer }
    $env:USERPROFILE = $priorHome
    $env:LOCALAPPDATA = $priorLocal
    $env:CGO_ENABLED = $priorCGO
    $actual = (Resolve-Path -LiteralPath $fixture).ProviderPath
    if ($actual -ne $fixture -or [IO.Path]::GetDirectoryName($actual) -ne $parent -or
        ([IO.File]::GetAttributes($actual) -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'Test directory identity changed. Cleanup refused.'
    }
    Remove-Item -LiteralPath $actual -Recurse -Force
}

[CmdletBinding()]
param([switch]$GuardsOnly)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$temp = (Resolve-Path -LiteralPath ([IO.Path]::GetTempPath())).ProviderPath.TrimEnd('\')
$fixture = Join-Path $temp ('Neon package test ' + [guid]::NewGuid().ToString('N'))
[void][IO.Directory]::CreateDirectory($fixture)
try {
    # Only the build script is copied. A missing guard cannot run a live test.
    $build = Join-Path $fixture 'build.ps1'
    Copy-Item -LiteralPath (Join-Path $repo 'build.ps1') -Destination $build
    $flags = @('NEON_LIVE_CONTEXT','NEON_LIVE_TURN','NEON_LIVE_MEDIA','NEON_TRAY_TEST',
        'NEON_TEST_COHORT','NEON_TEST_WINDOW','NEON_TEST_WAIT_CHILD','NEON_CONPTY_FIXTURE')
    foreach ($flag in $flags) {
        $prior = [Environment]::GetEnvironmentVariable($flag)
        $failure = ''
        try {
            [Environment]::SetEnvironmentVariable($flag,'fixture')
            & $build -Package
        } catch {
            $failure = $_.Exception.Message
        } finally {
            [Environment]::SetEnvironmentVariable($flag,$prior)
        }
        if ($failure -notlike "*$flag*") { throw "Release guard for $flag failed. Observed $failure" }
    }
    Write-Host "Verified $($flags.Count) live and long-test guards."
    # Exercise parameter binding without ever building the minimal fixture.
    $priorLive = $env:NEON_LIVE_CONTEXT
    try {
        $env:NEON_LIVE_CONTEXT = 'fixture'
        foreach ($minutes in @(4,5,40,60,61)) {
            $valid = $minutes -ge 5 -and $minutes -le 60
            $bound = $false
            try {
                & $build -Package -TestTimeoutMinutes $minutes
            } catch [System.Management.Automation.ParameterBindingException] {
                if ($valid) { throw }
            } catch {
                if ($_.Exception.Message -notlike '*NEON_LIVE_CONTEXT*') { throw }
                $bound = $true
            }
            if ($valid -ne $bound) { throw "Invalid test timeout guard: $minutes" }
        }
    } finally {
        $env:NEON_LIVE_CONTEXT = $priorLive
    }
    Write-Host "Verified package test timeout range."
    if ($GuardsOnly) { return }

    $source = [IO.File]::ReadAllText((Join-Path $repo 'insights.go'))
    $version = [regex]::Match($source, '(?m)^const currentVersion\s*=\s*"([0-9]+\.[0-9]+\.[0-9]+)"').Groups[1].Value
    if (!$version) { throw 'Missing release version.' }
    $folder = Join-Path $repo 'dist'
    $zipName = "neon-$version-windows-x64.zip"
    $zipPath = Join-Path $folder $zipName
    $expected = (Get-FileHash -LiteralPath $zipPath -Algorithm SHA256).Hash.ToLowerInvariant()
    if ([IO.File]::ReadAllText("$zipPath.sha256").Trim() -cne "$expected  $zipName") {
        throw 'Checksum or companion filename mismatch.'
    }
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    $archive = [IO.Compression.ZipFile]::OpenRead($zipPath)
    $wanted = @('neon.exe','Neon Panel.exe','README.md','THIRD_PARTY_NOTICES.txt','install.ps1')
    try {
        $names = @($archive.Entries | ForEach-Object { $_.FullName })
        if (($names.Count -ne $wanted.Count) -or (Compare-Object $wanted $names -CaseSensitive)) {
            throw "Unexpected ZIP contents: $($names -join ', ')"
        }
    } finally {
        $archive.Dispose()
    }
    $unpacked = Join-Path $fixture 'unpacked'
    [IO.Compression.ZipFile]::ExtractToDirectory($zipPath,$unpacked)
    foreach ($name in $wanted) {
        $file = Join-Path $unpacked $name
        if ((Get-FileHash -LiteralPath $file).Hash -ne (Get-FileHash -LiteralPath (Join-Path $folder $name)).Hash) {
            throw "ZIP file and dist mismatch: $name"
        }
        if ($name.EndsWith('.exe')) {
            $meta = [Diagnostics.FileVersionInfo]::GetVersionInfo($file)
            if ($meta.ProductName -ne 'Neon' -or $meta.ProductVersion -ne "$version.0" -or $meta.FileVersion -ne "$version.0") {
                throw "Incorrect Windows metadata: $name $($meta.ProductName) $($meta.ProductVersion) $($meta.FileVersion)"
            }
        }
    }
    $cli = Join-Path $unpacked 'neon.exe'
    $nativeVersion = & $cli --version
    if ($LASTEXITCODE -ne 0 -or $nativeVersion -notlike "Neon $version *") { throw 'CLI version mismatch.' }
    & $cli guncelle dogrula $zipPath
    if ($LASTEXITCODE -ne 0) { throw 'Local CLI checksum check failed.' }
    $out = & $cli prova --json
    if ($LASTEXITCODE -ne 0) { throw 'CLI rehearsal failed.' }
    $result = ($out -join [Environment]::NewLine) | ConvertFrom-Json
    if (!$result.Passed -or $result.Mode -ne 'offline' -or $result.ModelCalls -ne 0 -or $result.Sessions.Count -ne 3) {
        throw 'Unexpected CLI rehearsal result.'
    }
    # The packaged doctor must diagnose a missing CLI without consulting
    # the developer's live account, project or installation.
    $isolated = Join-Path $fixture 'isolated profile'
    [void][IO.Directory]::CreateDirectory($isolated)
    $profileEnv = @{
        USERPROFILE = $isolated
        HOME = $isolated
        LOCALAPPDATA = $isolated
        CLAUDE_CONFIG_DIR = (Join-Path $isolated '.claude')
        PATH = (Join-Path $env:SystemRoot 'System32')
        NEON_AGY_RUN = $null
    }
    $priorEnv = @{}
    Push-Location -LiteralPath $isolated
    try {
        foreach ($name in $profileEnv.Keys) {
            $priorEnv[$name] = [Environment]::GetEnvironmentVariable($name)
            [Environment]::SetEnvironmentVariable($name,$profileEnv[$name])
        }
        $doctorOut = & $cli doktor --json
        if ($LASTEXITCODE -ne 0) { throw 'Offline diagnosis did not start.' }
        $doctor = ($doctorOut -join [Environment]::NewLine) | ConvertFrom-Json
        $missing = @($doctor.checks | Where-Object { $_.id -eq 'cli' -and $_.status -eq 'error' })
        if ($doctor.ready -ne $false -or $missing.Count -ne 1) { throw 'Missing CLI was not identified.' }
    } finally {
        foreach ($name in $priorEnv.Keys) {
            [Environment]::SetEnvironmentVariable($name,$priorEnv[$name])
        }
        Pop-Location
    }
    Write-Host "Verified Neon $version metadata, 5 ZIP entries, SHA-256, offline startup and missing CLI diagnosis."
} finally {
    $actual = (Resolve-Path -LiteralPath $fixture).ProviderPath
    if ($actual -ne $fixture -or (Split-Path -Parent $actual) -ne $temp -or
        ([IO.File]::GetAttributes($actual) -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'Test directory identity changed. Cleanup refused.'
    }
    Remove-Item -LiteralPath $actual -Recurse -Force
}

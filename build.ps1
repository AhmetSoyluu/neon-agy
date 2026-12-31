[CmdletBinding()]
param(
    [switch]$Package,
    [switch]$CheckExtras,
    [ValidateRange(5,60)][int]$TestTimeoutMinutes = 30
)

$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Use Windows x64 to build Neon.' }
# A release build must never inherit consent for live, UI or stress tests.
foreach ($item in Get-ChildItem -Path Env:) {
    if ($item.Name -match '^NEON_(LIVE_.*|TEST_.*|TRAY_TEST|CONPTY_FIXTURE)$' -and $item.Value) {
        throw "Unset $($item.Name) before building."
    }
}
if ($null -eq (Get-Command go -ErrorAction SilentlyContinue)) {
    throw 'Go 1.26 or later is required.'
}

function Invoke-NeonGo {
    & go @args
    if ($LASTEXITCODE -ne 0) { throw "go $($args -join ' ') failed ($LASTEXITCODE)" }
}

# Runs every test, split over a few processes of the same test program.
function Invoke-NeonTests([string[]]$Flags,[int]$Minutes) {
    $work = Join-Path ([IO.Path]::GetTempPath()) ('neon-test-' + [guid]::NewGuid().ToString('N'))
    [void][IO.Directory]::CreateDirectory($work)
    $running = @()
    try {
        $exe = Join-Path $work 'neon.test.exe'
        Invoke-NeonGo test -c @Flags -o $exe .
        $names = @(& $exe '-test.list' '.' | Where-Object { $_ -cmatch '^(Test|Example|Fuzz)' })
        if ($LASTEXITCODE -ne 0 -or $names.Count -eq 0) { throw 'Tests could not be listed.' }
        $parts = [Math]::Max(2,[Math]::Min(3,[Environment]::ProcessorCount))
        for ($i = 0; $i -lt $parts; $i++) {
            $mine = for ($n = $i; $n -lt $names.Count; $n += $parts) { $names[$n] }
            if (!$mine) { continue }
            $log = Join-Path $work "$i.log"
            $list = @('-test.paniconexit0',"-test.timeout=$($Minutes)m",'-test.count=1','-test.run',"^($($mine -join '|'))$")
            $process = Start-Process -FilePath $exe -ArgumentList $list -NoNewWindow -PassThru -RedirectStandardOutput $log -RedirectStandardError "$log.err"
            [void]$process.Handle # keeps the exit code readable
            $running += @{ Process = $process; Log = $log }
        }
        $failed = $false
        foreach ($part in $running) {
            $part.Process.WaitForExit()
            if ($part.Process.ExitCode -ne 0) {
                $failed = $true
                Get-Content -LiteralPath $part.Log,"$($part.Log).err" -Encoding UTF8 | Select-Object -Last 200 | Out-Host
            }
        }
        if ($failed) { throw "go test $Flags failed" }
        Write-Host "ok $($names.Count) tests $Flags"
    } finally {
        foreach ($part in $running) { if (!$part.Process.HasExited) { $part.Process.Kill() } }
        Remove-Item -LiteralPath $work -Recurse -Force -ErrorAction SilentlyContinue
    }
}

. (Join-Path $PSScriptRoot 'scripts\release-files.ps1')

Push-Location -LiteralPath $PSScriptRoot
$oldCGO = $env:CGO_ENABLED
$oldWork = $env:GOWORK
$stage = $null
try {
    $env:CGO_ENABLED = '0'
    $env:GOWORK = 'off'
    if ((Invoke-NeonGo env GOARCH) -ne 'amd64' -or (Invoke-NeonGo env GOOS) -ne 'windows') {
        throw 'This release targets windows/amd64.'
    }
    $insightsText = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'insights.go'))
    $versionMatch = [regex]::Match($insightsText, '(?m)^const currentVersion\s*=\s*"([0-9]+\.[0-9]+\.[0-9]+)"')
    if (-not $versionMatch.Success) { throw 'Could not read currentVersion from insights.go.' }
    $version = $versionMatch.Groups[1].Value

    if ($CheckExtras) {
        & node --test panel/app.test.cjs
        if ($LASTEXITCODE -ne 0) { throw 'Panel tests failed.' }
        & python -B -m unittest discover -s extras/kulak-goz
        if ($LASTEXITCODE -ne 0) { throw 'Media tests failed.' }
        & python -B extras/test_antigravity_app.py
        if ($LASTEXITCODE -ne 0) { throw 'Plugin tests failed.' }
    }

    $outDir = Join-Path $PSScriptRoot 'dist'
    [void][IO.Directory]::CreateDirectory($outDir)
    if ([IO.File]::GetAttributes($outDir) -band [IO.FileAttributes]::ReparsePoint) {
        throw 'Refusing redirected dist directory.'
    }
    $outDir = (Resolve-Path -LiteralPath $outDir).ProviderPath
    Invoke-NeonGo mod download
    Invoke-NeonGo mod verify

    # Build and test a private snapshot. Existing .syso files never enter
    # the snapshot and winres cannot overwrite a developer's resources.
    $stageName = '.neon-build-' + [guid]::NewGuid().ToString('N')
    $path = Join-Path $outDir $stageName
    if (Test-Path -LiteralPath $path) { throw 'Unexpected build directory collision.' }
    [void][IO.Directory]::CreateDirectory($path)
    $stage = $path
    $other = @('README.md','THIRD_PARTY_NOTICES.txt','install.ps1')
    $inputs = @('go.mod','go.sum','panel/neon.png') + $other
    $inputs += @(Get-ChildItem -LiteralPath $PSScriptRoot -File -Filter '*.go' | ForEach-Object { $_.Name })
    $template = '{{range .EmbedFiles}}{{println .}}{{end}}'
    $inputs += @(Invoke-NeonGo list -f $template .)
    $inputs += @(Invoke-NeonGo list -tags desktop -f $template .)
    foreach ($name in ($inputs | Where-Object { $_ } | Sort-Object -Unique)) {
        $original = [IO.Path]::GetFullPath((Join-Path $PSScriptRoot $name))
        $copy = [IO.Path]::GetFullPath((Join-Path $stage $name))
        if (!$original.StartsWith($PSScriptRoot + '\',[StringComparison]::OrdinalIgnoreCase) -or
            !$copy.StartsWith($stage + '\',[StringComparison]::OrdinalIgnoreCase) -or
            ([IO.File]::GetAttributes($original) -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Invalid build input: $name"
        }
        [void][IO.Directory]::CreateDirectory([IO.Path]::GetDirectoryName($copy))
        [IO.File]::Copy($original,$copy)
    }
    Push-Location -LiteralPath $stage
    try {
        Invoke-NeonGo run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --manifest gui --icon .\panel\neon.png --product-version "$version.0" --file-version "$version.0" --product-name 'Neon' --file-description 'Neon Hesap Merkezi'
        Invoke-NeonGo vet ./...
        Invoke-NeonGo vet -tags desktop ./...
        Invoke-NeonTests @() $TestTimeoutMinutes
        Invoke-NeonTests @('-tags','desktop') $TestTimeoutMinutes
        Invoke-NeonGo build -buildvcs=false -trimpath -ldflags '-s -w' -o '.\neon.exe' .
        Invoke-NeonGo build -tags desktop -buildvcs=false -trimpath -ldflags '-H=windowsgui -s -w' -o '.\Neon Panel.exe' .
    } finally {
        Pop-Location
    }
    $files = @('neon.exe','Neon Panel.exe') + $other
    if ($Package) {
        $zipName = "neon-$version-windows-x64.zip"
        $zip = Join-Path $stage $zipName
        New-NeonArchive -Folder $stage -Files $files -Path $zip
        $hash = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
        [IO.File]::WriteAllText("$zip.sha256", "$hash  $zipName" + [Environment]::NewLine, [Text.Encoding]::ASCII)
        $files += @($zipName, "$zipName.sha256")
        Write-Host "SHA256 $hash"
    }
    try {
        Publish-NeonFiles -Folder $stage -Files $files -Destination $outDir
    } catch {
        if ($_.Exception.Data['NeonKeepStage']) { $stage = $null }
        throw
    }
    Write-Host "Built Neon $version in $outDir"
} finally {
    $env:CGO_ENABLED = $oldCGO
    $env:GOWORK = $oldWork
    Pop-Location
    if ($stage) {
        $actual = (Resolve-Path -LiteralPath $stage).ProviderPath
        if ($actual -ne $stage -or [IO.Path]::GetDirectoryName($actual) -ne $outDir -or
            [IO.Path]::GetFileName($actual) -ne $stageName -or
            ([IO.File]::GetAttributes($actual) -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Build directory identity changed. Cleanup refused.'
        }
        Remove-Item -LiteralPath $actual -Recurse -Force
    }
}

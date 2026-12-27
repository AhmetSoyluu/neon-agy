[CmdletBinding()]
param([switch]$Package)

$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Use Windows x64 to build Neon.' }
if ((Get-Command go -ErrorAction SilentlyContinue) -eq $null) {
    throw 'Go 1.26 or later is required.'
}
function Invoke-NeonGo {
    & go @args
    if ($LASTEXITCODE -ne 0) { throw "go $($args -join ' ') failed ($LASTEXITCODE)" }
}

Push-Location -LiteralPath $PSScriptRoot
$oldCGO = $env:CGO_ENABLED
try {
    $env:CGO_ENABLED = '0'
    if ((Invoke-NeonGo env GOARCH) -ne 'amd64' -or (Invoke-NeonGo env GOOS) -ne 'windows') {
        throw 'This release targets windows/amd64.'
    }
    # Live tests are explicitly opt-in. Never run them while building a release.
    foreach ($name in @('NEON_LIVE_DIR','NEON_LIVE_HANDOFF','NEON_LIVE_RELAY','NEON_LIVE_MEDIA','NEON_TRAY_TEST','NEON_LIVE_PARALLEL')) {
        if ([Environment]::GetEnvironmentVariable($name)) { throw "Unset $name before building." }
    }
    $insightsText = [IO.File]::ReadAllText((Join-Path $PSScriptRoot 'insights.go'))
    $versionMatch = [regex]::Match($insightsText, '(?m)^const currentVersion\s*=\s*"([0-9]+\.[0-9]+\.[0-9]+)"')
    if (-not $versionMatch.Success) { throw 'Could not read currentVersion from insights.go.' }
    $version = $versionMatch.Groups[1].Value
    $outDir = Join-Path $PSScriptRoot 'dist'
    [void][IO.Directory]::CreateDirectory($outDir)
    Invoke-NeonGo mod download
    Invoke-NeonGo mod verify
    Invoke-NeonGo run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --manifest gui --icon .\panel\neon.png --product-version "$version.0" --file-version "$version.0" --product-name 'Neon' --file-description 'Neon Hesap Merkezi'
    Invoke-NeonGo vet ./...
    Invoke-NeonGo vet -tags desktop ./...
    Invoke-NeonGo test -count=1 -timeout=180s ./...
    Invoke-NeonGo test -tags desktop -count=1 -timeout=180s ./...
    Invoke-NeonGo build -buildvcs=false -trimpath -ldflags '-s -w' -o '.\dist\neon.exe' .
    Invoke-NeonGo build -tags desktop -buildvcs=false -trimpath -ldflags '-H=windowsgui -s -w' -o '.\dist\Neon Panel.exe' .
    foreach ($file in @('THIRD_PARTY_NOTICES.txt','README.md','install.ps1')) {
        Copy-Item -LiteralPath $file -Destination $outDir -Force
    }
    if ($Package) {
        # An allow-list prevents unrelated files in dist from entering the release.
        $files = @('neon.exe','Neon Panel.exe','README.md','THIRD_PARTY_NOTICES.txt','install.ps1')
        $paths = @($files | ForEach-Object { Join-Path $outDir $_ })
        $zip = Join-Path $outDir "neon-$version-windows-x64.zip"
        Compress-Archive -LiteralPath $paths -DestinationPath $zip -CompressionLevel Optimal -Force
        $hash = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
        [IO.File]::WriteAllText("$zip.sha256", "$hash  $([IO.Path]::GetFileName($zip))" + [Environment]::NewLine, [Text.Encoding]::ASCII)
        Write-Host "SHA256 $hash"
    }
    Write-Host "Built Neon in $outDir"
} finally {
    $env:CGO_ENABLED = $oldCGO
    Pop-Location
}

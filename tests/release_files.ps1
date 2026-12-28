[CmdletBinding()]
param()

$ErrorActionPreference = 'Stop'
. (Join-Path (Split-Path -Parent $PSScriptRoot) 'scripts\release-files.ps1')
$parent = (Resolve-Path -LiteralPath ([IO.Path]::GetTempPath())).ProviderPath.TrimEnd('\')
$fixture = Join-Path $parent ('Neon distribution test ' + [guid]::NewGuid().ToString('N'))
$folder = Join-Path $fixture 'staging'
$outDir = Join-Path $fixture 'destination'
$files = @('first.txt','last name.txt')
[void][IO.Directory]::CreateDirectory($folder)
[void][IO.Directory]::CreateDirectory($outDir)
try {
    foreach ($file in $files) {
        [IO.File]::WriteAllText((Join-Path $folder $file),"new $file")
        [IO.File]::WriteAllText((Join-Path $outDir $file),"old $file")
    }
    $first = Join-Path $folder 'one.zip'
    $second = Join-Path $folder 'two.zip'
    New-NeonArchive -Folder $folder -Files $files -Path $first
    [IO.File]::SetLastWriteTimeUtc((Join-Path $folder $files[0]), [DateTime]::UtcNow.AddYears(-1))
    New-NeonArchive -Folder $folder -Files $files -Path $second
    if ((Get-FileHash -LiteralPath $first).Hash -ne (Get-FileHash -LiteralPath $second).Hash) {
        throw 'ZIP metadata depends on source timestamps.'
    }

    # Force the second replacement to fail after the first was published.
    $blocked = [IO.File]::Open((Join-Path $outDir $files[-1]), [IO.FileMode]::Open, [IO.FileAccess]::Read, [IO.FileShare]::None)
    $failed = $false
    try {
        Publish-NeonFiles -Folder $folder -Files $files -Destination $outDir
    } catch {
        $failed = $true
    } finally {
        $blocked.Dispose()
    }
    if (!$failed) { throw 'Locked destination was not rejected.' }
    foreach ($file in $files) {
        if ([IO.File]::ReadAllText((Join-Path $outDir $file)) -ne "old $file") { throw "Rollback lost $file." }
        if ([IO.File]::ReadAllText((Join-Path $folder $file)) -ne "new $file") { throw "Rollback lost staged $file." }
    }
    Publish-NeonFiles -Folder $folder -Files $files -Destination $outDir
    foreach ($file in $files) {
        if ([IO.File]::ReadAllText((Join-Path $outDir $file)) -ne "new $file") { throw "Did not update $file." }
    }
    $bad = $false
    try { Publish-NeonFiles -Folder $folder -Files @('..\outside.txt') -Destination $outDir } catch { $bad = $true }
    if (!$bad) { throw 'Invalid destination accepted.' }
    Write-Host 'Verified stable ZIP and rollback after an interrupted replacement.'
} finally {
    $actual = (Resolve-Path -LiteralPath $fixture).ProviderPath
    if ($actual -ne $fixture -or [IO.Path]::GetDirectoryName($actual) -ne $parent -or
        ([IO.File]::GetAttributes($actual) -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'Test directory identity changed. Cleanup refused.'
    }
    Remove-Item -LiteralPath $actual -Recurse -Force
}

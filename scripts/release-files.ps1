# Used by the source build only. Stage and destination are on the same volume.
function New-NeonArchive([string]$Folder, [string[]]$Files, [string]$Path) {
    Add-Type -AssemblyName System.IO.Compression.FileSystem
    Add-Type -AssemblyName System.IO.Compression
    $archive = [IO.Compression.ZipFile]::Open($Path, [IO.Compression.ZipArchiveMode]::Create)
    try {
        foreach ($file in $Files) {
            if ([IO.Path]::GetFileName($file) -cne $file) { throw "Invalid archive name: $file" }
            $entry = $archive.CreateEntry($file, [IO.Compression.CompressionLevel]::Optimal)
            # The last-write time must be set before the entry is opened.
            $entry.LastWriteTime = [DateTimeOffset]::new(2000,1,1,0,0,0,[TimeSpan]::Zero)
            $source = [IO.File]::OpenRead((Join-Path $Folder $file))
            try {
                $output = $entry.Open()
                try { $source.CopyTo($output) } finally { $output.Dispose() }
            } finally {
                $source.Dispose()
            }
        }
    } finally {
        $archive.Dispose()
    }
}

function Publish-NeonFiles([string]$Folder, [string[]]$Files, [string]$Destination) {
    foreach ($directory in @($Folder, $Destination)) {
        if (![IO.Directory]::Exists($directory) -or ([IO.File]::GetAttributes($directory) -band [IO.FileAttributes]::ReparsePoint)) {
            throw "Invalid build directory: $directory"
        }
    }
    $invalid = [IO.FileAttributes]::ReparsePoint -bor [IO.FileAttributes]::Directory
    $plan = foreach ($file in $Files) {
        if (!$file -or $file -in @('.', '..') -or [IO.Path]::GetFileName($file) -cne $file -or
            $file.IndexOfAny([IO.Path]::GetInvalidFileNameChars()) -ge 0) {
            throw "Invalid build filename: $file"
        }
        $target = Join-Path $Destination $file
        $built = Join-Path $Folder $file
        $replacing = Test-Path -LiteralPath $target
        if (([IO.File]::GetAttributes($built) -band $invalid) -or
            ($replacing -and ([IO.File]::GetAttributes($target) -band $invalid))) {
            throw "Unexpected input or output path: $file"
        }
        [pscustomobject]@{
            Target = $target
            Built = $built
            Backup = Join-Path $Folder ([IO.Path]::GetRandomFileName())
            Replacing = $replacing
        }
    }
    $done = [Collections.Stack]::new()
    try {
        foreach ($item in $plan) {
            if ($item.Replacing) {
                [IO.File]::Replace($item.Built, $item.Target, $item.Backup)
            } else {
                [IO.File]::Move($item.Built, $item.Target)
            }
            $done.Push($item)
        }
    } catch {
        $initial = $_
        $failed = @()
        while ($done.Count) {
            $item = $done.Pop()
            try {
                if ($item.Replacing) {
                    [IO.File]::Replace($item.Backup, $item.Target, $item.Built)
                } else {
                    [IO.File]::Move($item.Target, $item.Built)
                }
            } catch {
                $failed += $item.Target
            }
        }
        if ($failed.Count) {
            $errorInfo = [IO.IOException]::new("Rollback incomplete. Retain $Folder to restore $($failed -join ', ')", $initial.Exception)
            $errorInfo.Data['NeonKeepStage'] = $true
            throw $errorInfo
        }
        throw $initial
    }
}

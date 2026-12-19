param(
    [Parameter(Mandatory)][string]$PublishDirectory,
    [Parameter(Mandatory)][string]$Destination
)

$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.IO.Compression
Add-Type -AssemblyName System.IO.Compression.FileSystem
$root = (Get-Item -LiteralPath $PublishDirectory).FullName.TrimEnd('\', '/') + '\'
$output = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Destination)
if (!(Test-Path -LiteralPath (Join-Path $root 'Atlas.exe') -PathType Leaf)) {
    throw "Missing Atlas.exe in $root"
}

# Windows PowerShell 5.1's CreateFromDirectory writes backslashes. Go's
# zip filesystem expects slash-separated names, even on Windows.
$temp = "$output.$([guid]::NewGuid()).tmp"
try {
    $archive = [IO.Compression.ZipFile]::Open($temp, [IO.Compression.ZipArchiveMode]::Create)
    try {
        Get-ChildItem -LiteralPath $root -File -Recurse | ForEach-Object {
            $entry = $_.FullName.Substring($root.Length).Replace('\', '/')
            [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($archive, $_.FullName, $entry)
        }
    } finally {
        $archive.Dispose()
    }
    Move-Item -LiteralPath $temp -Destination $output -Force
} finally {
    if (Test-Path -LiteralPath $temp) { Remove-Item -LiteralPath $temp }
}

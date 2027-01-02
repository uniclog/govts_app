param([string]$Destination = '')
$ErrorActionPreference = 'Stop'
$manifest = Join-Path $PSScriptRoot 'manifest.json'
$metadata = Get-Content -LiteralPath $manifest -Raw -Encoding UTF8 | ConvertFrom-Json
if ($metadata.apiVersion -ne 2 -or $metadata.runtime -ne 'wasi-command-v1') { throw 'Unsupported module ABI' }
$dist = Join-Path $PSScriptRoot 'dist'
New-Item -ItemType Directory -Force -Path $dist | Out-Null
$wasm = Join-Path $dist 'module.wasm'
$oldGOOS, $oldGOARCH, $oldCGO = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
Push-Location $PSScriptRoot
try {
    $env:GOOS = 'wasip1'; $env:GOARCH = 'wasm'; $env:CGO_ENABLED = '0'
    go build -buildvcs=false -trimpath -ldflags '-s -w' -o $wasm .
    if ($LASTEXITCODE -ne 0) { throw 'WASM module build failed' }
} finally {
    Pop-Location
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $oldGOOS, $oldGOARCH, $oldCGO
}
if (!$Destination) { $Destination = Join-Path $dist "$($metadata.id)-$($metadata.version).zip" }
$target = [IO.Path]::GetFullPath($Destination)
if ([IO.Path]::GetExtension($target) -ne '.zip') { throw 'Destination must be ZIP' }
New-Item -ItemType Directory -Force -Path (Split-Path -Parent $target) | Out-Null
Add-Type -AssemblyName System.IO.Compression
$stream = [IO.File]::Open($target, [IO.FileMode]::Create)
try {
    $zip = [IO.Compression.ZipArchive]::new($stream, [IO.Compression.ZipArchiveMode]::Create, $true)
    try {
        foreach ($name in @('manifest.json', 'module.wasm')) {
            $source = if ($name -eq 'module.wasm') { $wasm } else { $manifest }
            $entry = $zip.CreateEntry($name)
            $output = $entry.Open(); $inputFile = [IO.File]::OpenRead($source)
            try { $inputFile.CopyTo($output) } finally { $inputFile.Dispose(); $output.Dispose() }
        }
    } finally { $zip.Dispose() }
} finally { $stream.Dispose() }
Write-Output $target

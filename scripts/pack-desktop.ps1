[CmdletBinding()]
param(
    [Parameter(Mandatory)][string]$Path,
    [string]$Output = $Path
)

$ErrorActionPreference = 'Stop'
$source = (Resolve-Path -LiteralPath $Path).Path
$target = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($Output)
$directory = Split-Path -Parent $target
$version = '5.3.1'
$archiveName = "upx-$version-win64.zip"
$cache = Join-Path $PSScriptRoot '../bin/upx'
$archive = Join-Path $cache $archiveName
$expected = '9FF51D1646153B33E8C595B02A4F042FE76BE6E7F0ABCB752918373AC1F9AF04'
$limit = 15000000

New-Item -ItemType Directory -Force -Path $cache | Out-Null
if (!(Test-Path -LiteralPath $archive)) {
    Invoke-WebRequest -UseBasicParsing -Uri "https://github.com/upx/upx/releases/download/v$version/$archiveName" -OutFile $archive
}
if ((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ne $expected) {
    throw "Invalid UPX archive checksum: $archive"
}
Expand-Archive -LiteralPath $archive -DestinationPath $cache -Force
$upx = Join-Path $cache "upx-$version-win64/upx.exe"
$packed = Join-Path $directory ("sonoryx-" + [guid]::NewGuid().ToString() + ".exe")
try {
    & $upx -9 --no-lzma -o $packed $source
    if ($LASTEXITCODE -ne 0) { throw 'UPX compression failed' }
    & $upx -t $packed
    if ($LASTEXITCODE -ne 0) { throw 'UPX verification failed' }
    $size = (Get-Item -LiteralPath $packed).Length
    if ($size -gt $limit) { throw "Desktop executable exceeds 15 MB: $size bytes" }
    if (Test-Path -LiteralPath $target) {
        [IO.File]::Replace($packed, $target, [System.Management.Automation.Language.NullString]::Value)
    } else {
        [IO.File]::Move($packed, $target)
    }
    Write-Host "Packed desktop: $target ($size bytes)"
} finally {
    if (Test-Path -LiteralPath $packed) { Remove-Item -LiteralPath $packed }
}

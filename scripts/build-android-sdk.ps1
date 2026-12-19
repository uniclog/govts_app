[CmdletBinding()]
param(
    # Output zip; scripts/build-android-sdk.sh defaults to bin/android-sdk.zip.
    [string]$Output
)

# Runs scripts/build-android-sdk.sh with Git Bash: the bash found on PATH may be
# WSL, which sees neither the Windows Go nor the Android SDK.

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version Latest

$gitExecPath = & git --exec-path
if ($LASTEXITCODE -ne 0 -or -not $gitExecPath) { throw 'Git for Windows is required (git --exec-path failed)' }
# <Git>/mingw64/libexec/git-core -> <Git>/bin/bash.exe
$bash = Join-Path (Split-Path (Split-Path (Split-Path $gitExecPath -Parent) -Parent) -Parent) 'bin\bash.exe'
if (-not (Test-Path $bash)) { throw "Git Bash not found: $bash" }

if (-not $env:ANDROID_HOME) {
    $studioDefault = Join-Path $env:LOCALAPPDATA 'Android\Sdk'
    if (-not (Test-Path $studioDefault)) {
        throw 'Set ANDROID_HOME to the Android SDK folder (Android Studio: Settings > Languages & Frameworks > Android SDK)'
    }
    $env:ANDROID_HOME = $studioDefault
}

$arguments = @((Join-Path $PSScriptRoot 'build-android-sdk.sh'))
if ($Output) { $arguments += $Output }
& $bash @arguments
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

# The Android client in apps/android builds against app/libs/sonoryx.aar.
$zip = if ($Output) { $Output } else { Join-Path $PSScriptRoot '..\bin\android-sdk.zip' }
$libs = Join-Path $PSScriptRoot '..\apps\android\app\libs'
New-Item -ItemType Directory -Force $libs | Out-Null
Add-Type -AssemblyName System.IO.Compression.FileSystem
$archive = [System.IO.Compression.ZipFile]::OpenRead((Resolve-Path $zip))
try {
    foreach ($name in 'sonoryx.aar', 'sonoryx-sources.jar') {
        $entry = $archive.GetEntry($name)
        if ($entry) { [System.IO.Compression.ZipFileExtensions]::ExtractToFile($entry, (Join-Path $libs $name), $true) }
    }
} finally {
    $archive.Dispose()
}
Write-Host "==> Copied sonoryx.aar to apps/android/app/libs"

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
exit $LASTEXITCODE

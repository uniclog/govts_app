$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$cache = Join-Path $root 'bin/aec3'
$build = Join-Path $cache 'build'
$runtime = Join-Path $root 'internal/audio/aec3/runtime'
# WebRTC 2.1 does not compile with the Abseil releases that followed this one.
$sources = @(
    @{ Name = 'webrtc'; Url = 'https://gitlab.freedesktop.org/pulseaudio/webrtc-audio-processing.git'; Revision = '846fe90a289f58b7c9303a635142aa2c7caa93e5' },
    @{ Name = 'abseil'; Url = 'https://github.com/abseil/abseil-cpp.git'; Revision = '4447c7562e3bc702ade25105912dce503f0c4010' }
)

function Invoke-Native([string]$program, [string[]]$arguments) {
    & $program @arguments
    if ($LASTEXITCODE -ne 0) { throw "$program failed with exit code $LASTEXITCODE" }
}

New-Item -ItemType Directory -Force -Path $cache, $runtime | Out-Null
$paths = @{}
foreach ($source in $sources) {
    $path = Join-Path $cache "$($source.Name)-$($source.Revision.Substring(0, 12))"
    $paths[$source.Name] = $path
    if (!(Test-Path (Join-Path $path '.git'))) {
        Invoke-Native git @('init', '--quiet', $path)
    }
    if (!(Test-Path (Join-Path $path 'README.md'))) {
        Invoke-Native git @('-C', $path, 'fetch', '--quiet', '--depth=1', $source.Url, $source.Revision)
        Invoke-Native git @('-C', $path, '-c', 'advice.detachedHead=false', 'checkout', '--quiet', '--detach', $source.Revision)
    }
    if ((git -C $path rev-parse HEAD) -ne $source.Revision) { throw "Unexpected $($source.Name) revision" }
}
Invoke-Native cmake @('-S', $PSScriptRoot, '-B', $build, '-G', 'Ninja', '-DCMAKE_BUILD_TYPE=Release',
    "-DAEC3_SOURCE=$($paths['webrtc'])", "-DABSEIL_SOURCE=$($paths['abseil'])")
Invoke-Native cmake @('--build', $build, '--target', 'aec3', '--parallel')
Copy-Item -LiteralPath (Join-Path $build 'lib/libaec3.a') -Destination $runtime -Force
Copy-Item -LiteralPath (Join-Path $PSScriptRoot 'aec3.h') -Destination $runtime -Force

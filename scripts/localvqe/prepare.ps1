$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$revision = 'cf5bac96b3b1b49d6b0ca2ca2d75534785fc038c'
$cache = Join-Path $root "bin/localvqe/$revision"
$source = Join-Path $cache 'src'
$build = Join-Path $cache 'build'
$runtime = Join-Path $root 'internal/audio/localvqe/runtime'
$models = @{
    'localvqe-pi-v1-49k-f32.gguf' = '0E0C82A8E9703E818B64DEDD0FC306394CF5BBB59FCEC1CCCA82099D352D0C26'
}

function Invoke-Native([string]$program, [string[]]$arguments) {
    & $program @arguments
    if ($LASTEXITCODE -ne 0) { throw "$program failed with exit code $LASTEXITCODE" }
}

function Get-ModelHash([string]$path) {
    $sha = [System.Security.Cryptography.SHA256]::Create()
    try {
        $bytes = $sha.ComputeHash([System.IO.File]::ReadAllBytes($path))
        return [BitConverter]::ToString($bytes).Replace('-', '')
    } finally {
        $sha.Dispose()
    }
}

New-Item -ItemType Directory -Force -Path $cache, $runtime | Out-Null
if (!(Test-Path (Join-Path $source '.git'))) {
    Invoke-Native git @('init', $source)
}
if (!(Test-Path (Join-Path $source 'ggml/localvqe_api.cpp'))) {
    Invoke-Native git @('-C', $source, 'fetch', '--depth=1', 'https://github.com/localai-org/LocalVQE.git', $revision)
    Invoke-Native git @('-C', $source, 'checkout', '--detach', $revision)
}
if ((git -C $source rev-parse HEAD) -ne $revision) { throw 'Unexpected LocalVQE revision' }
$ggml = Join-Path $source 'ggml/vendor/ggml'
if (!(Test-Path (Join-Path $ggml 'include/ggml.h'))) {
    Invoke-Native git @('-C', $source, 'submodule', 'update', '--init', '--depth=1', 'ggml/vendor/ggml')
}
if (!(Select-String -Quiet -Path (Join-Path $ggml 'include/ggml.h') -Pattern 'ggml_gru')) {
    Invoke-Native git @('-C', $ggml, 'apply', '--whitespace=nowarn', '../../patches/ggml-gru.patch')
}
if (!(Select-String -Quiet -Path (Join-Path $source 'ggml/daf_frontend.h') -Pattern 'silent_blocks')) {
    Invoke-Native git @('-C', $source, 'apply', '--whitespace=nowarn', (Join-Path $PSScriptRoot 'skip-silent-echo-filter.patch'))
}
Invoke-Native cmake @('-S', $PSScriptRoot, '-B', $build, '-G', 'Ninja', '-DCMAKE_BUILD_TYPE=Release',
    '-DCMAKE_TRY_COMPILE_TARGET_TYPE=STATIC_LIBRARY', "-DLOCALVQE_SOURCE=$source")
Invoke-Native cmake @('--build', $build, '--target', 'localvqe', '--parallel', '4')
Copy-Item -Path (Join-Path $build 'lib/*.a') -Destination $runtime -Force
Copy-Item -LiteralPath (Join-Path $source 'ggml/localvqe_api.h') -Destination $runtime -Force
foreach ($name in $models.Keys) {
    $target = Join-Path $runtime $name
    if ((Test-Path $target) -and (Get-ModelHash $target) -eq $models[$name]) { continue }
    $download = Join-Path $cache $name
    Invoke-Native curl.exe @('--fail', '--location', '--retry', '2', '--output', $download, "https://huggingface.co/LocalAI-io/LocalVQE/resolve/main/$name")
    if ((Get-ModelHash $download) -ne $models[$name]) { throw "Invalid checksum for $name" }
    Copy-Item -LiteralPath $download -Destination $target -Force
}

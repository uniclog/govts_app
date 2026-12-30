param([switch]$Standalone)

$ErrorActionPreference = 'Stop'
$root = (Resolve-Path (Join-Path $PSScriptRoot '../..')).Path
$revision = 'cf5bac96b3b1b49d6b0ca2ca2d75534785fc038c'
$cache = Join-Path $root "bin/localvqe/$revision"
$source = Join-Path $cache 'src'
$build = Join-Path $cache 'build'
$runtime = Join-Path $root 'bin/localvqe'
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
foreach ($name in $models.Keys) {
    $target = Join-Path $cache $name
    if ((Test-Path $target) -and (Get-ModelHash $target) -eq $models[$name]) { continue }
    $download = "$target.download"
    Invoke-Native curl.exe @('--fail', '--location', '--retry', '2', '--output', $download, "https://huggingface.co/LocalAI-io/LocalVQE/resolve/main/$name")
    if ((Get-ModelHash $download) -ne $models[$name]) { throw "Invalid checksum for $name" }
    Move-Item -LiteralPath $download -Destination $target -Force
}
$model = (Join-Path $cache 'localvqe-pi-v1-49k-f32.gguf').Replace('\', '/')
Invoke-Native cmake @('-S', $PSScriptRoot, '-B', $build, '-G', 'Ninja', '-DCMAKE_BUILD_TYPE=Release',
    '-DCMAKE_TRY_COMPILE_TARGET_TYPE=STATIC_LIBRARY', "-DLOCALVQE_SOURCE=$source", "-DLOCALVQE_MODEL=$model")
$dev = Join-Path $root 'internal/audio/localvqe/runtime'
New-Item -ItemType Directory -Force -Path $dev | Out-Null
if ($Standalone) {
    Invoke-Native cmake @('--build', $build, '--target', 'localvqe_static', '--parallel', '4')
    foreach ($lib in 'liblocalvqe_static.a', 'ggml.a', 'ggml-cpu.a', 'ggml-base.a') {
        Copy-Item -LiteralPath (Join-Path $build "lib/$lib") -Destination $dev -Force
    }
    Copy-Item -LiteralPath (Join-Path $source 'ggml/localvqe_api.h') -Destination $dev -Force
    Copy-Item -LiteralPath $model -Destination $dev -Force
    return
}
Invoke-Native cmake @('--build', $build, '--target', 'localvqe', '--parallel', '4')
$built = Join-Path $build 'lib/LocalVQE.dll'
$installed = Join-Path $runtime 'LocalVQE.dll'
# A running dev client keeps its DLL locked while hot reload builds the next one.
if (!(Test-Path $installed) -or (Get-ModelHash $installed) -ne (Get-ModelHash $built)) {
    Copy-Item -LiteralPath $built -Destination $installed -Force
}
# Only an explicit localvqe development build pins this locally built DLL.
Get-ModelHash $installed | Set-Content -Encoding ascii (Join-Path $dev 'LocalVQE.sha256')

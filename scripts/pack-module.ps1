param([string]$Destination = '')
$ErrorActionPreference = 'Stop'
$moduleBuild = Join-Path (Split-Path -Parent $PSScriptRoot) 'modules/telegram-notifications/build.ps1'
& $moduleBuild -Destination $Destination
if ($LASTEXITCODE -ne 0) { throw 'Module packaging failed' }

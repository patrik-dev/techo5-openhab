<#
.SYNOPSIS
  Cross-compiles a package of the echod module for the Echo Show 5 (cronos, linux/arm v7).
.EXAMPLE
  ./tools/build.ps1                                         # ./cmd/reloaded -> bin/reloaded-arm
  ./tools/build.ps1 -Pkg ./cmd/echod -Name echod            # -> bin/echod-arm
#>
param(
    [string]$Pkg = './cmd/reloaded',
    [string]$Name = 'reloaded',
    [string]$Out = 'bin'
)

$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot

$go = (Get-Command go -ErrorAction SilentlyContinue).Source
if (-not $go) {
    $candidate = 'C:\Program Files\Go\bin\go.exe'
    if (Test-Path $candidate) { $go = $candidate }
    else { Write-Error 'go not found (install: winget install GoLang.Go)'; exit 1 }
}

$outDir = if ([System.IO.Path]::IsPathRooted($Out)) { $Out } else { Join-Path $repo $Out }
New-Item -ItemType Directory -Force $outDir | Out-Null
$outFile = Join-Path $outDir "$Name-arm"

$saved = @{}
foreach ($v in 'GOOS', 'GOARCH', 'GOARM', 'CGO_ENABLED') { $saved[$v] = [Environment]::GetEnvironmentVariable($v, 'Process') }
$code = 0
Push-Location (Join-Path $repo 'echod')
try {
    $env:GOOS = 'linux'; $env:GOARCH = 'arm'; $env:GOARM = '7'; $env:CGO_ENABLED = '0'
    & $go build -trimpath -ldflags '-s -w' -o $outFile $Pkg
    $code = $LASTEXITCODE
}
finally {
    Pop-Location
    foreach ($v in $saved.Keys) { [Environment]::SetEnvironmentVariable($v, $saved[$v], 'Process') }
}
if ($code -ne 0) { Write-Error "go build failed (exit $code)"; exit $code }
Write-Host "built $outFile"

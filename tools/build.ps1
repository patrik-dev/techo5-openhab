<#
.SYNOPSIS
  Cross-compiles a package of the echod module for the Echo Show 5 (cronos, linux/arm v7)
  or, with -Dot, for the Echo Dot 2nd gen (biscuit), with -Dot3, 3rd gen (donut,
  crumpet), with -Dot4, 4th gen (brownie), or, with -Dot5, 5th gen (cannoli).
.EXAMPLE
  ./tools/build.ps1                                         # ./cmd/reloaded -> bin/reloaded-arm
  ./tools/build.ps1 -Dot                                    # -> bin/reloaded-dot-arm
  ./tools/build.ps1 -Dot3                                   # -> bin/reloaded-dot3-arm
  ./tools/build.ps1 -Dot4                                   # -> bin/reloaded-dot4-arm
  ./tools/build.ps1 -Dot5                                   # -> bin/reloaded-dot5-arm
  ./tools/build.ps1 -Pkg ./cmd/echod -Name echod            # -> bin/echod-arm
#>
param(
    [string]$Pkg = './cmd/reloaded',
    [string]$Name = 'reloaded',
    [string]$Out = 'bin',
    [switch]$Dot,
    [switch]$Dot3,
    [switch]$Dot4,
    [switch]$Dot5,
    [string]$Version = 'dev'   # "v0.15.0-dev" is offered v0.15.0 once that is published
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
$tags = @()
if ($Dot) { $Name = "$Name-dot"; $tags = @('-tags', 'dot') }
if ($Dot3) { $Name = "$Name-dot3"; $tags = @('-tags', 'dot,donut') }
if ($Dot4) { $Name = "$Name-dot4"; $tags = @('-tags', 'dot,cannoli,brownie') }
if ($Dot5) { $Name = "$Name-dot5"; $tags = @('-tags', 'dot,cannoli') }
$outFile = Join-Path $outDir "$Name-arm"

$saved = @{}
foreach ($v in 'GOOS', 'GOARCH', 'GOARM', 'CGO_ENABLED') { $saved[$v] = [Environment]::GetEnvironmentVariable($v, 'Process') }
$code = 0
Push-Location (Join-Path $repo 'echod')
try {
    $env:GOOS = 'linux'; $env:GOARCH = 'arm'; $env:GOARM = '7'; $env:CGO_ENABLED = '0'
    & $go build @tags -trimpath -ldflags "-s -w -X main.version=$Version" -o $outFile $Pkg
    $code = $LASTEXITCODE
}
finally {
    Pop-Location
    foreach ($v in $saved.Keys) { [Environment]::SetEnvironmentVariable($v, $saved[$v], 'Process') }
}
if ($code -ne 0) { Write-Error "go build failed (exit $code)"; exit $code }
Write-Host "built $outFile"

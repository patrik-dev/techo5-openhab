<#
.SYNOPSIS
  Takes a picture of what the Echo Show's screen shows (landscape, 960x480) and saves it as local/shots/<Name>.png.
  Silent and read-only on the device: works beside TECHO5 and beside reloaded.
.EXAMPLE
  ./tools/screenshot.ps1 -Name task1-idle
#>
param([Parameter(Mandatory)][ValidatePattern('^[A-Za-z0-9_-]+$')][string]$Name)
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\device.ps1"
$repo = Split-Path -Parent $PSScriptRoot

$remoteBin = '/data/local/tmp/fbshot'
$remotePng = '/data/local/tmp/shot.png'

# Build fbshot when there is none yet or its sources are newer than the binary.
$bin = Join-Path $repo 'bin\fbshot-arm'
$src = Get-ChildItem (Join-Path $repo 'echod\cmd\reloaded\fbshot') -Filter '*.go' | Where-Object { $_.Name -notlike '*_test.go' }
$stale = -not (Test-Path $bin)
if (-not $stale) {
    $built = (Get-Item $bin).LastWriteTimeUtc
    $stale = [bool]($src | Where-Object { $_.LastWriteTimeUtc -gt $built })
}
if ($stale) { & "$PSScriptRoot\build.ps1" -Pkg ./cmd/reloaded/fbshot -Name fbshot }

# Copy it over when the device has none or a different one.
$localHash = (Get-FileHash -Algorithm MD5 $bin).Hash.ToLowerInvariant()
$remoteHash = ''
try { $remoteHash = (Invoke-Device "md5sum $remoteBin 2>/dev/null || true" | Out-String).Trim().Split(' ')[0] } catch { $remoteHash = '' }
if ($remoteHash -ne $localHash) {
    Invoke-Device 'mkdir -p /data/local/tmp'
    Copy-ToDevice $bin $remoteBin
    Invoke-Device "chmod 700 $remoteBin"
}

$shots = Join-Path $repo 'local\shots'
New-Item -ItemType Directory -Force $shots | Out-Null
$dest = Join-Path $shots "$Name.png"
$cfg = Get-DeviceConfig
$sshArgs = Get-DeviceSshArgs $cfg
# The PNG on the device is removed whatever happens, also when fbshot fails halfway through writing it.
try {
    Invoke-Device "$remoteBin -o $remotePng"
    & scp.exe -O @sshArgs "root@$($cfg.Host):$remotePng" $dest
    if ($LASTEXITCODE -ne 0) { throw "scp failed with exit code $LASTEXITCODE" }
}
finally {
    Invoke-Device "rm -f $remotePng"
}
Write-Host "saved $dest"

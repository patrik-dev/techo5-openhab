<#
.SYNOPSIS
  Fetches the configuration from the device into local/config.json (the old one is kept as local/config.json.bak).
.DESCRIPTION
  Use it after the configuration page on the device changed settings, before tools/deploy.ps1 -Config.
  The content is never shown. Afterwards local/config.pushed.sha256 holds the device file's hash, so the
  next tools/deploy.ps1 -Config goes through.
.EXAMPLE
  ./tools/pull-config.ps1
#>
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\device.ps1"
$repo = Split-Path -Parent $PSScriptRoot
$deviceConfig = '/data/misc/techo-reloaded/config.json'
$local = Join-Path $repo 'local'
$target = Join-Path $local 'config.json'
$backup = Join-Path $local 'config.json.bak'
$incoming = Join-Path $local 'config.json.pulled'
$pushedHash = Join-Path $local 'config.pushed.sha256'

New-Item -ItemType Directory -Force -Path $local | Out-Null
$cfg = Get-DeviceConfig
$sshArgs = Get-DeviceSshArgs $cfg
& scp.exe -O -q @sshArgs "root@$($cfg.Host):$deviceConfig" $incoming
if ($LASTEXITCODE -ne 0) {
    Remove-Item -LiteralPath $incoming -Force -ErrorAction SilentlyContinue
    throw "scp failed with exit code $LASTEXITCODE (is there a configuration on the device?)"
}
if ((Get-Item -LiteralPath $incoming).Length -eq 0) {
    Remove-Item -LiteralPath $incoming -Force
    throw 'the configuration on the device is empty; local/config.json left as it was'
}
# Compare with the device's own hash so a broken copy is not taken (only hashes are printed, never content).
$remote = (Invoke-Device "sha256sum $deviceConfig" | Out-String).Trim()
$remoteHash = ($remote -split '\s+')[0].ToLowerInvariant()
$hash = (Get-FileHash -LiteralPath $incoming -Algorithm SHA256).Hash.ToLowerInvariant()
if ($hash -ne $remoteHash) {
    Remove-Item -LiteralPath $incoming -Force
    throw 'the copy does not match the device file (changed while copying?); try again'
}
if (Test-Path -LiteralPath $target) {
    Move-Item -LiteralPath $target -Destination $backup -Force
}
Move-Item -LiteralPath $incoming -Destination $target
$hash | Set-Content -LiteralPath $pushedHash -Encoding ascii
Write-Host "local/config.json updated from the device (sha256 $($hash.Substring(0, 12))...); the previous one is local/config.json.bak"

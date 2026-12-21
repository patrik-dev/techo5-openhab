<#
.SYNOPSIS
  Stops reloaded and lets init start TECHO5 again (removes the hold file).
.DESCRIPTION
  When reloaded is installed (tools/install.ps1), its boot supervisor is stopped too: TECHO5 runs until
  the next reboot, which starts reloaded again. For good: tools/uninstall.ps1.
#>
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\device.ps1"
$supervised = Test-Supervisor
# The supervisor stops reloaded and removes the hold itself. Otherwise the hold goes only once reloaded
# is gone (up to 10 s, then it is killed: with music playing its teardown stops ffmpeg), so TECHO5 never
# starts while reloaded still holds the audio devices.
Invoke-Device $StopAllCmd
Write-Host 'restore requested: init starts techo5 again within a few seconds'
if ($supervised) {
    Write-Host 'Hinweis: TECHO5 läuft nur bis zum nächsten Neustart, dann startet reloaded wieder. Dauerhaft: tools/uninstall.ps1'
}

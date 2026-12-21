<#
.SYNOPSIS
  Shows the reloaded log from the device. -Follow keeps tailing it.
.DESCRIPTION
  -Boot shows what happened at boot instead: the supervisor's log (supervise.log), why it last handed
  back to TECHO5 (fallback), the boot counter (boots) and the end of crash.log.
#>
param([switch]$Follow, [int]$Lines = 100, [switch]$Boot)
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\device.ps1"
if ($Boot) {
    $d = '/data/techo-reloaded'
    $cmd = "echo '== supervise.log =='; tail -n $Lines $d/supervise.log 2>/dev/null || echo '(fehlt)'; " +
        "echo '== fallback (warum zuletzt TECHO5 lief) =='; cat $d/fallback 2>/dev/null || echo '(keine)'; " +
        "echo '== boots (Starts ohne 10 min Laufzeit) =='; cat $d/boots 2>/dev/null || echo '(0)'; " +
        "echo '== crash.log (Ende) =='; tail -n 30 $d/crash.log 2>/dev/null || echo '(fehlt)'"
    Invoke-DeviceUtf8 $cmd
    return
}
$f = if ($Follow) { '-f ' } else { '' }
Invoke-Device "tail -n $Lines $f/data/techo-reloaded/reloaded.log"

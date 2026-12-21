<#
.SYNOPSIS
  Installiert reloaded dauerhaft: es startet bei jedem Einschalten anstelle von TECHO5 (docs/de/betrieb.md).
.DESCRIPTION
  Baut und kopiert reloaded wie deploy.ps1 (mit -Config auch die Konfiguration), prüft auf dem Gerät,
  ob reloaded jetzt starten darf (reloaded -preflight) und ob SSH nach einem Neustart wiederkommt
  (reloaded -ssh-check: SSH in TECHO5 eingeschaltet, Schlüssel da), schreibt /data/techo5-linux/rc.local und startet
  es gleich: der Aufpasser (reloaded -supervise) beendet TECHO5 und startet reloaded. Programmdatei und
  Konfiguration werden erst nach der Prüfung eingesetzt, zusammen in einem Schritt.
  Ein rc.local, das nicht von diesem Skript stammt, wird nie überschrieben.
  Rückgängig: tools/uninstall.ps1 (dauerhaft) oder tools/restore.ps1 (bis zum nächsten Neustart).
.EXAMPLE
  ./tools/install.ps1 -Config local/config.json
#>
param([string]$Config, [switch]$Force)
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\device.ps1"

function Stop-Install([string]$Why) {
    Write-Error $Why -ErrorAction Continue
    exit 1
}

# Someone else's rc.local is never touched.
if ((Get-RcLocalState) -eq 'foreign') {
    Stop-Install 'Es gibt schon ein eigenes rc.local – bitte Claude fragen'
}

try { Send-Reloaded -Config $Config -Force:$Force }
catch { Stop-Install $_.Exception.Message }

# The boot counter goes first: install is the owner's way out of a boot loop, so a count left from one
# must not stop it. The other checks (slot or kernel on trial) are asked of the new binary.
$out = Invoke-DeviceUtf8 'rm -f /data/techo-reloaded/boots; /data/techo-reloaded/reloaded.new -preflight; echo rc=$?'
$rc = ($out | Where-Object { $_ -like 'rc=*' } | Select-Object -Last 1)
if ($rc -ne 'rc=0') {
    $why = ($out | Where-Object { $_ -notlike 'rc=*' }) -join ' '
    Invoke-Device $DropNewCmd
    Stop-Install "reloaded darf jetzt nicht starten: $why"
}

# After a reboot only the supervisor can start SSH (TECHO5's daemon, which does it otherwise, no longer
# runs), and it does so only as TECHO5 would: with TECHO5's SSH switch on, a key and an encrypted link
# (P5-R26). Without that every tool here would be shut out after the next reboot, so install stops
# before anything is changed.
$out = Invoke-DeviceUtf8 '/data/techo-reloaded/reloaded.new -ssh-check; echo rc=$?'
$rc = ($out | Where-Object { $_ -like 'rc=*' } | Select-Object -Last 1)
if ($rc -ne 'rc=0') {
    $why = ($out | Where-Object { $_ -notlike 'rc=*' }) -join ' '
    Invoke-Device $DropNewCmd
    Stop-Install "Nach einem Neustart gäbe es kein SSH: $why"
}

# rc.local is tools/rc.local (LF line ends whatever the checkout did), 0755, the marker on line 2.
$rcLocalText = (Get-Content -LiteralPath (Join-Path $PSScriptRoot 'rc.local') -Raw).Replace("`r`n", "`n")
if (($rcLocalText -split "`n")[1] -ne $RcMarker) { Invoke-Device $DropNewCmd; Stop-Install 'tools/rc.local hat die Kennzeile nicht in Zeile 2' }
$tmp = [System.IO.Path]::GetTempFileName()
try {
    [System.IO.File]::WriteAllText($tmp, $rcLocalText, (New-Object System.Text.UTF8Encoding $false))
    Copy-ToDevice $tmp '/data/techo5-linux/rc.local.new'
}
finally { Remove-Item -LiteralPath $tmp -Force }
# Checked again right before the rename: an rc.local put there meanwhile is not overwritten.
if ((Get-RcLocalState) -eq 'foreign') {
    Invoke-Device ('rm -f /data/techo5-linux/rc.local.new; ' + $DropNewCmd)
    Stop-Install 'Es gibt schon ein eigenes rc.local – bitte Claude fragen'
}
Invoke-Device ('chmod 755 /data/techo5-linux/rc.local.new; mv -f /data/techo5-linux/rc.local.new ' + $RcLocal + '; rm -f /data/techo-reloaded/boots /data/techo-reloaded/fallback')

# A supervisor from before is killed (SIGKILL keeps the hold), a reloaded without one stopped (a clean
# stop keeps the hold too), the new binary and configuration put in place (only now, after the
# preflight: P5-R24) and rc.local started as at boot: it makes the hold, and the supervisor stops
# TECHO5 if it runs and starts reloaded. Detached, so a dropped SSH connection cannot leave it half
# done (P5-R25).
Invoke-Device (Get-DetachedCmd ('pkill -9 -f ' + $SupervisorMatch + '; ' + $StopChildCmd + '; mv -f /data/techo-reloaded/reloaded.new /data/techo-reloaded/reloaded; ' + $SwapConfigCmd + '; ' + $StartRcLocalCmd))

# The old reloaded gets up to 10 s to stop and TECHO5 up to 15 s, then reloaded starts.
$ok = Wait-Swapped -Seconds 45
if ($ok) { Complete-ConfigPush }
if (-not $ok) {
    Write-Warning 'Aufpasser oder reloaded laufen nicht. Was passiert ist:'
    try { Invoke-DeviceUtf8 'tail -n 20 /data/techo-reloaded/supervise.log; cat /data/techo-reloaded/fallback 2>/dev/null; true' } catch { Write-Warning 'Log nicht lesbar' }
    Write-Warning 'TECHO5 übernimmt in dem Fall von selbst. Mehr: tools/logs.ps1 -Boot'
    exit 1
}
Write-Host 'reloaded ist installiert und läuft unter seinem Aufpasser; es startet bei jedem Einschalten.'
Write-Host 'Zurück zu TECHO5: tools/restore.ps1 (bis zum nächsten Neustart) oder tools/uninstall.ps1 (dauerhaft).'

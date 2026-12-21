<#
.SYNOPSIS
  Builds reloaded, copies it to the device and swaps it in for TECHO5 (reversible: tools/restore.ps1 or reboot).
.DESCRIPTION
  With -Config the device's configuration is overwritten. Before that the device file's SHA-256 is
  compared with local/config.pushed.sha256 (written by the last -Config deploy or tools/pull-config.ps1):
  if the configuration page changed the device file since, or that hash file is missing, the deploy stops,
  so no change is lost.
  Fetch it with tools/pull-config.ps1 first, or overwrite it on purpose with -Force.
  The new binary and configuration first wait as reloaded.new and config.json.new; they are put in place
  only after the new binary passed its preflight on the device (without the boot counter; without a
  supervisor -Force skips it), together, in one remote command. local/config.pushed.sha256 is written
  only once the pushed configuration is in place.

  When reloaded is installed (tools/install.ps1) and its boot supervisor runs, only the binary is
  replaced and reloaded itself stopped; the supervisor starts the new one at once. -Supervisor also
  restarts the supervisor (needed when the supervisor's own code changed).
.EXAMPLE
  ./tools/deploy.ps1 -Config local/config.json
#>
param([string]$Config, [switch]$Force, [switch]$Supervisor)
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\device.ps1"

try { Send-Reloaded -Config $Config -Force:$Force }
catch { Write-Error $_.Exception.Message -ErrorAction Continue; exit 1 }

# The new binary must run its preflight before it (and the pushed configuration) goes in place: one
# that cannot even run it, or a slot or kernel on trial, means nothing is replaced. The boot counter
# is left out (-ignore-boots): a deploy is not a boot.
function Assert-NewPreflight {
    $out = Invoke-DeviceUtf8 '/data/techo-reloaded/reloaded.new -preflight -ignore-boots; echo rc=$?'
    if (($out | Where-Object { $_ -like 'rc=*' } | Select-Object -Last 1) -eq 'rc=0') { return }
    Invoke-Device $DropNewCmd
    Write-Error ('the new reloaded failed its preflight on the device, nothing replaced: ' + (($out | Where-Object { $_ -notlike 'rc=*' }) -join ' ')) -ErrorAction Continue
    exit 1
}

if (Test-Supervisor) {
    # The supervisor starts whatever is in place, so the preflight always runs here.
    Assert-NewPreflight
    if ($Supervisor) {
        # SIGKILL to the supervisor keeps the hold (only its own end removes it), so TECHO5 does not
        # start in between; the reloaded under it keeps the hold on its stop too. The boot counter is
        # cleared: this start is not a boot. Detached, so a dropped SSH connection cannot leave it
        # half done (no supervisor and the hold kept, P5-R25).
        Invoke-Device (Get-DetachedCmd ('pkill -9 -f ' + $SupervisorMatch + '; ' + $StopChildCmd + '; mv -f /data/techo-reloaded/reloaded.new /data/techo-reloaded/reloaded; ' + $SwapConfigCmd + '; rm -f /data/techo-reloaded/boots; ' + $StartRcLocalCmd))
    }
    else {
        # The renames leave the running reloaded its old files (its store refuses to overwrite the new
        # configuration, P5-R24); stopping it makes the supervisor start the new one with the new one.
        Invoke-Device ('mv -f /data/techo-reloaded/reloaded.new /data/techo-reloaded/reloaded; ' + $SwapConfigCmd + '; ' + $StopChildCmd)
    }
    if (Wait-Swapped) {
        Complete-ConfigPush
        Write-Host 'reloaded is running under its boot supervisor (tools/restore.ps1 until the next reboot, tools/uninstall.ps1 for good)'
        exit 0
    }
    Write-Warning 'reloaded or its supervisor is not running 30 s after the deploy; see tools/logs.ps1 -Boot (after a crash series TECHO5 takes over by itself)'
    exit 1
}
# Without the supervisor the preflight runs too, unless -Force (the owner's deliberate override).
if (-not $Force) { Assert-NewPreflight }
if ($Supervisor) { Write-Warning '-Supervisor: no supervisor running; deploying without one' }
if ((Get-RcLocalState) -eq 'ours') {
    Write-Warning ('reloaded is installed, but its boot supervisor is not running (handed back to TECHO5? tools/logs.ps1 -Boot). ' +
        'reloaded now runs without it until the next reboot; tools/install.ps1 puts it back under the supervisor.')
}

# From the hold on, any failure must put TECHO5 back. Restore is guarded so its own failure still exits 1.
function Restore-AfterFailure {
    try { & "$PSScriptRoot\restore.ps1" }
    catch { Write-Warning "restore failed: $($_.Exception.Message); reboot the device to get TECHO5 back" }
    try { Invoke-Device 'tail -n 20 /data/techo-reloaded/reloaded.log' } catch { Write-Warning 'log tail unavailable' }
}

# Stop the old daemon first (waiting up to 10 s for it to be gone, then killing it: with music playing its teardown stops
# ffmpeg, which takes a second or two) so the binary and the audio devices are free, then swap in the hold, stop techo5 and start ours
# in one remote command (keeps the hardware watchdog gap short). Single quotes only: ssh.exe re-splits.
# BusyBox pkill/pgrep -x do not match here, so match the command line with an anchored pattern (the
# anchor keeps the remote shell's own command line out of the match). If techo5 outlives the 15 s wait
# ours is not started (two watchdog feeders), the command exits 3 and we restore.
try {
    Invoke-Device ('pkill -f ^/data/techo-reloaded/reloaded; n=0; while pgrep -f ^/data/techo-reloaded/reloaded >/dev/null && [ $n -lt 10 ]; do sleep 1; n=$((n+1)); done; if pgrep -f ^/data/techo-reloaded/reloaded >/dev/null; then pkill -9 -f ^/data/techo-reloaded/reloaded; sleep 1; fi; mv -f /data/techo-reloaded/reloaded.new /data/techo-reloaded/reloaded; chmod 700 /data/techo-reloaded/reloaded; ' + $SwapConfigCmd + '; mkdir -p /run/techo5; : > /run/techo5/hold; pkill -f ^/usr/local/bin/techo5.run; n=0; while pgrep -f ^/usr/local/bin/techo5.run >/dev/null && [ $n -lt 15 ]; do sleep 1; n=$((n+1)); done; if pgrep -f ^/usr/local/bin/techo5.run >/dev/null; then exit 3; fi; nohup /data/techo-reloaded/reloaded >> /data/techo-reloaded/reloaded.log 2>&1 < /dev/null &')
    Start-Sleep -Seconds 3
    Invoke-Device 'pgrep -f ^/data/techo-reloaded/reloaded' | Out-Null
}
catch {
    Write-Warning "deploy failed ($($_.Exception.Message)); restoring TECHO5"
    Restore-AfterFailure
    exit 1
}
Complete-ConfigPush
Write-Host 'reloaded is running; techo5 is held back (tools/restore.ps1 to undo)'

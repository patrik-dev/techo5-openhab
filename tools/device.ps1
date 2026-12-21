# Shared helpers for talking to the Echo Show over SSH. Dot-source this file:
#   . "$PSScriptRoot\device.ps1"
# The device address and key path come from local/device.json (not in the repo).

$script:RepoRoot = Split-Path -Parent $PSScriptRoot
$script:DeviceConfigPath = Join-Path $script:RepoRoot 'local\device.json'

function Get-DeviceConfig {
    if (-not (Test-Path -LiteralPath $script:DeviceConfigPath)) {
        throw "local/device.json missing: expected {`"host`":`"<ip>`",`"key`":`"key/<name>.key`"}"
    }
    $cfg = Get-Content -LiteralPath $script:DeviceConfigPath -Raw | ConvertFrom-Json
    if (-not $cfg.host -or -not $cfg.key) { throw 'local/device.json needs "host" and "key"' }
    $key = $cfg.key
    if (-not [System.IO.Path]::IsPathRooted($key)) { $key = Join-Path $script:RepoRoot $key }
    [pscustomobject]@{ Host = $cfg.host; Key = $key }
}

function Get-DeviceSshArgs {
    param($Cfg)
    @('-i', $Cfg.Key, '-o', 'StrictHostKeyChecking=accept-new', '-o', 'BatchMode=yes', '-o', 'ConnectTimeout=8')
}

function Invoke-Device {
    param([Parameter(Mandatory)][string]$Command)
    $cfg = Get-DeviceConfig
    $sshArgs = Get-DeviceSshArgs $cfg
    & ssh.exe @sshArgs "root@$($cfg.Host)" $Command
    if ($LASTEXITCODE -ne 0) {
        throw "ssh command failed with exit code $LASTEXITCODE"
    }
}

function Copy-ToDevice {
    param(
        [Parameter(Mandatory)][string]$LocalPath,
        [Parameter(Mandatory)][string]$RemotePath
    )
    $cfg = Get-DeviceConfig
    $sshArgs = Get-DeviceSshArgs $cfg
    & scp.exe -O @sshArgs $LocalPath "root@$($cfg.Host):$RemotePath"
    if ($LASTEXITCODE -ne 0) {
        throw "scp failed with exit code $LASTEXITCODE"
    }
}

# --- reloaded on the device -------------------------------------------------------------------------
# Remote commands use single quotes only: ssh.exe re-splits its arguments, so double quotes do not
# arrive. Processes are matched by command line with an anchored pattern (BusyBox pgrep/pkill -x do
# not match here), and the anchor keeps the remote shell's own command line out of the match.

# The boot supervisor (rc.local execs it) and the reloaded it or deploy.ps1 starts.
$script:SupervisorMatch = '''^/data/techo-reloaded/reloaded -supervise'''
$script:ChildMatch = '''^/data/techo-reloaded/reloaded$'''
$script:RcLocal = '/data/techo5-linux/rc.local'
# Line 2 of an rc.local that tools/install.ps1 wrote; only such an rc.local is replaced or removed.
$script:RcMarker = '# techo-reloaded (tools/install.ps1)'

# Stops the running reloaded by its PID (SIGTERM, up to 10 s, then SIGKILL). Under the supervisor the
# hold stays (the supervisor or the next start owns it); a reloaded started by deploy.ps1 keeps it on a
# clean stop too. By PID, as the supervisor may already have started the next one.
$script:StopChildCmd = 'for p in $(pgrep -f ' + $script:ChildMatch + '); do kill $p; n=0; while kill -0 $p 2>/dev/null && [ $n -lt 10 ]; do sleep 1; n=$((n+1)); done; if kill -0 $p 2>/dev/null; then kill -9 $p; fi; done; true'

# Stops the supervisor (it stops reloaded and removes the hold itself; up to 20 s, then it is
# killed), then any reloaded left, and removes the hold: init starts TECHO5 again.
$script:StopAllCmd = 'pkill -f ' + $script:SupervisorMatch + '; n=0; while pgrep -f ' + $script:SupervisorMatch + ' >/dev/null && [ $n -lt 20 ]; do sleep 1; n=$((n+1)); done; pkill -9 -f ' + $script:SupervisorMatch + '; ' +
    'pkill -f ^/data/techo-reloaded/reloaded; n=0; while pgrep -f ^/data/techo-reloaded/reloaded >/dev/null && [ $n -lt 10 ]; do sleep 1; n=$((n+1)); done; if pgrep -f ^/data/techo-reloaded/reloaded >/dev/null; then pkill -9 -f ^/data/techo-reloaded/reloaded; sleep 1; fi; rm -f /run/techo5/hold; true'

# Starts rc.local as boot.sh does, detached from the SSH session.
$script:StartRcLocalCmd = 'setsid nohup ' + $script:RcLocal + ' >/dev/null 2>&1 </dev/null &'

# The configuration Send-Reloaded pushed waits as config.json.new; this puts it in place. It runs in the
# same remote command as the binary swap, after the preflight passed (P5-R24).
$script:DeviceConfig = '/data/misc/techo-reloaded/config.json'
$script:SwapConfigCmd = 'if [ -f ' + $script:DeviceConfig + '.new ]; then mv -f ' + $script:DeviceConfig + '.new ' + $script:DeviceConfig + '; fi'
# Removes what Send-Reloaded copied, when it is not swapped in.
$script:DropNewCmd = 'rm -f /data/techo-reloaded/reloaded.new ' + $script:DeviceConfig + '.new'

# Wraps a remote command so that it runs to its end detached from the SSH session: a dropped
# connection must not stop it between stopping the old reloaded and starting the new one (P5-R25).
# Single quotes inside are escaped for the sh -c around it.
function Get-DetachedCmd {
    param([Parameter(Mandatory)][string]$Command)
    'setsid nohup sh -c ''' + $Command.Replace("'", "'\''") + ''' >/dev/null 2>&1 </dev/null &'
}

# Waits (up to $Seconds) for a detached swap to be done: reloaded.new and config.json.new gone (the
# old reloaded is stopped before they are moved) and the supervisor and the reloaded under it running.
function Wait-Swapped {
    param([int]$Seconds = 30)
    $cmd = 'if [ -e /data/techo-reloaded/reloaded.new ] || [ -e ' + $script:DeviceConfig + '.new ]; then echo wait; ' +
        'elif pgrep -f ' + $script:SupervisorMatch + ' >/dev/null && pgrep -f ' + $script:ChildMatch + ' >/dev/null; then echo yes; else echo no; fi'
    for ($i = 0; $i -lt $Seconds; $i += 3) {
        Start-Sleep -Seconds 3
        if ((Invoke-Device $cmd | Out-String).Trim() -eq 'yes') { return $true }
    }
    $false
}

# After a successful deploy or install: if Send-Reloaded pushed a configuration and the device file now
# is that one, its hash goes to local/config.pushed.sha256 (the next -Config deploy compares with it).
# Only the hash is read from the device.
function Complete-ConfigPush {
    if (-not $script:PushedConfigHash) { return }
    $pushedHash = Join-Path $script:RepoRoot 'local\config.pushed.sha256'
    $remote = (Invoke-Device ('if [ -f ' + $script:DeviceConfig + ' ]; then sha256sum ' + $script:DeviceConfig + '; fi') | Out-String).Trim()
    $remoteHash = if ($remote) { ($remote -split '\s+')[0].ToLowerInvariant() } else { '' }
    if ($remoteHash -eq $script:PushedConfigHash) {
        $script:PushedConfigHash | Set-Content -LiteralPath $pushedHash -Encoding ascii
    }
    else {
        Write-Warning 'the configuration on the device is not the one just pushed; local/config.pushed.sha256 left as it was'
    }
}

# Runs a remote command whose output is UTF-8 (German text from the device) and returns its lines.
function Invoke-DeviceUtf8 {
    param([Parameter(Mandatory)][string]$Command)
    $prev = [Console]::OutputEncoding
    [Console]::OutputEncoding = [System.Text.Encoding]::UTF8
    try { @(Invoke-Device $Command) } finally { [Console]::OutputEncoding = $prev }
}

# Whether the boot supervisor runs.
function Test-Supervisor {
    $r = (Invoke-Device ('if pgrep -f ' + $script:SupervisorMatch + ' >/dev/null; then echo yes; else echo no; fi') | Out-String).Trim()
    $r -eq 'yes'
}

# Whether the reloaded under it (or started by deploy.ps1) runs.
function Test-Child {
    $r = (Invoke-Device ('if pgrep -f ' + $script:ChildMatch + ' >/dev/null; then echo yes; else echo no; fi') | Out-String).Trim()
    $r -eq 'yes'
}

# none (no rc.local), ours (written by install.ps1) or foreign (someone else's: never touched).
function Get-RcLocalState {
    $cmd = 'if [ ! -e ' + $script:RcLocal + ' ]; then echo none; elif sed -n 2p ' + $script:RcLocal + ' | grep -qxF ''' + $script:RcMarker + '''; then echo ours; else echo foreign; fi'
    (Invoke-Device $cmd | Out-String).Trim()
}

# Builds reloaded and copies it to /data/techo-reloaded/reloaded.new (mode 700); with -Config also the
# configuration to config.json.new, unless the device's was changed since the last push (then it
# throws; -Force overwrites). Nothing is put in place here: the caller swaps both in ($SwapConfigCmd)
# after the preflight or removes them ($DropNewCmd), and on success calls Complete-ConfigPush.
# Used by deploy.ps1 and install.ps1.
function Send-Reloaded {
    param([string]$Config, [switch]$Force)
    $deviceConfig = $script:DeviceConfig
    $script:PushedConfigHash = $null
    $pushedHash = Join-Path $script:RepoRoot 'local\config.pushed.sha256'
    $cfgPath = $null
    if ($Config) {
        $cfgPath = if ([System.IO.Path]::IsPathRooted($Config)) { $Config } else { Join-Path $script:RepoRoot $Config }
        if (-not (Test-Path -LiteralPath $cfgPath)) { throw "config file not found: $Config" }
        # Only the hash is read from the device, never the content.
        $remote = (Invoke-Device "if [ -f $deviceConfig ]; then sha256sum $deviceConfig; fi" | Out-String).Trim()
        $remoteHash = if ($remote) { ($remote -split '\s+')[0].ToLowerInvariant() } else { '' }
        if ($remoteHash -and -not $Force) {
            if (Test-Path -LiteralPath $pushedHash) {
                $known = (Get-Content -LiteralPath $pushedHash -Raw).Trim().ToLowerInvariant()
                if ($known -ne $remoteHash) {
                    throw ('The configuration on the device was changed since the last deploy (configuration page?). ' +
                        'Fetch it first with tools/pull-config.ps1 (it then lands in local/config.json), ' +
                        'or overwrite it on purpose with -Force.')
                }
            }
            else {
                # The configuration page can change the device file: without the hash of the last
                # push nothing tells whether it did, so the deploy stops (fail closed).
                throw ('local/config.pushed.sha256 is missing, so it cannot be told whether the configuration page ' +
                    'changed the device configuration. Fetch it first with tools/pull-config.ps1, ' +
                    'or overwrite it on purpose with -Force.')
            }
        }
    }

    & (Join-Path $script:RepoRoot 'tools\build.ps1')
    $bin = Join-Path $script:RepoRoot 'bin\reloaded-arm'

    # The directory is 700 and the config waits as config.json.new (mode 600); it is swapped in by the
    # caller only after the preflight, in the same remote command as the binary (P5-R24). One left from
    # an earlier failed deploy is removed first: only the one pushed now is ever swapped in.
    Invoke-Device ('mkdir -p /data/techo-reloaded /data/misc/techo-reloaded; chmod 700 /data/misc/techo-reloaded; rm -f ' + $deviceConfig + '.new')
    Copy-ToDevice $bin '/data/techo-reloaded/reloaded.new'
    Invoke-Device 'chmod 700 /data/techo-reloaded/reloaded.new'
    if ($cfgPath) {
        Copy-ToDevice $cfgPath ($deviceConfig + '.new')
        Invoke-Device ('chmod 600 ' + $deviceConfig + '.new')
        # Written to local/config.pushed.sha256 by Complete-ConfigPush once it is in place.
        $script:PushedConfigHash = (Get-FileHash -LiteralPath $cfgPath -Algorithm SHA256).Hash.ToLowerInvariant()
    }
}

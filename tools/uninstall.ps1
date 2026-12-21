<#
.SYNOPSIS
  Nimmt die dauerhafte Installation zurück: TECHO5 läuft wieder, auch nach jedem Neustart.
.DESCRIPTION
  Löscht /data/techo5-linux/rc.local, aber nur, wenn tools/install.ps1 es geschrieben hat, und beendet
  den Aufpasser (er beendet reloaded und gibt TECHO5 frei). reloaded, Konfiguration und Protokolle
  bleiben auf dem Gerät; tools/install.ps1 installiert wieder.
#>
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\device.ps1"

switch (Get-RcLocalState) {
    'ours' {
        Invoke-Device ('rm -f ' + $RcLocal)
        Write-Host 'rc.local gelöscht: reloaded startet nicht mehr beim Einschalten.'
    }
    'foreign' {
        Write-Warning 'Das rc.local stammt nicht von install.ps1 und bleibt, wie es ist – bitte Claude fragen.'
    }
    default { Write-Host 'Kein rc.local auf dem Gerät.' }
}
Invoke-Device $StopAllCmd
Write-Host 'TECHO5 startet in wenigen Sekunden wieder – auch nach jedem Neustart. Die Daten von reloaded bleiben.'

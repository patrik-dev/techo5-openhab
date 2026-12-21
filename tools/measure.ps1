<#
.SYNOPSIS
  Fetches turns.jsonl from the Echo Show and writes a CSV to tick off, plus a
  summary of the response time.

.DESCRIPTION
  -Since   only rows from this time on (e.g. "2026-12-20 18:00"; local time)
  -Until   only rows up to this time (e.g. "2026-12-20 18:30"); with -Since it
           selects one round
  -File    read this local turns.jsonl instead of fetching it from the device
  -Out     CSV path (default: local\messung-<date>.csv)

  "Ende Sprechen -> Antwortbeginn" = ThinkMs + SpeakMs of a record: ThinkMs is
  the time from the end of speech to the end of thinking (the model has what it
  needs, tools done), SpeakMs from there to the first audio of the answer. Only
  rows that were answered (Outcome ok or asked_back) count in the summary.
  Outcome "interrupted" (a new wake word cut the turn off) and "silence"
  (nothing said) are listed apart and are no failures; failures are quota,
  offline, openhab_down and error.
  The CSV is UTF-8 with BOM (Excel shows umlauts), separator ";" (German Excel),
  with an empty column "OK?" for the owner.
#>
param(
    [datetime]$Since = [datetime]::MinValue,
    [datetime]$Until = [datetime]::MaxValue,
    [string]$File,
    [string]$Out
)
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot\device.ps1"
$remote = '/data/misc/techo-reloaded/turns.jsonl'

if ($File) {
    $lines = Get-Content -LiteralPath $File -Encoding UTF8
} else {
    $prev = [Console]::OutputEncoding
    [Console]::OutputEncoding = [System.Text.Encoding]::UTF8
    try { $lines = @(Invoke-Device "cat $remote") } finally { [Console]::OutputEncoding = $prev }
}

$rows = foreach ($l in $lines) {
    if ([string]::IsNullOrWhiteSpace($l)) { continue }
    try { $r = $l | ConvertFrom-Json } catch { Write-Warning "skipping unreadable line"; continue }
    $at = [datetimeoffset]::Parse($r.At, [System.Globalization.CultureInfo]::InvariantCulture).LocalDateTime
    if ($at -lt $Since -or $at -gt $Until) { continue }
    $think = [int]$r.ThinkMs; $speak = [int]$r.SpeakMs
    $answered = $r.Outcome -in @('ok', 'asked_back')
    [pscustomobject]@{
        'Zeit'                          = $at.ToString('yyyy-MM-dd HH:mm:ss')
        'Gehoert'                       = [string]$r.Heard
        'Aufrufe'                       = (@($r.Calls) -join ' | ')
        'Antwort'                       = [string]$r.Answer
        'Ergebnis'                      = [string]$r.Outcome
        'Weckwort-Wert'                 = $r.WakeScore
        'Zuhoeren ms'                   = [int]$r.ListenMs
        'Denken ms'                     = $think
        'Sprechen ms'                   = $speak
        'Ende Sprechen bis Antwort ms'  = $(if ($answered) { $think + $speak } else { '' })
        'OK?'                           = ''
    }
}
$rows = @($rows)

if (-not $Out) {
    $dir = Join-Path $script:RepoRoot 'local'
    if (-not (Test-Path -LiteralPath $dir)) { New-Item -ItemType Directory -Path $dir | Out-Null }
    $Out = Join-Path $dir ("messung-{0}.csv" -f (Get-Date -Format 'yyyy-MM-dd'))
}
# UTF-8 with BOM for Excel; ConvertTo-Csv quotes every field.
$csv = ($rows | ConvertTo-Csv -NoTypeInformation -Delimiter ';') -join "`r`n"
[System.IO.File]::WriteAllText($Out, $csv + "`r`n", (New-Object System.Text.UTF8Encoding($true)))
Write-Host ("{0} Zeilen -> {1}" -f $rows.Count, $Out)

$ms = @($rows | Where-Object { $_.'Ende Sprechen bis Antwort ms' -ne '' } | ForEach-Object { [int]$_.'Ende Sprechen bis Antwort ms' } | Sort-Object)
if ($ms.Count -eq 0) {
    Write-Host 'Keine beantworteten Zeilen im gewaehlten Zeitraum.'
    return
}
function Get-Rank([int[]]$sorted, [double]$p) { $sorted[[math]::Max(0, [math]::Ceiling($p * $sorted.Count) - 1)] }
$median = Get-Rank $ms 0.5
$p90 = Get-Rank $ms 0.9
Write-Host ("Ende Sprechen -> Antwortbeginn ({0} beantwortete Zeilen): Median {1} ms, 90-%-Wert {2} ms, schnellster {3} ms, langsamster {4} ms" -f $ms.Count, $median, $p90, $ms[0], $ms[-1])
$byOutcome = $rows | Group-Object Ergebnis | ForEach-Object { "{0}: {1}" -f $_.Name, $_.Count }
Write-Host ("Ergebnisse: " + ($byOutcome -join ', '))
$failures = @($rows | Where-Object { $_.Ergebnis -in @('quota', 'offline', 'openhab_down', 'error') }).Count
$interrupted = @($rows | Where-Object { $_.Ergebnis -eq 'interrupted' }).Count
$silence = @($rows | Where-Object { $_.Ergebnis -eq 'silence' }).Count
Write-Host ("Fehlschlaege: {0}; unterbrochen (kein Fehler): {1}; nichts gesagt: {2}" -f $failures, $interrupted, $silence)

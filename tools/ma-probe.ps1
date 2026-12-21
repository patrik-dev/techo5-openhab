<#
.SYNOPSIS
  Probe of the Music Assistant HTTP API (plan 6, task 6). Never prints a value, an address or a token.
.DESCRIPTION
  -Import              copies musicassistant-ip / musicassistant-secret from key/.env into local/config.json
                       (music_assistant.url / .token) through the config package (echod/cmd/reloaded/maimport);
                       prints ok or what is missing.
  -Command <name>      POST <url>/api {"message_id","command","args"} with the bearer token; the answer goes to
                       local/ma-spike/<Out>.json; prints HTTP status, run time and the structure (field names,
                       types, counts) only. -NoAuth / -BadToken send no / a wrong token.
  (no -Command)        GET <url>/api-docs (or <url>/api-docs/<Docs>, e.g. commands, schemas) to
                       local/ma-spike/api-docs[-<Docs>].html; prints the size only.
  -SelfTest            prints the structure of a built-in sample, no values.
.EXAMPLE
  ./tools/ma-probe.ps1 -Command players/all -Out players
#>
[CmdletBinding()]
param(
    [switch]$Import,
    [switch]$SelfTest,
    [string]$Command,
    [string]$ArgsJson = '{}',
    [string]$Out,
    [switch]$NoAuth,
    [switch]$BadToken,
    [string]$Docs,
    [int]$TimeoutSec = 30
)
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$spike = Join-Path $repo 'local\ma-spike'

# Structure of a parsed JSON value: names, types, counts, never values. An array shows the union of
# the field names of its first elements; depth is limited.
function Get-Structure($v, [int]$depth = 0, [string]$indent = '') {
    if ($null -eq $v) { return 'null' }
    if ($v -is [System.Collections.IDictionary]) { $v = [pscustomobject]$v }
    if ($v -is [string]) { return 'string' }
    if ($v -is [bool]) { return 'bool' }
    if ($v -is [int] -or $v -is [long] -or $v -is [double] -or $v -is [decimal]) { return 'number' }
    if ($v -is [System.Array]) {
        if ($v.Count -eq 0) { return 'array[0]' }
        $first = $v[0]
        if ($depth -ge 7) { return "array[$($v.Count)]" }
        return "array[$($v.Count)] of " + (Get-Structure $first ($depth + 1) $indent)
    }
    $props = @($v.PSObject.Properties)
    if ($depth -ge 7) { return "object{$($props.Count) fields}" }
    $lines = foreach ($p in $props) { "$indent  $($p.Name): " + (Get-Structure $p.Value ($depth + 1) "$indent  ") }
    return "object{`n" + ($lines -join "`n") + "`n$indent}"
}

if ($SelfTest) {
    $sample = '{"message_id":"x","result":{"items":[{"name":"secret-looking","uri":"spotify://track/1","n":3,"ok":true,"artists":[{"name":"someone"}]}],"empty":[],"nothing":null}}'
    $out = Get-Structure ($sample | ConvertFrom-Json)
    foreach ($leak in 'secret-looking', 'someone', 'spotify://', '"x"') {
        if ($out.Contains($leak)) { throw "self-test: a value leaked ($leak)" }
    }
    foreach ($want in 'items: array[1] of object', 'name: string', 'n: number', 'ok: bool', 'empty: array[0]', 'nothing: null') {
        if (-not $out.Contains($want)) { throw "self-test: missing '$want'" }
    }
    Write-Output $out
    Write-Output 'self-test ok'
    return
}

if ($Import) {
    $go = (Get-Command go -ErrorAction SilentlyContinue).Source
    if (-not $go) { $go = 'C:\Program Files\Go\bin\go.exe' }
    Push-Location (Join-Path $repo 'echod')
    try {
        & $go run ./cmd/reloaded/maimport -env (Join-Path $repo 'key\.env') -config (Join-Path $repo 'local\config.json')
        if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
    } finally { Pop-Location }
    return
}

# Address and token into variables from local/config.json; never printed.
$cfg = Get-Content -Raw -LiteralPath (Join-Path $repo 'local\config.json') | ConvertFrom-Json
$base = [string]$cfg.music_assistant.url
$token = [string]$cfg.music_assistant.token
if (-not $base -or -not $token) { throw 'fehlt: music_assistant.url|token in local/config.json (run -Import)' }
$base = $base.TrimEnd('/')
New-Item -ItemType Directory -Force -Path $spike | Out-Null
$headers = @{}
if ($BadToken) { $headers['Authorization'] = 'Bearer ' + ('x' * 20) }
elseif (-not $NoAuth) { $headers['Authorization'] = "Bearer $token" }

function Invoke-Raw([string]$method, [string]$url, [string]$body) {
    $sw = [Diagnostics.Stopwatch]::StartNew()
    $status = 0; $content = ''
    try {
        $p = @{ Uri = $url; Method = $method; Headers = $headers; UseBasicParsing = $true; TimeoutSec = $TimeoutSec }
        if ($body) { $p.Body = [Text.Encoding]::UTF8.GetBytes($body); $p.ContentType = 'application/json' }
        $r = Invoke-WebRequest @p
        $status = [int]$r.StatusCode; $content = $r.Content
    } catch {
        # Windows PowerShell 5.1 throws WebException, pwsh 7 HttpResponseException / HttpRequestException;
        # the exception text can hold the address and port, so only the status code is ever used.
        $ex = $_.Exception
        $resp = $null
        if ($ex -is [System.Net.WebException]) { $resp = $ex.Response }
        elseif ($null -ne $ex.PSObject.Properties['Response']) { $resp = $ex.Response }
        if ($null -eq $resp) { throw 'Keine HTTP-Antwort vom Server (nicht erreichbar oder Zeitueberschreitung).' }
        $status = [int]$resp.StatusCode
        $content = ''
        try {
            if ($resp -is [System.Net.Http.HttpResponseMessage]) { $content = $resp.Content.ReadAsStringAsync().GetAwaiter().GetResult() }
            else { $content = (New-Object IO.StreamReader($resp.GetResponseStream())).ReadToEnd() }
        } catch { $content = '' }
    }
    $sw.Stop()
    [pscustomobject]@{ Status = $status; Content = $content; Ms = $sw.ElapsedMilliseconds }
}

if (-not $Command) {
    $path = '/api-docs'; $file = 'api-docs'
    if ($Docs) { $path += '/' + ($Docs -replace '[^A-Za-z0-9_.-]', ''); $file += '-' + ($Docs -replace '[^A-Za-z0-9_.-]', '') }
    $r = Invoke-Raw 'GET' "$base$path" ''
    Set-Content -LiteralPath (Join-Path $spike "$file.html") -Value $r.Content -Encoding UTF8
    Write-Output "HTTP $($r.Status), $($r.Ms) ms, $($r.Content.Length) chars"
    return
}

if (-not $Out) { $Out = ($Command -replace '[^A-Za-z0-9]+', '-').Trim('-') }
$cmdArgs = $ArgsJson | ConvertFrom-Json
$msg = [ordered]@{ message_id = [guid]::NewGuid().ToString(); command = $Command; args = $cmdArgs } | ConvertTo-Json -Depth 20 -Compress
$r = Invoke-Raw 'POST' "$base/api" $msg
Set-Content -LiteralPath (Join-Path $spike "$Out.json") -Value $r.Content -Encoding UTF8
Write-Output "HTTP $($r.Status), $($r.Ms) ms, $($r.Content.Length) chars"
try { Write-Output (Get-Structure ($r.Content | ConvertFrom-Json)) } catch { Write-Output '(not JSON)' }

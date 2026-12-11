# SPDX-License-Identifier: Apache-2.0
<#
.SYNOPSIS
  Démonstration de bout en bout de l'API NetTools (Windows PowerShell 5.1 et PowerShell 7).
.DESCRIPTION
  Variables d'environnement : NETTOOLS_URL (défaut http://127.0.0.1:8742) et
  NETTOOLS_API_KEY (jamais affichée). Sans -Apply, rien n'est modifié sur les équipements.
.EXAMPLE
  $env:NETTOOLS_API_KEY = "ntk_..."; .\nettools-demo.ps1 -SetupLab
.EXAMPLE
  .\nettools-demo.ps1 -Group "Lab simulé" -Apply
#>
param(
    [switch]$SetupLab,          # enregistre les commutateurs simulés de tools/simswitch
    [string]$Group = "Lab simulé",
    [switch]$Apply              # exécute réellement le playbook après la simulation
)
$ErrorActionPreference = "Stop"
$Base = if ($env:NETTOOLS_URL) { $env:NETTOOLS_URL.TrimEnd("/") } else { "http://127.0.0.1:8742" }
$Key = $env:NETTOOLS_API_KEY
if (-not $Key) { throw "NETTOOLS_API_KEY n'est pas défini" }

function Invoke-NetTools {
    param([string]$Method, [string]$Path, $Body = $null, [hashtable]$Headers = @{}, [int[]]$Expect = @(200, 201, 202))
    $req = [System.Net.HttpWebRequest]::Create("$Base$Path")
    $req.Method = $Method
    $req.Timeout = 300000
    $req.ReadWriteTimeout = 300000
    $req.Headers.Add("Authorization", "Bearer $Key")
    foreach ($h in $Headers.Keys) { $req.Headers.Add($h, $Headers[$h]) }
    if ($null -ne $Body) {
        $bytes = [Text.Encoding]::UTF8.GetBytes(($Body | ConvertTo-Json -Depth 10 -Compress))
        $req.ContentType = "application/json"
        $req.ContentLength = $bytes.Length
        $s = $req.GetRequestStream(); $s.Write($bytes, 0, $bytes.Length); $s.Close()
    }
    try { $resp = $req.GetResponse() } catch [System.Net.WebException] {
        if (-not $_.Exception.Response) { throw }
        $resp = $_.Exception.Response
    }
    $status = [int]$resp.StatusCode
    $reader = New-Object IO.StreamReader($resp.GetResponseStream(), [Text.Encoding]::UTF8)
    $raw = $reader.ReadToEnd(); $reader.Close(); $resp.Close()
    $doc = if ($raw) { $raw | ConvertFrom-Json } else { $null }
    if ($Expect -notcontains $status) {
        throw "$Method $Path -> $status $($doc.error.code): $($doc.error.message)"
    }
    [pscustomobject]@{ Status = $status; Doc = $doc }
}

function Watch-Job([string]$JobId) {
    # Flux SSE : lignes "event: ..." puis "data: {...}".
    $req = [System.Net.HttpWebRequest]::Create("$Base/api/v1/jobs/$JobId/events")
    $req.Headers.Add("Authorization", "Bearer $Key")
    $req.Timeout = 300000; $req.ReadWriteTimeout = 300000
    $reader = New-Object IO.StreamReader($req.GetResponse().GetResponseStream(), [Text.Encoding]::UTF8)
    $event = $null
    try {
        while ($null -ne ($line = $reader.ReadLine())) {
            if ($line.StartsWith("event: ")) { $event = $line.Substring(7) }
            elseif ($line.StartsWith("data: ") -and $event) {
                "    {0,-22} {1}" -f $event, $line.Substring(6, [Math]::Min(100, $line.Length - 6))
                if ($event -in @("job:succeeded", "job:failed", "job:cancelled")) { return }
            }
        }
    } finally { $reader.Close() }
}

function Find-Item($Items, [string]$Name) { @($Items | Where-Object { $_.name -eq $Name })[0] }

"1. Authentification"
$me = (Invoke-NetTools GET "/api/v1/me").Doc.data
"    clé « $($me.name) », scopes : $($me.scopes -join ', ')"

if ($SetupLab) {
    $cred = Find-Item (Invoke-NetTools GET "/api/v1/credentials").Doc.data "simswitch"
    if (-not $cred) { $cred = (Invoke-NetTools POST "/api/v1/credentials" @{ name = "simswitch"; username = "netops"; password = "Sim-Pass-1" }).Doc.data }
    $grp = Find-Item (Invoke-NetTools GET "/api/v1/groups").Doc.data $Group
    if (-not $grp) { $grp = (Invoke-NetTools POST "/api/v1/groups" @{ name = $Group }).Doc.data }
    foreach ($i in 1, 2) {
        $ip = "127.0.0.$i"
        if (-not (Invoke-NetTools GET "/api/v1/devices?ips=$ip").Doc.data) {
            $null = Invoke-NetTools POST "/api/v1/devices" @{ ip = $ip; hostname = "SIM-SW$i"; vendor = "cisco"; ssh_port = 2222; credential_id = $cred.id; group_id = $grp.id }
        }
    }
}

"2. Inventaire"
$devs = (Invoke-NetTools GET "/api/v1/devices?limit=50").Doc
"    $($devs.meta.pagination.total) équipement(s)"
$devs.data | Select-Object -First 10 | ForEach-Object { "    - {0,-12} {1,-15} {2}" -f $_.hostname, $_.ip, $_.vendor }

"3. Sélection du groupe"
$grp = Find-Item (Invoke-NetTools GET "/api/v1/groups").Doc.data $Group
if (-not $grp) { throw "groupe '$Group' introuvable (utilisez -SetupLab)" }
"    $($grp.name) ($($grp.id))"
$target = @{ group_id = $grp.id }

"4. Lancement d'une opération (commande en lecture seule)"
$job = (Invoke-NetTools POST "/api/v1/commands/run" @{ group_id = $grp.id; commands = @("show version") }).Doc.data
"    job $($job.id) : $($job.status)"

"5. Suivi de la progression (SSE)"
Watch-Job $job.id

"6. Résultats"
$job = (Invoke-NetTools GET "/api/v1/jobs/$($job.id)?wait_seconds=30").Doc.data
$job.result | ForEach-Object { "    $($_.ip): $(if ($_.error) { $_.error } else { 'OK' }) ($($_.duration_ms) ms)" }

"7. Sauvegarde des configurations"
$job = (Invoke-NetTools POST "/api/v1/backups/run?wait=120" $target).Doc.data
$job.result | ForEach-Object { "    $($_.config_type) $($_.status) $($_.file_size_bytes) octets (sauvegarde $($_.id.Substring(0, 8)))" }

"8. Simulation d'une modification (dry-run)"
$pb = Find-Item (Invoke-NetTools GET "/api/v1/playbooks").Doc.data "Demo NTP"
if (-not $pb) {
    $yaml = "name: Demo NTP`nsteps:`n  - name: conf`n    command: configure terminal`n  - name: ntp`n    command: ntp server 192.0.2.123`n  - name: end`n    command: end`n"
    $pb = (Invoke-NetTools POST "/api/v1/playbooks" @{ name = "Demo NTP"; content = $yaml }).Doc.data
}
$plan = (Invoke-NetTools POST "/api/v1/playbooks/$($pb.id)/run?dry_run=true" $target).Doc.data
"    dry_run=$($plan.dry_run), étapes : $(@($plan.preview.playbook.steps).Count), cibles : $(@($plan.preview.devices).Count)"

"9. Modification autorisée"
# Sans confirmation : 428 + jeton à usage unique lié à cette opération et ces cibles.
$r = Invoke-NetTools POST "/api/v1/playbooks/$($pb.id)/run?wait=120" $target -Expect 428
$token = $r.Doc.error.details.confirmation_token
"    sans confirmation -> $($r.Status) $($r.Doc.error.code)"
if ($Apply -and $token) {
    $job = (Invoke-NetTools POST "/api/v1/playbooks/$($pb.id)/run?wait=120" $target -Headers @{ "X-NetTools-Confirm" = $token; "Idempotency-Key" = "demo-ntp-$($grp.id)" }).Doc.data
    "    confirmé par jeton -> job $($job.id) : $($job.status)"
} elseif (-not $Apply) {
    "    (relancer avec -Apply pour confirmer avec le jeton)"
}

"10. Historique et audit"
(Invoke-NetTools GET "/api/v1/jobs?limit=5").Doc.data | ForEach-Object { "    job {0,-16} {1}" -f $_.operation, $_.status }
$audit = Invoke-NetTools GET "/api/v1/logs/audit?limit=5" -Expect 200, 403
@($audit.Doc.data) | Where-Object { $_ } | ForEach-Object { "    audit {0,-24} {1}" -f $_.action, $_.status }

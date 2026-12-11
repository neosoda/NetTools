# SPDX-License-Identifier: Apache-2.0
<#
.SYNOPSIS
  Test de bout en bout du service Windows NetTools (CI windows-latest, administrateur).
.DESCRIPTION
  Uniquement sur des commutateurs simulés (tools/simswitch) :
   1. données « bureau » créées sous le compte courant (DPAPI utilisateur), démo
      PowerShell 5.1 et 7 (docs/api/examples/nettools-demo.ps1) ;
   2. installation du service avec reprise de ces données (--import-from) :
      compte LocalService, démarrage automatique différé, actions de récupération,
      ACL du dossier de données ;
   3. identifiants re-chiffrés pour LocalService, sauvegardes SSH par le service ;
   4. garde-fous (second moteur, chemins de stockage, périmètre réseau) ;
   5. arrêt brutal du processus : redémarrage par le gestionnaire de services,
      identifiants et historique conservés ; arrêt et démarrage contrôlés.
#>
param(
    [Parameter(Mandatory)][string]$Exe,
    [Parameter(Mandatory)][string]$SimSwitch
)
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..\..')).Path
$work = Join-Path ([IO.Path]::GetTempPath()) 'nettools-e2e'
$desk = Join-Path $work 'desktop'
$svcDir = Join-Path $env:ProgramFiles 'NetTools-ci'
$svcData = Join-Path $env:ProgramData 'NetTools-ci'
$deskUrl = 'http://127.0.0.1:18750'
$svcUrl = 'http://127.0.0.1:18742'
Remove-Item -Recurse -Force $work -ErrorAction SilentlyContinue
New-Item -ItemType Directory -Force $work, $svcDir | Out-Null

function Step([string]$Text) { Write-Output "`n=== $Text" }
function Assert([bool]$Cond, [string]$Text) { if (-not $Cond) { throw "ÉCHEC : $Text" }; Write-Output "  ok : $Text" }
function Api([string]$Base, [string]$Key, [string]$Method, [string]$Path, $Body = $null) {
    $p = @{ Method = $Method; Uri = "$Base$Path"; Headers = @{ Authorization = "Bearer $Key" }; SkipHttpErrorCheck = $true; StatusCodeVariable = 'code' }
    if ($null -ne $Body) { $p.ContentType = 'application/json'; $p.Body = ($Body | ConvertTo-Json -Depth 10 -Compress) }
    $r = Invoke-RestMethod @p
    [pscustomobject]@{ Status = [int]$code; Doc = $r }
}
function Wait-Health([string]$Base, [string]$Mode, [int]$Seconds) {
    $deadline = (Get-Date).AddSeconds($Seconds)
    while ((Get-Date) -lt $deadline) {
        try { $h = Invoke-RestMethod "$Base/api/v1/health" -TimeoutSec 3; if ($h.status -eq 'ok' -and $h.mode -eq $Mode) { return $h } } catch { }
        Start-Sleep -Seconds 1
    }
    throw "le moteur ($Mode) ne répond pas sur $Base après $Seconds s"
}
function Get-Key([string]$Text) { ($Text -split "`r?`n" | Where-Object { $_ -match '^ntk_' } | Select-Object -First 1).Trim() }
function Backup-All([string]$Base, [string]$Key, [string]$What) {
    $r = Api $Base $Key POST '/api/v1/backups/run?wait=110' @{ group_id = $script:groupId }
    $ok = @($r.Doc.data.result | Where-Object { $_.status -eq 'success' }).Count
    Assert ($r.Doc.data.status -eq 'succeeded' -and $ok -eq 2) "$What : 2 sauvegardes SSH réussies (statut $($r.Doc.data.status))"
}
function Service-Pid { (Get-CimInstance Win32_Service -Filter "Name='NetTools'").ProcessId }

$sim = $null; $deskProc = $null; $installed = $false
try {
    Step 'Commutateurs simulés'
    $simOut = Join-Path $work 'simswitch.txt'
    $sim = Start-Process $SimSwitch -ArgumentList '--count', '2', '--port', '2222' -RedirectStandardOutput $simOut -PassThru -WindowStyle Hidden
    $deadline = (Get-Date).AddSeconds(20)
    while ((Get-Date) -lt $deadline -and -not (Select-String -Path $simOut -Pattern 'ready' -Quiet -ErrorAction SilentlyContinue)) { Start-Sleep -Milliseconds 300 }
    $switches = Select-String -Path $simOut -Pattern 'ssh://[^@]+@([\d.]+):(\d+)' | ForEach-Object { [pscustomobject]@{ IP = $_.Matches[0].Groups[1].Value; Port = [int]$_.Matches[0].Groups[2].Value } }
    Assert (@($switches).Count -eq 2) "2 commutateurs simulés ($((@($switches) | ForEach-Object { "$($_.IP):$($_.Port)" }) -join ', '))"

    Step 'Données « bureau » sous le compte courant'
    $deskKey = Get-Key (& $Exe --create-api-key 'CI bureau' --scopes admin --data-dir $desk 2>&1 | Out-String)
    Assert ($deskKey -like 'ntk_*') 'clé API créée en ligne de commande'
    $deskProc = Start-Process $Exe -ArgumentList '--headless', '--data-dir', $desk, '--port', '18750' -PassThru -WindowStyle Hidden
    $null = Wait-Health $deskUrl 'headless' 60
    $cred = (Api $deskUrl $deskKey POST '/api/v1/credentials' @{ name = 'simswitch'; username = 'netops'; password = 'Sim-Pass-1' }).Doc.data
    $script:groupId = (Api $deskUrl $deskKey POST '/api/v1/groups' @{ name = 'Lab simulé' }).Doc.data.id
    $i = 0
    foreach ($s in $switches) {
        $i++
        $r = Api $deskUrl $deskKey POST '/api/v1/devices' @{ ip = $s.IP; hostname = "SIM-SW$i"; vendor = 'cisco'; ssh_port = $s.Port; credential_id = $cred.id; group_id = $script:groupId }
        Assert ($r.Status -eq 200) "équipement SIM-SW$i enregistré"
    }
    Backup-All $deskUrl $deskKey 'moteur bureau (DPAPI du compte courant)'

    Step 'Script de démonstration : Windows PowerShell 5.1 puis PowerShell 7'
    $env:NETTOOLS_URL = $deskUrl; $env:NETTOOLS_API_KEY = $deskKey
    $demo = Join-Path $repo 'docs\api\examples\nettools-demo.ps1'
    $out51 = & powershell.exe -NoProfile -ExecutionPolicy Bypass -File $demo 2>&1 | Out-String
    Write-Output $out51
    Assert ($LASTEXITCODE -eq 0 -and $out51 -match 'sans confirmation -> 428 confirmation_required') "nettools-demo.ps1 sous PowerShell $((& powershell.exe -NoProfile -Command '$PSVersionTable.PSVersion.ToString()'))"
    $out7 = & pwsh -NoProfile -File $demo -Apply 2>&1 | Out-String
    Write-Output $out7
    Assert ($LASTEXITCODE -eq 0 -and $out7 -match 'par jeton -> job [0-9a-f-]+ : succeeded') "nettools-demo.ps1 -Apply sous PowerShell $($PSVersionTable.PSVersion)"
    Remove-Item Env:NETTOOLS_API_KEY
    Stop-Process -Id $deskProc.Id -Force; $deskProc.WaitForExit(); $deskProc = $null

    Step 'Installation du service avec reprise des données du bureau'
    Copy-Item $Exe $svcDir -Force
    $svcExe = Join-Path $svcDir (Split-Path $Exe -Leaf)
    $install = & $svcExe --service install --data-dir $svcData --port 18742 --import-from $desk 2>&1 | Out-String
    Write-Output ($install -replace 'ntk_\S+', 'ntk_***')
    Assert ($LASTEXITCODE -eq 0) 'service installé'
    $installed = $true
    Assert ($install -match '2 équipement\(s\), 1 identifiant\(s\)') 'inventaire et identifiants repris'
    $key = Get-Key $install
    Assert ($key -like 'ntk_*') "clé d'administration du service affichée"

    $svc = Get-CimInstance Win32_Service -Filter "Name='NetTools'"
    Assert ($svc.StartName -eq 'NT AUTHORITY\LocalService') "compte LocalService ($($svc.StartName))"
    Assert ($svc.StartMode -eq 'Auto' -and $svc.DelayedAutoStart) 'démarrage automatique différé'
    $failure = (& sc.exe qfailure NetTools | Out-String)
    Assert ($failure -match 'RESTART' -or $failure -match 'REDÉMARRER') 'actions de récupération : redémarrage'

    $acl = Get-Acl $svcData
    $sids = $acl.Access | ForEach-Object { try { $_.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value } catch { $_.IdentityReference.Value } }
    Assert ($acl.AreAccessRulesProtected) "héritage des droits coupé sur $svcData"
    Assert (-not ($sids | Where-Object { $_ -in 'S-1-1-0', 'S-1-5-11', 'S-1-5-32-545' })) "ni Tout le monde, ni Utilisateurs authentifiés, ni Utilisateurs ($($sids -join ', '))"
    Assert ($sids -contains 'S-1-5-19') 'LocalService autorisé'
    $dbSids = (Get-Acl (Join-Path $svcData 'nettools.db')).Access | ForEach-Object { $_.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value }
    Assert (-not ($dbSids | Where-Object { $_ -in 'S-1-1-0', 'S-1-5-11', 'S-1-5-32-545' })) 'base importée non lisible par les utilisateurs'

    Step 'Démarrage du service'
    & $svcExe --service start
    Assert ($LASTEXITCODE -eq 0) 'service démarré'
    $h = Wait-Health $svcUrl 'service' 90
    Assert ($h.mode -eq 'service') "santé : $($h | ConvertTo-Json -Compress)"
    $engine = (Api $svcUrl $key GET '/api/v1/engine').Doc.data
    Assert ($engine.engine.scheduler -eq 'running' -and $engine.engine.database -eq 'ok') 'planificateur et base opérationnels'
    $devices = (Api $svcUrl $key GET '/api/v1/devices').Doc.data
    Assert (@($devices).Count -eq 2) 'inventaire repris dans le service'
    $hk = (Api $svcUrl $key GET '/api/v1/ssh/host-keys').Doc.data
    Assert (@($hk | Where-Object { $_.status -eq 'trusted' }).Count -eq 2) "clés d'hôte SSH reprises"
    Backup-All $svcUrl $key 'service LocalService (identifiants importés)'
    $log = Get-ChildItem (Join-Path $svcData 'logs') -Filter 'nettools-*.log' | Get-Content -Raw
    Assert ($log -match 're-chiffrés pour le compte du moteur : 1') 'identifiants re-chiffrés par DPAPI du compte LocalService'

    Step 'Garde-fous'
    & $svcExe --headless --data-dir $svcData --port 18743 2>&1 | Out-Null
    Assert ($LASTEXITCODE -eq 3) 'second moteur sur les données du service refusé (code 3)'
    $r = Api $svcUrl $key PATCH '/api/v1/settings' @{ backup_dir = '\\127.0.0.1\c$\nettools' }
    Assert ($r.Status -eq 400) "dossier de sauvegarde UNC refusé (HTTP $($r.Status))"
    $r = Api $svcUrl $key PATCH '/api/v1/settings' @{ backup_dir = (Join-Path $env:SystemRoot 'Temp\nettools') }
    Assert ($r.Status -eq 400) "dossier système refusé (HTTP $($r.Status))"
    $r = Api $svcUrl $key PATCH '/api/v1/settings' @{ allowed_networks = @('10.0.0.0/8') }
    Assert ($r.Status -eq 200) 'périmètre réseau défini'
    $r = Api $svcUrl $key POST "/api/v1/devices/$($devices[0].id)/test-connection"
    Assert ($r.Status -eq 403) "équipement hors périmètre refusé (HTTP $($r.Status))"
    $r = Api $svcUrl $key PATCH '/api/v1/settings' @{ allowed_networks = @('127.0.0.0/8') }
    Assert ($r.Status -eq 200) 'périmètre réseau couvrant le laboratoire'

    Step 'Identifiant créé par le service, puis arrêt brutal du processus'
    $cred2 = (Api $svcUrl $key POST '/api/v1/credentials' @{ name = 'service-cred'; username = 'netops'; password = 'Sim-Pass-1' }).Doc.data
    foreach ($d in $devices) { $null = Api $svcUrl $key PATCH "/api/v1/devices/$($d.id)" @{ credential_id = $cred2.id } }
    $jobsBefore = @((Api $svcUrl $key GET '/api/v1/jobs?limit=100').Doc.data).Count
    $before = Service-Pid
    Stop-Process -Id $before -Force
    Write-Output "  processus $before tué, attente du redémarrage par le gestionnaire de services (30 s)"
    Start-Sleep -Seconds 5
    $null = Wait-Health $svcUrl 'service' 120
    $after = Service-Pid
    Assert ($after -and $after -ne $before) "service relancé automatiquement (PID $before -> $after)"
    Backup-All $svcUrl $key 'après redémarrage (identifiant DPAPI LocalService persistant)'
    $jobsAfter = @((Api $svcUrl $key GET '/api/v1/jobs?limit=100').Doc.data).Count
    Assert ($jobsAfter -eq $jobsBefore + 1) "historique des tâches conservé après l'arrêt brutal ($jobsBefore + 1 = $jobsAfter)"

    Step 'Arrêt et démarrage contrôlés'
    & $svcExe --service stop
    Assert ($LASTEXITCODE -eq 0) 'service arrêté'
    & $svcExe --service start
    Assert ($LASTEXITCODE -eq 0) 'service redémarré'
    $null = Wait-Health $svcUrl 'service' 90
    Backup-All $svcUrl $key 'après arrêt propre'
    Write-Output "`nService Windows : toutes les vérifications sont passées."
} catch {
    foreach ($dir in (Join-Path $svcData 'logs'), (Join-Path $desk 'logs')) {
        Get-ChildItem $dir -ErrorAction SilentlyContinue | ForEach-Object { Write-Output "== $($_.FullName)"; Get-Content $_.FullName -Tail 60 }
    }
    throw
} finally {
    if ($deskProc) { Stop-Process -Id $deskProc.Id -Force -ErrorAction SilentlyContinue }
    if ($installed) { & (Join-Path $svcDir (Split-Path $Exe -Leaf)) --service uninstall }
    if ($sim) { Stop-Process -Id $sim.Id -Force -ErrorAction SilentlyContinue }
    Start-Sleep -Seconds 2
    Remove-Item -Recurse -Force $svcDir, $svcData, $work -ErrorAction SilentlyContinue
}

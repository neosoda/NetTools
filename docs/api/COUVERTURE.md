# Matrice de couverture fonctionnelle : application, API, MCP

Légende des risques :

- **R** : lecture
- **W** : écriture de données NetTools
- **X** : exécution sur le réseau
- **D** : destructif, jeton de confirmation obligatoire (`confirm=<jeton>`)

Repères dans le tableau :

- « simulation » : l'opération accepte `dry_run=true`.
- « async » : l'opération renvoie une tâche suivie par `/api/v1/jobs`.
- Le nom de l'outil MCP est l'identifiant de l'opération dont les points sont remplacés par `_` (exemple : `backups.run` donne `backups_run`).

Tous les chemins commencent par `/api/v1`. Le catalogue exact est donné par `GET /api/v1/capabilities`, et le contrat complet par [openapi.json](openapi.json).

## Inventaire

| Fonction de l'application | Méthode `App` | Opération API | Route | Risque |
| --- | --- | --- | --- | --- |
| Lister et rechercher les équipements | `GetDevices`, `GetDevicesByIPs` | `inventory.devices.list` | `GET /devices` (filtres `vendor`, `group_id`, `ips`, `connectivity_status`, `q`) | R |
| Détail d'un équipement | `GetDevice` | `inventory.devices.get` | `GET /devices/{id}` | R |
| Ajouter un équipement | `SaveDevice` | `inventory.devices.create` (simulation) | `POST /devices` | W |
| Modifier un équipement | `SaveDevice` | `inventory.devices.update` (simulation avant/après) | `PATCH /devices/{id}` | W |
| Supprimer un équipement | `DeleteDevice` | `inventory.devices.delete` (simulation) | `DELETE /devices/{id}` | D |
| Tester la connexion SSH | `TestDeviceConnection` | `inventory.devices.test_connection` | `POST /devices/{id}/test-connection` | X |
| Clés d'hôte SSH : liste, approbation, oubli | `GetSSHHostKeys`, `TrustSSHHostKey`, `ForgetSSHHostKey` | `ssh.hostkeys.list`, `ssh.hostkeys.trust`, `ssh.hostkeys.forget` (scope `credentials:write`) | `GET /ssh/host-keys`, `POST /ssh/host-keys/trust`, `POST /ssh/host-keys/forget` | R / W |
| Vider l'inventaire | `ClearInventory` | `inventory.clear` (simulation) | `POST /inventory/clear` | D |
| Exporter (JSON, CSV, XLSX) | `ExportInventory` | `inventory.export` | `GET /inventory/export` | R |
| Importer (JSON) | `ImportInventoryJSON` | `inventory.import` (simulation) | `POST /inventory/import` | W |
| Groupes : liste, détail | `GetDeviceGroups` | `groups.list`, `groups.get` | `GET /groups`, `GET /groups/{id}` | R |
| Groupes : créer, modifier | `SaveDeviceGroup` | `groups.create`, `groups.update` | `POST /groups`, `PUT /groups/{id}` | W |
| Groupes : supprimer | `DeleteDeviceGroup` | `groups.delete` (simulation) | `DELETE /groups/{id}` | D |
| Affecter des équipements à un groupe | `AssignDevicesToGroup` | `groups.assign` (simulation) | `POST /groups/assign` | W |
| Identifiants : liste (sans secrets) | `GetCredentials` | `credentials.list` | `GET /credentials` | R |
| Identifiants : créer, modifier (secrets en écriture seule) | `SaveCredential` | `credentials.create`, `credentials.update` | `POST /credentials`, `PUT /credentials/{id}` | W |
| Identifiants : supprimer | `DeleteCredential` | `credentials.delete` (simulation) | `DELETE /credentials/{id}` | D |

## Découverte

| Fonction | Méthode `App` | Opération API | Route | Risque |
| --- | --- | --- | --- | --- |
| Scan SNMP d'une plage | `ScanNetwork` | `discovery.scan` (async, simulation, exclusive) | `POST /discovery/scan` | X |
| Résultats du dernier scan | `GetLastScanDevices` | `discovery.last_results` | `GET /discovery/last` | R |
| Tester SNMP sur un hôte | `TestSNMPHost`, `TestSNMPHostWithCredential` | `discovery.snmp_test` | `POST /discovery/snmp-test` | X |
| Exporter le scan | `ExportScan` | `discovery.export` | `GET /discovery/export` | R |
| Annuler le scan | `CancelScan` | `jobs.cancel` ou `tasks.cancel` (`type=scan`) | `POST /jobs/{id}/cancel` | W |

## Sauvegardes et comparaison

| Fonction | Méthode `App` | Opération API | Route | Risque |
| --- | --- | --- | --- | --- |
| Sauvegarder (équipements ou groupe) | `RunBackup` | `backups.run` (async, simulation, filtrage par groupe) | `POST /backups/run` | X |
| Historique des sauvegardes | `GetBackups`, `GetAllBackups` | `backups.list`, `backups.get` | `GET /backups`, `GET /backups/{id}` | R |
| Contenu d'une sauvegarde | `GetBackupContent` | `backups.content` (masqué ; brut avec `backups:raw`) | `GET /backups/{id}/content` | R |
| Comparer deux sauvegardes | `CompareBackups` | `backups.compare` | `POST /backups/compare` | R |
| Export ZIP | `ExportBackupsZip` | `backups.export_zip` (scope `backups:raw`) | `POST /backups/export` | R |
| Comparateur de textes | `CompareDiff` | `diff.compare` | `POST /diff/compare` | R |
| Rapport HTML de comparaison | `ExportDiffHTML` | `diff.export_html` | `POST /diff/html` | R |
| Annuler la sauvegarde | `CancelBackup` | `jobs.cancel` ou `tasks.cancel` (`type=backup`) | `POST /jobs/{id}/cancel` | W |

## Commandes et playbooks

| Fonction | Méthode `App` | Opération API | Route | Risque |
| --- | --- | --- | --- | --- |
| Commandes SSH multi-équipements | `RunSSHCommands` | `commands.run` (async, simulation ; confirmation sauf lecture seule) | `POST /commands/run` | D |
| Terminal sur un équipement | `RunTerminalCommand` | `commands.terminal` (async ; confirmation sauf lecture seule) | `POST /devices/{id}/terminal` | D |
| Playbooks : liste, détail | `GetPlaybooks` | `playbooks.list`, `playbooks.get` | `GET /playbooks`, `GET /playbooks/{id}` | R |
| Valider un playbook | analyseur YAML partagé | `playbooks.validate` | `POST /playbooks/validate` | R |
| Créer, modifier | `SavePlaybook` | `playbooks.create`, `playbooks.update` | `POST /playbooks`, `PUT /playbooks/{id}` | W |
| Supprimer | `DeletePlaybook` | `playbooks.delete` (simulation) | `DELETE /playbooks/{id}` | D |
| Exécuter (déploiement) | `RunPlaybook` | `playbooks.run` (async, simulation, scope `config:deploy`) | `POST /playbooks/{id}/run` | D |
| Annuler | `CancelPlaybook` | `jobs.cancel` ou `tasks.cancel` (`type=playbook`) | `POST /jobs/{id}/cancel` | W |

## Audit de conformité

| Fonction | Méthode `App` | Opération API | Route | Risque |
| --- | --- | --- | --- | --- |
| Lancer un audit (filtré) | `RunAudit`, `RunAuditFiltered` | `audit.run` (async) | `POST /audit/run` | X |
| Règles : liste | `GetAuditRules` | `audit.rules.list` | `GET /audit/rules` | R |
| Règles : créer, modifier | `SaveAuditRule` | `audit.rules.create`, `audit.rules.update` | `POST /audit/rules`, `PUT /audit/rules/{id}` | W |
| Règles : supprimer | `DeleteAuditRule` | `audit.rules.delete` | `DELETE /audit/rules/{id}` | D |

## Planificateur, journaux, paramètres, tâches

| Fonction | Méthode `App` | Opération API | Route | Risque |
| --- | --- | --- | --- | --- |
| Tâches planifiées : liste | `GetScheduledJobs` | `scheduler.jobs.list` | `GET /scheduler/jobs` | R |
| Créer, modifier | `SaveScheduledJob` | `scheduler.jobs.create`, `scheduler.jobs.update` | `POST /scheduler/jobs`, `PUT /scheduler/jobs/{id}` | W |
| Activer, désactiver | `ToggleScheduledJob` | `scheduler.jobs.toggle` | `POST /scheduler/jobs/{id}/toggle` | W |
| Supprimer | `DeleteScheduledJob` | `scheduler.jobs.delete` | `DELETE /scheduler/jobs/{id}` | D |
| Exécuter maintenant | `RunScheduledJobNow` | `scheduler.jobs.run` (async) | `POST /scheduler/jobs/{id}/run` | X |
| Journal d'audit | `GetAuditLogs` | `logs.audit` (recherche `action`, `limit`, `offset`) | `GET /logs/audit` | R |
| Fichiers journaux | `GetLogFiles`, `GetLogFileContent` | `logs.files.list`, `logs.files.get` | `GET /logs/files`, `GET /logs/files/{name}` | R |
| Paramètres | `GetSettings`, `SaveSettings` | `settings.get`, `settings.update` (simulation) | `GET /settings`, `PATCH /settings` | R / W |
| Annuler une tâche, tout arrêter | `CancelTask`, `StopAllTasks` | `tasks.cancel`, `tasks.stop_all` (scope `api:admin`) | `POST /tasks/{type}/cancel`, `POST /tasks/stop-all` | W |

## Administration de l'API et connexion au moteur (page API de l'interface)

| Fonction | Méthode `App` | Opération API | Route | Risque |
| --- | --- | --- | --- | --- |
| État du serveur API et configuration | `GetAPIOverview` | `api.status` (lecture seule) | `GET /api/status` | R |
| Modifier la configuration du serveur API | `SaveAPIConfig` | interface uniquement (voir les limites) | — | — |
| Clés API : liste, création, révocation | `ListAPIKeys`, `CreateAPIKey`, `RevokeAPIKey` | `api.keys.list`, `api.keys.create`, `api.keys.revoke` | `GET`/`POST /api/keys`, `POST /api/keys/{id}/revoke` | R / W / D |
| Catalogue des scopes | `GetAPIScopes` | `system.capabilities` | `GET /capabilities` | R |
| Tâches API : liste, annulation | `GetAPIJobs`, `CancelAPIJob` | `jobs.list`, `jobs.cancel` | `GET /jobs`, `POST /jobs/{id}/cancel` | R / W |
| Requêtes récentes | `GetAPIRequests` | `api.requests` | `GET /api/requests` | R |
| Approbations : liste, décision | `GetAPIApprovals`, `DecideAPIApproval` | `approvals.list`, `approvals.decide` (`api:admin`) | `GET /approvals`, `POST /approvals/{token}/decide` | R / W |
| État du moteur | `GetEngineStatus` | `system.engine` | `GET /engine` | R |
| Autodiagnostic | `RunEngineSelfTest` | interface uniquement ; un client externe dispose de `GET /health` et `system.engine` | — | R |
| Connexion de l'interface à un moteur (service, distant) | `GetEngineConnection`, `ConnectEngine`, `ForgetEngineConnection`, `UseLocalEngine` | interface uniquement | — | — |
| Relais des appels de l'interface vers le moteur | `EngineCall` | `desktop.call` (interne) | `POST /desktop/call` | X |
| Ouvrir la documentation interactive | `OpenAPIDocs` | interface uniquement | `/api/docs/` | — |

## Fonctions propres à l'API

| Fonction | Opération API | Route |
| --- | --- | --- |
| Catalogue des capacités | `system.capabilities` | `GET /capabilities` |
| Identité de la clé | `system.whoami` | `GET /me` |
| Tâches API : liste, détail, annulation | `jobs.list`, `jobs.get`, `jobs.cancel` | `GET /jobs`, `GET /jobs/{id}`, `POST /jobs/{id}/cancel` |
| Progression en temps réel (SSE, hors MCP) | `jobs.events`, `events.stream` | `GET /jobs/{id}/events`, `GET /events` |
| Clés API | `api.keys.list`, `api.keys.create`, `api.keys.revoke` (D) | `GET`/`POST /api/keys`, `POST /api/keys/{id}/revoke` |
| État du serveur, requêtes récentes | `api.status`, `api.requests` | `GET /api/status`, `GET /api/requests` |
| État du moteur, métriques Prometheus (hors MCP) | `system.engine`, `system.metrics` | `GET /engine`, `GET /metrics` |
| Approbations : liste, détail, décision | `approvals.list`, `approvals.get`, `approvals.decide` (`api:admin`) | `GET /approvals`, `GET /approvals/{token}`, `POST /approvals/{token}/decide` |
| Interface connectée à un moteur service (interne, hors MCP et catalogue) | `desktop.call` (`desktop:control`) | `POST /desktop/call` |
| Santé, contrat (sans authentification) | — | `GET /health`, `GET /openapi.json`, `/api/docs/` |
| MCP (outils, ressources, prompts) | — | `POST /mcp` |

Total : 79 opérations, dont 38 en lecture, 23 en écriture, 7 en exécution et 11 destructives. MCP expose 75 outils : les deux flux SSE, les métriques Prometheus et l'opération interne `desktop.call` sont exclus. MCP expose aussi 7 ressources, 4 modèles de ressources et 5 prompts.

## Fonctions non couvertes et limites

| Sujet | Situation |
| --- | --- |
| Configuration du serveur API (adresse, port, TLS) | **Volontairement absente de l'API.** Elle se modifie depuis l'interface (page API) ou dans `api.json`. On ne peut donc pas, avec une clé, ouvrir l'API au réseau ni désactiver les garde-fous. `api.status` est en lecture seule. |
| Dialogues de fichiers (choisir un fichier, ouvrir Swagger) | Spécifiques à l'interface. L'API renvoie le contenu (export) ou le reçoit dans le corps de la requête (import). |
| Telnet | Non pris en charge par NetTools, donc absent de l'API. |
| Restauration de configuration | Ce n'est pas une fonction de l'application. Une configuration se déploie par playbook (`playbooks.run`, avec simulation et confirmation). |
| Topologie LLDP, recherche de port | Code présent dans le dépôt mais non exposé par la façade `App` : pas d'opération API tant qu'il n'y a pas de fonction applicative. |
| Historique des tâches API | Persistant (SQLite), rétention configurable. Les événements de progression (SSE) d'une tâche terminée avant un redémarrage ne sont plus disponibles ; son statut et son résultat le restent. |
| Tâches concurrentes interface / API | Un seul scan, une seule sauvegarde et un seul playbook à la fois, toutes origines confondues. L'API répond 409 si une tâche du même type tourne déjà. Annuler une tâche (`tasks.cancel`) arrête celle de l'interface comme celle de l'API. |
| Interface et mode service simultanés | Un seul moteur par dossier de données (verrou). L'interface se connecte au moteur en place ; un second moteur est refusé. |
| Ressources MCP | Lecture seule, sans abonnement (`subscribe`) ni notification de changement. |
| Passerelle Netmiko (playbooks `executor: netmiko`) | Clé d'hôte vérifiée par NetTools avant le lancement, puis imposée à Netmiko (`known_hosts` temporaire). Nécessite `python3` et `netmiko` accessibles depuis le dossier de travail du moteur. |
| Périmètre réseau | `allowed_networks` limite l'API, MCP et les tâches planifiées ; vide par défaut (aucune restriction, comme les versions précédentes). Les opérations asynchrones hors périmètre échouent dans la tâche (aucune connexion) au lieu d'un 403 immédiat ; `dry_run=true` renvoie le 403. |

## Résultats des tests

Tests automatisés (Go 1.26, `go test ./...`, également avec `-race` pour `internal/api`, `internal/scheduler` et les tests du moteur) :

| Test | Ce qui est vérifié |
| --- | --- |
| `TestAPIEndToEndWithSimulatedSwitches` | Les 10 étapes de la démonstration sur deux commutateurs SSH simulés : authentification, inventaire, groupe, commandes en tâche, SSE, résultats, sauvegardes (contenu masqué, brut refusé sans `backups:raw`), simulation de playbook (aucune modification), 428 avec jeton, jeton refusé pour d'autres cibles, déploiement confirmé appliqué sur les deux équipements, rejeu idempotent sans nouvelle exécution, jeton déjà utilisé refusé, historique, audit, aucun mot de passe dans le journal d'audit. |
| `TestAPISecurityGuards` | Scope insuffisant (403), champ inconnu et IP invalide (400), commande multiligne refusée (400), restriction par groupe, aperçu 428 avant suppression, jeton d'un autre équipement refusé, `confirm=true` remplacé par un jeton, clé révoquée (401), en-tête Host étranger refusé (403). |
| `TestAPIOpenAPIAndMCP` | OpenAPI 3.1 complet, MCP `initialize`, notification, `tools/list`, `tools/call`, garde-fou de confirmation, simulation, passerelle stdio. |
| `TestSSHHostKeyVerification` | Clé apprise à la première connexion ; simulateur redémarré avec une autre clé sur le même port : connexion refusée sans qu'aucune commande soit envoyée, empreinte présentée enregistrée, approbation avec une mauvaise empreinte refusée, approbation exacte acceptée ; exclusion `legacy`. |
| `TestCredentialExfiltrationGuard` | Sans `credentials:write` : changement d'IP ou de port d'un équipement avec identifiant, désactivation de la vérification de clé, association d'identifiant, import avec identifiant refusés (403), y compris en simulation ; modifications anodines acceptées ; `tasks.stop_all` refusé à un opérateur. |
| `TestUntrustedDeviceOutput` | Sorties d'équipement sans séquences ANSI, secrets masqués, injection conservée comme donnée ; redirection `\| redirect` non considérée comme lecture seule ; avertissement MCP en tête du résultat, pas de `structuredContent` ; intentions dans les descriptions ; `desktop_call` absent des outils ; ressources et modèles, prompts ; ressource refusée sans scope. |
| `TestDesktopDrivesExistingEngine` | Second moteur sur les mêmes données refusé ; interface en mode client : clé provisionnée, écriture et lecture exécutées par le moteur, méthode propre à l'interface refusée ; `desktop.call` refusé à une clé soumise à approbation. |
| `internal/api` : `TestRestartInterruptsWithoutReplay` | Arrêt brutal pendant une tâche et une requête idempotente : après redémarrage, tâche `interrupted`, requête `outcome_unknown`, aucune nouvelle exécution. |
| `internal/api` : `TestApprovalWorkflow` | Clé à approbation : 428 `approval_pending`, auto-approbation refusée, approbation administrateur, jeton refusé pour une autre cible, exécution unique, rejeu refusé. |
| `internal/api` : `TestNoScopeEscalation`, `TestCrossOriginBrowserRequestsRejected` | Aucune création de clé plus puissante (`admin`, `*`, scope non détenu, joker) ; requête de navigateur d'une autre origine refusée. |
| `internal/scheduler` : `TestOccurrenceExecutedOnce` | Deux planificateurs, six déclenchements concurrents de la même occurrence : une seule exécution. |
| `internal/enginelock` | Verrou exclusif entre deux processus, libération à la sortie. |
| `TestFunctionalParity` | Chaque méthode de l'interface et chaque opération figurent dans cette matrice, chaque opération citée existe, MCP expose toutes les opérations hors exclusions documentées. |
| `TestAutomationNetworkScope` | Périmètre réseau : modification réservée à `api:admin`, valeur invalide refusée ; test de connexion, commandes, sauvegarde par adresse, scan plus large que le périmètre et SNMP refusés (403 explicite), tâche asynchrone en échec sans connexion, tâche planifiée refusée ; aucun équipement contacté hors périmètre. |
| `TestSettingsStoragePathGuard` | `backup_dir` : refusé sans `api:admin` ; partages UNC, chemin relatif, dossier système et `..` refusés, y compris en simulation ; dossier local accepté. |
| `TestNetmikoHostKeyPinning` | Netmiko réel contre un commutateur simulé : exécution sur hôte de confiance ; clé changée refusée avant tout lancement ; passerelle refusant une clé différente de la clé épinglée (contrôle par mutation). Ignoré si `netmiko` n'est pas installé. |
| `TestImportDesktopDataIntoEngine` | Import des données de bureau dans le dossier d'un moteur de service : refusé si un moteur tourne ; identifiants au format de transfert puis re-chiffrés au démarrage ; sauvegardes copiées et lisibles ; clé d'hôte conservée ; nouvelle sauvegarde SSH réussie ; second import refusé. |
| `TestMigrationFrom181` | Base produite par le code de la version 1.8.1 (`testdata/migration`) : ouverture en place et import dans le moteur du service ; inventaire, groupe, identifiant (sauvegarde SSH réussie), tâche planifiée chargée, playbook, règle d'audit personnalisée et paramètres conservés. |
| `internal/secret` : `TestTransferRoundTrip` | Format de transfert (DPAPI machine sous Windows) : déchiffrement, détection et re-chiffrement pour le compte courant. |
| `TestAPIOpenAPISnapshot` | `docs/api/openapi.json` est identique au registre (`NETTOOLS_UPDATE_OPENAPI=1 go test -run TestAPIOpenAPISnapshot .` pour régénérer). |

Vérifications sur le binaire réel (Linux, `tools/simswitch`, version 1.9.0) :

- **Moteur unique** : un second `--headless` sur les mêmes données sort avec le code 3 en indiquant le moteur en place.
- **Approbation de bout en bout** : un agent (clé `require_approval`) demande une modification de configuration ; exécution refusée avant approbation, auto-approbation et `desktop.call` refusés ; approbation dans l'interface ; jeton refusé pour une autre commande ; exécution unique appliquée sur les trois commutateurs simulés.
- **Arrêt brutal** (`kill -9`) pendant un scan : redémarrage immédiat, tâche `interrupted` non relancée, rejeu idempotent sans nouvelle exécution.
- **Arrêt propre** (SIGTERM) pendant un scan : arrêt en 1,1 s, tâche annulée et historisée, verrou libéré.
- **Interopérabilité MCP** : MCP Inspector (CLI) en HTTP et en stdio (`--mcp-stdio`) — outils, ressources, modèles, prompts, projection `fields` ; Claude Code (`claude mcp add` puis `claude mcp list` : connecté).
- **Interface** : page API (moteur, tâches, approbations, clés, clients IA, diagnostic) et écran de connexion au moteur rendus dans Chromium, branchés sur le moteur réel via `desktop.call`.
- **Compilation Windows** : `GOOS=windows`, avec `-tags desktop,production`.

Service Windows, vérifié par la CI sur `windows-latest` (`tools/ci/windows-service-e2e.ps1`, commutateurs simulés) :

- données de bureau créées sous le compte administrateur, démonstration `nettools-demo.ps1` sous **Windows PowerShell 5.1** et **PowerShell 7** (avec `-Apply` et jeton de confirmation) ;
- `--service install --import-from` : compte `NT AUTHORITY\LocalService`, démarrage automatique différé, actions de récupération, héritage des droits coupé, ni Tout le monde, ni Utilisateurs, ni Utilisateurs authentifiés sur le dossier et la base ;
- identifiants re-chiffrés par DPAPI du compte LocalService, sauvegardes SSH réussies par le service, clés d'hôte reprises ;
- second moteur refusé (code 3), dossier UNC et dossier système refusés, équipement hors périmètre refusé ;
- processus du service tué : relance par le gestionnaire de services, identifiant créé par le service toujours utilisable, historique des tâches conservé ; arrêt et démarrage contrôlés.

Clients MCP vérifiés sur le moteur réel : Claude Code, Codex CLI, Gemini CLI et OpenCode (HTTP et stdio), MCP Inspector (voir [CLIENTS_IA.md](CLIENTS_IA.md)).

Non vérifié : la fenêtre Wails elle-même sous Windows (WebView2) connectée à un service — la logique client est couverte par `TestDesktopDrivesExistingEngine` et l'interface a été rendue dans Chromium — et Claude Desktop (pas de version Linux dans l'environnement de test).

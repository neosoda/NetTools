# Matrice de couverture fonctionnelle : application, API, MCP

Légende des risques :

- **R** : lecture
- **W** : écriture de données NetTools
- **X** : exécution sur le réseau
- **D** : destructif, `confirm=true` obligatoire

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
| Annuler une tâche, tout arrêter | `CancelTask`, `StopAllTasks` | `tasks.cancel`, `tasks.stop_all` | `POST /tasks/{type}/cancel`, `POST /tasks/stop-all` | W |

## Fonctions propres à l'API

| Fonction | Opération API | Route |
| --- | --- | --- |
| Catalogue des capacités | `system.capabilities` | `GET /capabilities` |
| Identité de la clé | `system.whoami` | `GET /me` |
| Tâches API : liste, détail, annulation | `jobs.list`, `jobs.get`, `jobs.cancel` | `GET /jobs`, `GET /jobs/{id}`, `POST /jobs/{id}/cancel` |
| Progression en temps réel (SSE, hors MCP) | `jobs.events`, `events.stream` | `GET /jobs/{id}/events`, `GET /events` |
| Clés API | `api.keys.list`, `api.keys.create`, `api.keys.revoke` (D) | `GET`/`POST /api/keys`, `POST /api/keys/{id}/revoke` |
| État du serveur, requêtes récentes | `api.status`, `api.requests` | `GET /api/status`, `GET /api/requests` |
| Santé, contrat (sans authentification) | — | `GET /health`, `GET /openapi.json`, `/api/docs/` |
| MCP | — | `POST /mcp` |

Total : 70 opérations, dont 33 en lecture, 20 en écriture, 6 en exécution et 11 destructives. MCP expose 68 outils : les deux flux SSE sont exclus.

## Fonctions non couvertes et limites

| Sujet | Situation |
| --- | --- |
| Configuration du serveur API (adresse, port, TLS) | **Volontairement absente de l'API.** Elle se modifie depuis l'interface (page API) ou dans `api.json`. On ne peut donc pas, avec une clé, ouvrir l'API au réseau ni désactiver les garde-fous. `api.status` est en lecture seule. |
| Dialogues de fichiers (choisir un fichier, ouvrir Swagger) | Spécifiques à l'interface. L'API renvoie le contenu (export) ou le reçoit dans le corps de la requête (import). |
| Telnet | Non pris en charge par NetTools, donc absent de l'API. |
| Restauration de configuration | Ce n'est pas une fonction de l'application. Une configuration se déploie par playbook (`playbooks.run`, avec simulation et confirmation). |
| Topologie LLDP, recherche de port | Code présent dans le dépôt mais non exposé par la façade `App` : pas d'opération API tant qu'il n'y a pas de fonction applicative. |
| Historique des tâches API | En mémoire (300 dernières). Il est perdu au redémarrage. Le journal d'audit, lui, est persistant. |
| Tâches concurrentes interface / API | Un seul scan, une seule sauvegarde et un seul playbook à la fois, toutes origines confondues. L'API répond 409 si une tâche du même type tourne déjà. Annuler une tâche (`tasks.cancel`) arrête celle de l'interface comme celle de l'API. |
| Interface et mode service simultanés | Déconseillé sur le même dossier de données : le planificateur tournerait deux fois. |
| Ressources et prompts MCP | Listes vides. Toutes les fonctions sont exposées en outils. |

## Résultats des tests

Tests automatisés (Go 1.26, `go test ./...`, également avec `-race` pour `internal/api` et les tests API) :

| Test | Ce qui est vérifié |
| --- | --- |
| `TestAPIEndToEndWithSimulatedSwitches` | Les 10 étapes de la démonstration sur deux commutateurs SSH simulés : authentification, inventaire, groupe, commandes en tâche, SSE, résultats, sauvegardes (contenu masqué, brut refusé sans `backups:raw`), simulation de playbook (aucune modification), refus 428 sans confirmation, déploiement confirmé appliqué sur les deux équipements, rejeu idempotent sans nouvelle exécution, historique, audit, aucun mot de passe dans le journal d'audit. |
| `TestAPISecurityGuards` | Scope insuffisant (403), champ inconnu et IP invalide (400), commande multiligne refusée (400), restriction par groupe, aperçu 428 avant suppression, clé révoquée (401), en-tête Host étranger refusé (403). |
| `TestAPIOpenAPIAndMCP` | OpenAPI 3.1 complet (toutes les opérations du registre), MCP `initialize`, notification, `tools/list`, `tools/call`, garde-fou de confirmation, simulation, passerelle stdio. |
| `TestAPIOpenAPISnapshot` | `docs/api/openapi.json` est identique au registre. Le test échoue si le contrat change sans régénération (`NETTOOLS_UPDATE_OPENAPI=1 go test -run TestAPIOpenAPISnapshot .`). |
| `internal/api` (tests unitaires) | Liaison et validation des entrées, pagination, annulation des tâches et conflit 409, rattachement des événements, limitation de débit et blocage après échecs d'authentification, scopes et format des clés, politique de configuration (TLS obligatoire hors boucle locale), cohérence du registre, correspondance des erreurs. |

Vérifications manuelles sur le binaire réel :

- **Mode `--headless`** : création de clé en ligne de commande, `health` répond 200, `/me` avec clé répond 200 et sans clé 401.
- **Swagger UI hors ligne** : 70 opérations affichées, aucune erreur dans la console.
- **Scripts d'exemple** : `examples/nettools_demo.py`, `nettools-demo.ps1` (PowerShell 7) et `nettools-demo.sh` exécutés de bout en bout contre `tools/simswitch`. Le déploiement réel n'a été lancé qu'avec `--apply`, sur les équipements simulés.
- **Compilation Windows** : `GOOS=windows`, avec `-tags desktop,production`.

Non vérifié dans cet environnement : l'exécution de l'interface graphique Windows (page API dans Wails), Windows PowerShell 5.1 et la passerelle `--mcp-stdio` dans un vrai client Claude Desktop ou Codex. Le protocole stdio est couvert par le test automatisé.

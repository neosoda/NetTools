# API NetTools

NetTools expose ses fonctions métier via une API REST versionnée (`/api/v1`) et un serveur MCP (`/mcp`). L'interface graphique, l'API et MCP utilisent le même moteur (`App`) : aucune logique métier n'est dupliquée. Les tâches lancées par API apparaissent dans les journaux, l'audit et les sauvegardes de l'application, comme celles lancées depuis l'interface.

| Document | Contenu |
| --- | --- |
| [Guide d'intégration des agents IA](AGENTS_IA.md) | Découverte des capacités, workflow simulation puis confirmation, ressources et prompts MCP |
| [Configurer un client IA](CLIENTS_IA.md) | Claude Code, Claude Desktop, Codex, Gemini CLI, OpenCode, clients génériques |
| [Service Windows et mode headless](SERVICE.md) | Installation, compte de service, identifiants, interface connectée, supervision |
| [Matrice de couverture](COUVERTURE.md) | Fonction de l'application, opération API, outil MCP, limites |
| [openapi.json](openapi.json) | Instantané OpenAPI 3.1. La référence reste `GET /api/v1/openapi.json` de l'instance |
| [Exemples](examples/) | Démonstrations PowerShell, Python et cURL en 10 étapes |

## Sommaire

- [Démarrage rapide](#démarrage-rapide)
- [Architecture](#architecture)
- [Sécurité](#sécurité)
- [Conventions](#conventions)
- [Tâches asynchrones et suivi](#tâches-asynchrones-et-suivi)
- [Persistance et reprise](#persistance-et-reprise)
- [Déploiement](#déploiement)
- [Codes d'erreur](#codes-derreur)
- [Limites connues](#limites-connues)

## Démarrage rapide

1. Dans NetTools, ouvrez la page **API**, cochez **Activer l'API**, puis enregistrez. Par défaut, l'API écoute uniquement sur `127.0.0.1:8742`.
2. Dans l'onglet **Clés API**, créez une clé : profil *Lecture*, *Opérateur*, *Administrateur* ou scopes choisis un à un. **La clé n'est affichée qu'une seule fois.** NetTools n'en garde qu'une empreinte SHA-256.
3. Testez la clé :

```bash
curl -H "Authorization: Bearer $NETTOOLS_API_KEY" http://127.0.0.1:8742/api/v1/me
```

La documentation interactive (Swagger UI, embarquée et utilisable hors ligne) est servie sur `http://127.0.0.1:8742/api/docs/`. Le bouton **Authorize** accepte la clé.

Sans interface graphique : service Windows (recommandé, voir [SERVICE.md](SERVICE.md)) ou mode console :

```powershell
NetTools.exe --service install      # administrateur ; affiche une clé d'administration une seule fois
NetTools.exe --service start
NetTools.exe --headless             # alternative en console (Ctrl+C pour arrêter)
```

## Architecture

```text
Interface Wails ──┐ (directement, ou via l'API si un service tourne déjà)
API REST /api/v1 ─┼──> App (moteur unique) ──> SSH / SNMP / sauvegardes / audit / playbooks / SQLite
MCP /mcp ─────────┘
```

- **Un seul moteur par dossier de données.** Le moteur (interface, `--headless` ou service) prend un verrou exclusif sur `engine.lock`. Un second moteur sur les mêmes données est refusé (`--headless` sort avec le code 3) : le planificateur et les tâches ne peuvent pas s'exécuter deux fois. L'interface lancée pendant qu'un service ou un moteur headless tourne **se connecte à ce moteur** au lieu d'en démarrer un second ; tous ses appels passent par l'API (opération interne `desktop.call`, scope `desktop:control`, masquée de MCP).

- Un **registre unique d'opérations** (`internal/api`) décrit chaque fonction : identifiant (`backups.run`), route, scope, niveau de risque, schéma d'entrée et de sortie, mode asynchrone, simulation. Ce registre produit à la fois le routage REST, la validation des entrées, le document OpenAPI 3.1, le catalogue `/capabilities` et la liste des outils MCP. Ces vues ne peuvent donc pas diverger.
- Les opérations métier sont déclarées dans `api_ops.go`. Elles appellent les méthodes de `App`, les mêmes que l'interface.
- Les événements de progression (`scan:progress`, `backup:progress`, `playbook:progress`...) alimentent l'interface et sont aussi publiés vers l'API (SSE).

Niveaux de risque :

| Risque | Sens | Garde-fou |
| --- | --- | --- |
| `read` | Lecture seule | Aucun |
| `write` | Modifie les données NetTools (inventaire, playbooks...) | Scope `*:write`, audit |
| `execute` | Agit sur le réseau sans modifier de configuration (scan, sauvegarde, test) | Scope dédié, audit |
| `destructive` | Supprime des données ou peut modifier un équipement | Jeton de confirmation obligatoire, simulation `dry_run=true` souvent disponible |

Chaque opération porte aussi une **intention** (catalogue `/capabilities`, descriptions MCP) : `observe` (lecture), `diagnose` (contacte les équipements sans les modifier), `modify` (écriture ou action destructive). Une intention `modify` se simule (`dry_run`) avant d'être confirmée.

## Sécurité

- **Désactivée par défaut.** L'API ne démarre que si elle est activée (page API ou `--headless`).
- **Locale par défaut.** Elle écoute sur `127.0.0.1`. En mode boucle locale, l'en-tête `Host` est vérifié pour bloquer le DNS rebinding. Une requête de navigateur venant d'une autre origine (en-tête `Origin`) est refusée : une page web ne peut pas piloter l'API locale.
- **Accès distant chiffré.** Une adresse autre que la boucle locale exige un certificat TLS. Une liste de réseaux autorisés (CIDR) peut s'y ajouter.
- **Clés révocables.** Format `ntk_<préfixe>_<secret>`. Seul le préfixe apparaît dans les journaux. Chaque clé peut avoir une date d'expiration et peut être révoquée immédiatement.
- **Scopes granulaires** (`inventory:read`, `backups:run`, `config:deploy`...), avec trois profils :
  - `read` : consultation seule.
  - `operator` : consultation, plus scans, sauvegardes, commandes, audits et annulation.
  - `admin` : tous les droits.

  Les jokers `*` et `zone:*` sont acceptés. La liste complète est donnée par `GET /api/v1/capabilities`.
- **Pas d'élévation de privilèges.** Une clé ne peut créer qu'une clé de droits inférieurs ou égaux aux siens. Les clés non administratrices ne voient que leurs propres tâches, événements et demandes d'approbation. L'arrêt global des tâches du moteur (`tasks.*`) est réservé à `api:admin`.
- **Confirmation liée au contenu.** Une opération destructive renvoie d'abord **428** avec l'aperçu et un `confirmation_token` (`ntc_…`, 15 min, **usage unique**). Le jeton est lié à la clé, à l'opération et au contenu exact de la requête (paramètres, cibles, aperçu) : il ne peut ni servir pour d'autres équipements ou commandes (`confirmation_mismatch`), ni être rejoué (`confirmation_used`). `confirm=true` ne suffit plus.
- **Approbation humaine.** Une clé créée avec « approbation requise » (`require_approval`) — conseillé pour un agent IA — ne peut exécuter aucune opération destructive sans l'accord d'un administrateur : la demande apparaît dans **API › Approbations** (ou `GET /api/v1/approvals`), un administrateur l'approuve ou la refuse (`POST /approvals/{token}/decide`, scope `api:admin`, jamais par la clé demandeuse), puis le client exécute la requête approuvée, une seule fois. Une telle clé ne peut pas utiliser `desktop.call`.
- **Identifiants non détournables.** Sans `credentials:write`, une clé ne peut ni associer un identifiant à un équipement, ni changer l'adresse ou le port d'un équipement qui en utilise un, ni désactiver la vérification de clé d'hôte, ni importer des équipements avec identifiant : elle ne peut pas rediriger les secrets vers un hôte qu'elle contrôle.
- **Clés d'hôte SSH vérifiées.** NetTools mémorise la clé de chaque équipement à la première connexion (TOFU) puis refuse toute connexion dont la clé change (interception possible), jusqu'à l'approbation de la nouvelle empreinte (API › Diagnostic, ou `POST /ssh/host-keys/trust` avec l'empreinte exacte). Politique réglable : `tofu` (défaut), `strict` (toute nouvelle clé doit être approuvée), `off`. Un équipement ancien peut être exclu individuellement (`host_key_policy: legacy`, scope `credentials:write`, audité). Les playbooks `executor: netmiko` sont soumis à la même vérification : NetTools contrôle la clé avant de lancer Netmiko et lui impose exactement cette clé.
- **Périmètre réseau autorisé.** Le paramètre `allowed_networks` (page **Paramètres**, ou `PATCH /api/v1/settings` avec `api:admin`) liste les réseaux CIDR ou adresses que l'API, MCP et les tâches planifiées peuvent viser : scans, tests SNMP, connexions SSH, sauvegardes, commandes, playbooks. Une cible hors périmètre est refusée (**403**, ou tâche en échec sans aucune connexion pour une opération asynchrone). Vide : aucune restriction (comportement antérieur) ; l'autodiagnostic le signale. Les actions lancées par une personne depuis l'interface ne sont pas limitées.
- **Chemins de stockage protégés.** `backup_dir` ne se modifie par l'API qu'avec `api:admin`, et seulement vers un dossier local absolu : partages réseau UNC (exfiltration de configurations, fuite d'empreinte NTLM), chemins relatifs, `..`, racines de volume et dossiers système (`Windows`, `Program Files`, `/etc`...) sont refusés. L'interface peut toujours choisir un partage réseau.
- **Restriction par groupe.** Une clé peut être limitée à certains groupes d'équipements. Elle ne voit et ne cible alors que ces équipements, et les opérations qui ne sont pas liées à un groupe lui sont refusées.
- **Secrets protégés.**
  - Les mots de passe et communautés SNMP sont en écriture seule : l'API indique seulement s'ils existent (`has_password`).
  - Le contenu des sauvegardes est masqué par défaut : les lignes `password`, `secret`, `community`, `key`... sont remplacées par un marqueur.
  - Le contenu brut et l'export ZIP exigent le scope `backups:raw`.
  - Les sorties de commandes, du terminal, des comparaisons de sauvegardes, des journaux et des événements SSE sont masquées de la même façon sans `backups:raw`.
  - Les corps de requête ne sont jamais journalisés ; les champs sensibles des entrées sont masqués dans l'historique des tâches.
- **Audit complet.** Toute opération qui modifie ou exécute quelque chose, ainsi que tout refus, est inscrit au journal d'audit sous l'action `api.<opération>`, avec la clé utilisée (son nom et son préfixe).
- **Limites.**
  - Débit par clé (240 requêtes/min par défaut).
  - Tâches simultanées limitées (4 par défaut). Une seule tâche de chaque type exclusif à la fois : scan, sauvegarde, playbook.
  - Taille des requêtes limitée (10 Mio).
  - Après 20 échecs d'authentification par minute, l'adresse source est bloquée temporairement.
- **Validation stricte.** JSON strict (un champ inconnu est refusé), paramètres de requête inconnus refusés, types, énumérations, longueurs et adresses IP vérifiés.
- **Commandes.**
  - Chaque commande est envoyée telle quelle, une par ligne. Les retours à la ligne et caractères NUL sont refusés, ce qui empêche d'injecter des commandes supplémentaires.
  - Seules les commandes reconnues en lecture seule (`show`, `display`, `get`, `ping`...) peuvent s'exécuter sans confirmation. Une redirection (`>`, `| redirect`, `| tee`, `| append`, `| save`...) n'est jamais considérée comme lecture seule.
- **Sorties d'équipements non fiables.** Les sorties (commandes, terminal, sauvegardes, journaux) sont nettoyées des séquences de contrôle du terminal (ANSI, caractères de contrôle et bidirectionnels). Les opérations qui les renvoient sont marquées `untrusted_output` ; les outils MCP correspondants préfixent leur résultat d'un avertissement : l'agent doit traiter ce texte comme des données et n'y suivre aucune instruction (injection de prompt via une description d'interface ou un message de log).

## Conventions

- Authentification : `Authorization: Bearer ntk_...` ou `X-API-Key: ntk_...`.
- Réponse : `{"data": ..., "meta": {"operation", "request_id", "pagination"?}}`.
- Erreur : `{"error": {"code", "message", "details"?, "request_id"}}`. Le même identifiant est renvoyé dans l'en-tête `X-Request-ID`.
- Pagination : `limit` (1-1000) et `offset`. `meta.pagination` contient `total`, `returned` et `has_more`.
- Recherche : `q` sur les listes. Les filtres propres à chaque liste sont documentés dans OpenAPI (`vendor`, `group_id`...).
- Simulation : `dry_run=true` renvoie un aperçu (`{"dry_run": true, "preview": ...}`) sans rien exécuter.
- Confirmation : une opération `destructive` sans jeton renvoie **428 `confirmation_required`**, avec `details.preview` et `details.confirmation_token`. On répète **le même appel** avec `confirm=<jeton>` ou l'en-tête `X-NetTools-Confirm: <jeton>` (argument `confirm` en MCP).
- Idempotence : l'en-tête `Idempotency-Key` (24 h, persistante) rejoue la première réponse au lieu de relancer l'opération (`Idempotent-Replay: true`). Réutiliser une clé avec un autre contenu renvoie 409. Une requête interrompue par un arrêt du moteur renvoie **409 `outcome_unknown`** : elle n'est jamais rejouée automatiquement.
- Délais : chaque opération a un délai maximal (60 s en synchrone, 15 min en asynchrone). Les connexions SSH et SNMP utilisent les délais et nouvelles tentatives des paramètres de l'application.

## Tâches asynchrones et suivi

Les opérations longues (scan, sauvegarde, commandes, playbooks, audit, exécution planifiée) répondent **202** avec une tâche :

```json
{"data": {"id": "…", "operation": "backups.run", "status": "queued",
          "links": {"self": "/api/v1/jobs/…", "events": "/api/v1/jobs/…/events", "cancel": "/api/v1/jobs/…/cancel"}}}
```

- `?wait=N` (max. 120 s) attend la fin et renvoie directement 200 avec le résultat si la tâche se termine à temps.
- `GET /api/v1/jobs/{id}?wait_seconds=N` (max. 120 s) fait de l'attente longue (*long polling*) sur la tâche.
- `GET /api/v1/jobs/{id}/events` est un flux SSE de la progression. Il se ferme à la fin de la tâche et peut reprendre avec `Last-Event-ID`.
- `GET /api/v1/events` diffuse tous les événements de l'application en SSE.
- `POST /api/v1/jobs/{id}/cancel` annule la tâche et interrompt les sessions SSH en cours.

Statuts : `queued`, `running`, `succeeded`, `failed`, `cancelled`, `interrupted`. L'historique des tâches est enregistré en base (voir ci-dessous).

## Persistance et reprise

- **Historique persistant.** Les tâches API (opération, clé, entrée masquée, résultat, erreur, dates) sont enregistrées dans SQLite (mode WAL). Un résultat de plus de 1 Mio (`result_max_bytes`) est tronqué dans l'historique (`result_truncated`). Rétention : `job_retention_days` (30 jours) et `job_retention_max` (2 000 tâches), appliquée au démarrage puis toutes les heures.
- **Arrêt propre.** Sur Ctrl+C, arrêt du service ou fermeture de l'interface : plus aucune nouvelle tâche (503 `shutting_down`), annulation des tâches en cours et attente bornée, arrêt du planificateur, fermeture de la base et libération du verrou.
- **Arrêt brutal.** Au redémarrage, les tâches restées `queued`/`running` passent à `interrupted` et les requêtes idempotentes en cours à « résultat inconnu ». **Rien n'est relancé automatiquement** : une modification réseau dont on ignore si elle a été appliquée doit être vérifiée par un humain.
- **Planificateur.** Une exécution planifiée ne peut pas chevaucher la précédente, et chaque occurrence est réservée atomiquement en base : même deux moteurs partageant la base n'exécutent une occurrence qu'une fois.
- **Supervision.** `GET /api/v1/health` (sans clé : état, mode, base), `GET /api/v1/engine` (mode, uptime, base, planificateur, tâches, approbations, clients récents) et `GET /api/v1/metrics` (format Prometheus), scope `system:read`.

## Déploiement

La configuration est stockée dans `%APPDATA%\NetTools\api.json` (droits 0600). On la modifie depuis la page API ou dans le fichier. `--data-dir` change le dossier de données.

| Champ | Défaut | Rôle |
| --- | --- | --- |
| `enabled` | `false` | Démarre l'API avec l'application |
| `listen_address` | `127.0.0.1` | Adresse d'écoute |
| `port` | `8742` | Port |
| `tls_cert_file` / `tls_key_file` | vide | Certificat PEM, obligatoire hors boucle locale |
| `allowed_cidrs` | vide | Réseaux clients autorisés |
| `rate_limit_per_minute` | `240` | Débit par clé |
| `max_concurrent_jobs` | `4` | Tâches API simultanées |
| `max_body_bytes` | `10485760` | Taille maximale des requêtes |
| `disable_confirmation` | `false` | Supprime le jeton de confirmation (déconseillé ; les clés `require_approval` restent soumises à approbation) |
| `job_retention_days` / `job_retention_max` | `30` / `2000` | Rétention de l'historique des tâches |
| `result_max_bytes` | `1048576` | Taille maximale d'un résultat conservé |

### Poste d'administration (usage local)

Activez l'API dans l'interface : elle reste accessible uniquement depuis le poste. C'est le mode conseillé pour les scripts et les agents IA locaux.

### Service Windows et mode headless

Le moteur peut tourner sans interface, en **service Windows** (démarrage automatique, redémarrage contrôlé sur incident) ou en console avec `--headless`. L'interface graphique lancée ensuite sur le même poste se connecte à ce moteur. Voir [SERVICE.md](SERVICE.md).

### Accès distant sécurisé

1. Placez un certificat et sa clé privée PEM sur le serveur, lisibles uniquement par le compte de service.
2. Dans `api.json` : `"listen_address": "0.0.0.0"`, `"tls_cert_file"`, `"tls_key_file"`, et `"allowed_cidrs": ["<réseau d'administration>/24"]`.
3. Ouvrez le port uniquement depuis le réseau d'administration dans le pare-feu.
4. Donnez à chaque client sa propre clé, avec les scopes et groupes minimaux, et une date d'expiration.

NetTools refuse de démarrer l'API sur une adresse autre que la boucle locale sans TLS. Derrière un reverse proxy TLS, laissez NetTools sur `127.0.0.1` et faites terminer TLS par le proxy sur la même machine.

## Codes d'erreur

| HTTP | Code | Sens |
| --- | --- | --- |
| 400 | `invalid_request` | JSON invalide, champ ou paramètre inconnu, valeur incorrecte |
| 400 | `dry_run_unsupported` | L'opération n'a pas de simulation |
| 401 | `unauthorized` | Clé absente, invalide, expirée ou révoquée |
| 403 | `insufficient_scope` | Scope manquant |
| 403 | `forbidden` | Restriction de groupe, adresse source ou en-tête Host refusés |
| 404 | `not_found` | Ressource ou route inconnue |
| 403 | `approval_rejected` | Un administrateur a refusé l'opération |
| 409 | `conflict` | Tâche du même type déjà en cours, ou clé d'idempotence réutilisée |
| 409 | `confirmation_used` | Jeton de confirmation déjà utilisé |
| 409 | `outcome_unknown` | Requête idempotente interrompue par un arrêt : vérifier puis utiliser une nouvelle clé |
| 413 | `payload_too_large` | Corps trop volumineux |
| 422 | `operation_failed` | Le moteur NetTools a refusé ou échoué (voir `message`) |
| 428 | `confirmation_required` | Opération destructive : relire `details.preview`, relancer avec `confirm=<details.confirmation_token>` |
| 428 | `confirmation_mismatch` / `confirmation_expired` / `confirmation_invalid` | Jeton lié à une autre requête, expiré ou inconnu : un nouveau jeton est fourni |
| 428 | `approval_pending` | En attente de l'approbation d'un administrateur |
| 429 | `rate_limited` | Trop de requêtes ou de tâches ; respecter `Retry-After` |
| 499 | `cancelled` | Opération annulée |
| 500 | `internal_error` | Erreur inattendue |
| 503 | `shutting_down` / `degraded` | Moteur en cours d'arrêt, ou base de données indisponible (`/health`) |
| 504 | `timeout` | Délai dépassé |

## Équipements simulés

`tools/simswitch` démarre des commutateurs SSH simulés de type Cisco sur `127.0.0.1`, `127.0.0.2`... (port 2222, compte `netops` / `Sim-Pass-1`). Chaque démarrage génère une nouvelle clé d'hôte : redémarrer le simulateur reproduit un changement de clé (refus puis approbation). La commande `show logging` renvoie une sortie piégée (séquences ANSI, instruction injectée) pour vérifier le traitement des sorties non fiables. Ils servent à essayer les sauvegardes, commandes et playbooks sans toucher au réseau réel :

```bash
go run ./tools/simswitch
```

Les exemples en 10 étapes (`examples/`) savent enregistrer ce laboratoire (`--setup-lab` / `-SetupLab`). Ils ne modifient rien sans `--apply` / `-Apply`.

## Limites connues

Voir la [matrice de couverture](COUVERTURE.md#fonctions-non-couvertes-et-limites).

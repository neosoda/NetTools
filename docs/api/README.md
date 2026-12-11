# API NetTools

NetTools expose ses fonctions métier via une API REST versionnée (`/api/v1`) et un serveur MCP (`/mcp`). L'interface graphique, l'API et MCP utilisent le même moteur (`App`) : aucune logique métier n'est dupliquée. Les tâches lancées par API apparaissent dans les journaux, l'audit et les sauvegardes de l'application, comme celles lancées depuis l'interface.

| Document | Contenu |
| --- | --- |
| [Guide d'intégration des agents IA](AGENTS_IA.md) | Découverte des capacités, workflow simulation puis confirmation, configuration MCP |
| [Matrice de couverture](COUVERTURE.md) | Fonction de l'application, opération API, outil MCP, limites |
| [openapi.json](openapi.json) | Instantané OpenAPI 3.1. La référence reste `GET /api/v1/openapi.json` de l'instance |
| [Exemples](examples/) | Démonstrations PowerShell, Python et cURL en 10 étapes |

## Sommaire

- [Démarrage rapide](#démarrage-rapide)
- [Architecture](#architecture)
- [Sécurité](#sécurité)
- [Conventions](#conventions)
- [Tâches asynchrones et suivi](#tâches-asynchrones-et-suivi)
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

Sans interface graphique (serveur, service) :

```powershell
NetTools.exe --create-api-key supervision --scopes read
NetTools.exe --headless
```

## Architecture

```text
Interface Wails ──┐
API REST /api/v1 ─┼──> App (moteur unique) ──> SSH / SNMP / sauvegardes / audit / playbooks / SQLite
MCP /mcp ─────────┘
```

- Un **registre unique d'opérations** (`internal/api`) décrit chaque fonction : identifiant (`backups.run`), route, scope, niveau de risque, schéma d'entrée et de sortie, mode asynchrone, simulation. Ce registre produit à la fois le routage REST, la validation des entrées, le document OpenAPI 3.1, le catalogue `/capabilities` et la liste des outils MCP. Ces vues ne peuvent donc pas diverger.
- Les opérations métier sont déclarées dans `api_ops.go`. Elles appellent les méthodes de `App`, les mêmes que l'interface.
- Les événements de progression (`scan:progress`, `backup:progress`, `playbook:progress`...) alimentent l'interface et sont aussi publiés vers l'API (SSE).

Niveaux de risque :

| Risque | Sens | Garde-fou |
| --- | --- | --- |
| `read` | Lecture seule | Aucun |
| `write` | Modifie les données NetTools (inventaire, playbooks...) | Scope `*:write`, audit |
| `execute` | Agit sur le réseau sans modifier de configuration (scan, sauvegarde, test) | Scope dédié, audit |
| `destructive` | Supprime des données ou peut modifier un équipement | `confirm=true` obligatoire, simulation `dry_run=true` souvent disponible |

## Sécurité

- **Désactivée par défaut.** L'API ne démarre que si elle est activée (page API ou `--headless`).
- **Locale par défaut.** Elle écoute sur `127.0.0.1`. En mode boucle locale, l'en-tête `Host` est vérifié pour bloquer le DNS rebinding.
- **Accès distant chiffré.** Une adresse autre que la boucle locale exige un certificat TLS. Une liste de réseaux autorisés (CIDR) peut s'y ajouter.
- **Clés révocables.** Format `ntk_<préfixe>_<secret>`. Seul le préfixe apparaît dans les journaux. Chaque clé peut avoir une date d'expiration et peut être révoquée immédiatement.
- **Scopes granulaires** (`inventory:read`, `backups:run`, `config:deploy`...), avec trois profils :
  - `read` : consultation seule.
  - `operator` : consultation, plus scans, sauvegardes, commandes, audits et annulation.
  - `admin` : tous les droits.

  Les jokers `*` et `zone:*` sont acceptés. La liste complète est donnée par `GET /api/v1/capabilities`.
- **Restriction par groupe.** Une clé peut être limitée à certains groupes d'équipements. Elle ne voit et ne cible alors que ces équipements, et les opérations qui ne sont pas liées à un groupe lui sont refusées.
- **Secrets protégés.**
  - Les mots de passe et communautés SNMP sont en écriture seule : l'API indique seulement s'ils existent (`has_password`).
  - Le contenu des sauvegardes est masqué par défaut : les lignes `password`, `secret`, `community`, `key`... sont remplacées par un marqueur.
  - Le contenu brut et l'export ZIP exigent le scope `backups:raw`.
  - Les corps de requête ne sont jamais journalisés.
- **Audit complet.** Toute opération qui modifie ou exécute quelque chose, ainsi que tout refus, est inscrit au journal d'audit sous l'action `api.<opération>`, avec la clé utilisée (son nom et son préfixe).
- **Limites.**
  - Débit par clé (240 requêtes/min par défaut).
  - Tâches simultanées limitées (4 par défaut). Une seule tâche de chaque type exclusif à la fois : scan, sauvegarde, playbook.
  - Taille des requêtes limitée (10 Mio).
  - Après 20 échecs d'authentification par minute, l'adresse source est bloquée temporairement.
- **Validation stricte.** JSON strict (un champ inconnu est refusé), paramètres de requête inconnus refusés, types, énumérations, longueurs et adresses IP vérifiés.
- **Commandes.**
  - Chaque commande est envoyée telle quelle, une par ligne. Les retours à la ligne et caractères NUL sont refusés, ce qui empêche d'injecter des commandes supplémentaires.
  - Seules les commandes reconnues en lecture seule (`show`, `display`, `get`, `ping`...) peuvent s'exécuter sans confirmation.

## Conventions

- Authentification : `Authorization: Bearer ntk_...` ou `X-API-Key: ntk_...`.
- Réponse : `{"data": ..., "meta": {"operation", "request_id", "pagination"?}}`.
- Erreur : `{"error": {"code", "message", "details"?, "request_id"}}`. Le même identifiant est renvoyé dans l'en-tête `X-Request-ID`.
- Pagination : `limit` (1-1000) et `offset`. `meta.pagination` contient `total`, `returned` et `has_more`.
- Recherche : `q` sur les listes. Les filtres propres à chaque liste sont documentés dans OpenAPI (`vendor`, `group_id`...).
- Simulation : `dry_run=true` renvoie un aperçu (`{"dry_run": true, "preview": ...}`) sans rien exécuter.
- Confirmation : une opération `destructive` sans confirmation renvoie **428 `confirmation_required`**, avec l'aperçu dans `details`. On la répète avec `confirm=true` ou l'en-tête `X-NetTools-Confirm: true`.
- Idempotence : l'en-tête `Idempotency-Key` (24 h) rejoue la première réponse au lieu de relancer l'opération (`Idempotent-Replay: true`). Réutiliser une clé avec un autre contenu renvoie 409.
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

Statuts : `queued`, `running`, `succeeded`, `failed`, `cancelled`. L'historique des tâches API reste en mémoire (300 dernières). Le journal d'audit est persistant.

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
| `disable_confirmation` | `false` | Supprime l'obligation de `confirm=true` (déconseillé) |

### Poste d'administration (usage local)

Activez l'API dans l'interface : elle reste accessible uniquement depuis le poste. C'est le mode conseillé pour les scripts et les agents IA locaux.

### Mode service sans interface

```powershell
NetTools.exe --headless --data-dir D:\NetTools-data --port 8742
```

- Pour un démarrage automatique sous Windows, créez une tâche planifiée « Au démarrage du système » qui lance cette commande avec un compte de service dédié.
- Le mode `--headless` force l'activation de l'API, démarre le planificateur, puis s'arrête proprement sur Ctrl+C ou un signal d'arrêt en annulant les tâches en cours.
- N'exécutez pas l'interface graphique et le mode service sur le même dossier de données en même temps : le planificateur tournerait deux fois.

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
| 409 | `conflict` | Tâche du même type déjà en cours, ou clé d'idempotence réutilisée |
| 413 | `payload_too_large` | Corps trop volumineux |
| 422 | `operation_failed` | Le moteur NetTools a refusé ou échoué (voir `message`) |
| 428 | `confirmation_required` | Opération destructive : relancer avec `confirm=true` |
| 429 | `rate_limited` | Trop de requêtes ou de tâches ; respecter `Retry-After` |
| 499 | `cancelled` | Opération annulée |
| 500 | `internal_error` | Erreur inattendue |
| 504 | `timeout` | Délai dépassé |

## Équipements simulés

`tools/simswitch` démarre des commutateurs SSH simulés de type Cisco sur `127.0.0.1` et `127.0.0.2` (port 2222, compte `netops` / `Sim-Pass-1`). Ils servent à essayer les sauvegardes, commandes et playbooks sans toucher au réseau réel :

```bash
go run ./tools/simswitch
```

Les exemples en 10 étapes (`examples/`) savent enregistrer ce laboratoire (`--setup-lab` / `-SetupLab`). Ils ne modifient rien sans `--apply` / `-Apply`.

## Limites connues

Voir la [matrice de couverture](COUVERTURE.md#fonctions-non-couvertes-et-limites).

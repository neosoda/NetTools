# Notice pour une IA : travailler sur NetTools

Document de transmission pour un agent IA (assistant de code ou agent d'exploitation). Il résume l'essentiel et renvoie vers les sources de référence, sans les dupliquer.

## Contexte

NetTools est une application Windows 10/11 x64 (Go, Wails v2, WebView2, frontend dans `frontend/`) pour découvrir, inventorier, sauvegarder, auditer et comparer des équipements réseau. Depuis la v1.9.0, le même moteur est pilotable par une API REST (`/api/v1`, OpenAPI 3.1) et un serveur MCP (`/mcp`), et peut tourner en service Windows ou en `--headless`. Public cible : administrateurs IT autorisés. Voir [CONTEXT.md](../CONTEXT.md) (objectifs, non-objectifs) et [ARCHITECTURE.md](ARCHITECTURE.md).

## Règles à lire avant toute modification

1. [AGENTS.md](../AGENTS.md) : règles obligatoires (dépôt public, contenu privé interdit, préflight git, classification du changement, branche dédiée et PR vers `master`).
2. [CONTRIBUTING.md](../CONTRIBUTING.md) et [DEVELOPMENT.md](DEVELOPMENT.md) : installation, compilation et contrôles.
3. Ne jamais committer de secret, d'adresse ou de nom d'équipement réel, ni de donnée d'un déploiement privé.

## Commandes (voir le `Makefile`)

| Besoin | Commande |
| --- | --- |
| Outils Wails | `make install-tools` |
| Dépendances frontend | `make frontend-deps` |
| Tests Go (moteur et façade) | `make test` |
| Vérification statique | `make lint` |
| Build Windows | `make build-windows` |
| Documentation | `make docs-check` |

Aucun test ne doit exiger d'équipement réel ni d'identifiant.

## Conventions

- Diff minimal : pas de refactoring ni d'ajout hors demande.
- Documentation en français ; la source du manuel est `NOTICE.md` (les rendus HTML/PDF sont générés, ne pas les éditer à la main).
- Les liens Markdown sont vérifiés par la CI (`make docs-check`).

## Ne pas modifier sans décision explicite

- Le stockage des secrets (DPAPI) et la politique de données locales.
- Le comportement de reprise : après un arrêt brutal, **aucune modification réseau n'est relancée automatiquement**.
- Les permissions de l'API (clés, scopes, groupes, approbation) : un agent ne doit jamais les étendre.
- `RELEASE_NOTES_v*.md`, `SECURITY.md`, les licences et l'inventaire des dépendances, sauf tâche dédiée.
- Les équipements réseau de production : aucune action dessus sans autorisation de l'administrateur.

## Publier une version

Le workflow `.github/workflows/release.yml` publie automatiquement quand la version de `wails.json` change sur `master`, à condition que `RELEASE_NOTES_v<version>.md` existe. Il produit `NetTools-<version>.exe` et son `.sha256`. Une modification de documentation seule ne déclenche aucune release.

## Piloter NetTools depuis un agent

- Principe, workflow et sécurité : [api/AGENTS_IA.md](api/AGENTS_IA.md).
- Configuration des clients (Claude Code, Claude Desktop, Codex, Gemini CLI, OpenCode) : [api/CLIENTS_IA.md](api/CLIENTS_IA.md).
- Référence de l'API : [api/README.md](api/README.md) ; couverture : [api/COUVERTURE.md](api/COUVERTURE.md).
- Découvrir ses droits : `GET /api/v1/capabilities?allowed_only=true`. Classer chaque opération (observation, diagnostic, modification), simuler (`dry_run`) puis confirmer les modifications.

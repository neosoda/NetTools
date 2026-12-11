# Intégrer NetTools à un agent IA

NetTools peut être piloté par un agent IA de deux façons :

- **MCP** (Model Context Protocol) : chaque opération de l'API devient un outil MCP.
- **Appel de fonctions** : par exemple OpenAI/Anthropic tool calling, à partir du catalogue `/api/v1/capabilities` ou du document OpenAPI.

Les règles de sécurité sont identiques dans les deux cas, car MCP passe par le même contrôle que REST : clé, scopes, groupes, confirmation et audit.

> Principe : **l'agent ne reçoit que la clé dont il a besoin.** Une clé `read` suffit pour l'analyse. Une clé `operator` permet sauvegardes et commandes de consultation. Le déploiement de configuration (`config:deploy`) ne doit être accordé qu'en connaissance de cause, idéalement limité à un groupe de test.

## 1. Découvrir les capacités

`GET /api/v1/capabilities?allowed_only=true` renvoie, pour la clé utilisée :

- les conventions (pagination, simulation, confirmation, tâches) ;
- les scopes de la clé et le catalogue des codes d'erreur ;
- pour chaque opération :
  - `id` et `tool` (nom de l'outil MCP) ;
  - `method`, `path` ;
  - `scope` et `allowed` (la clé y a droit ou non) ;
  - `risk` (`read`, `write`, `execute`, `destructive`) et `requires_confirmation` ;
  - `dry_run`, `async`, `paginated`, `idempotent`, `group_aware` ;
  - `input_schema` et `output_schema` (JSON Schema complets, sans `$ref`).

Ce catalogue peut être converti directement en définitions d'outils. Nom : `tool`. Description : `summary` + `description`. Paramètres : `input_schema`.

## 2. Workflow recommandé

1. **Lire** : inventaire (`inventory_devices_list`, `groups_get`), dernières sauvegardes, audit.
2. **Simuler** : appeler l'opération avec `dry_run=true`. La réponse décrit les équipements ciblés, les commandes ou étapes, et l'état avant/après pour les modifications de données.
3. **Présenter l'aperçu à l'humain** et obtenir son accord explicite.
4. **Exécuter** avec `confirm=true`. Sans confirmation, une opération `destructive` renvoie `428 confirmation_required` avec l'aperçu, sans rien exécuter.
5. **Suivre** la tâche (`jobs_get` avec `wait_seconds`, ou le flux SSE `/api/v1/jobs/{id}/events`) puis **vérifier** le résultat (nouvelle sauvegarde, `diff_compare`, `audit_run`).

Bonnes pratiques :

- Toujours fournir un `Idempotency-Key` (REST) aux opérations d'exécution : une nouvelle tentative après une coupure réseau ne relance pas le déploiement.
- Cibler par `group_id` plutôt que par une longue liste d'identifiants.
- Les commandes en lecture seule (`show`, `display`, `get`, `ping`...) passent sans confirmation. Toute autre commande est considérée comme destructive.
- Les erreurs sont structurées (`error.code`). Relancer seulement sur `rate_limited` (en respectant `Retry-After`) ou `timeout`, jamais sur `confirmation_required`.

## 3. Serveur MCP

- Transport HTTP : `POST http://127.0.0.1:8742/mcp` (JSON-RPC 2.0, versions de protocole `2025-06-18`, `2025-03-26` et `2024-11-05`).
- Méthodes prises en charge : `initialize`, `ping`, `tools/list`, `tools/call`. `resources/list` et `prompts/list` renvoient des listes vides.
- `tools/list` ne présente que les outils autorisés par la clé. Chaque outil porte les annotations MCP `readOnlyHint`, `destructiveHint`, `idempotentHint` et `openWorldHint`.
- Les arguments ajoutés automatiquement sont :
  - `dry_run` et `confirm` selon l'opération ;
  - `wait`, l'attente de fin de tâche : 20 s par défaut, 120 s au maximum. Au-delà, l'outil renvoie la tâche, à suivre ensuite avec `jobs_get`.
  - `limit`, `offset` et `q` pour les listes.
- Une erreur métier est renvoyée comme résultat d'outil `isError: true`, avec le code dans `structuredContent`. L'agent peut ainsi l'interpréter.
- Les opérations SSE (`jobs_events`, `events_stream`) ne sont pas exposées en outils : utilisez `jobs_get`.

### Client MCP HTTP

**Claude Code :**

```bash
claude mcp add --transport http nettools http://127.0.0.1:8742/mcp --header "Authorization: Bearer ${NETTOOLS_API_KEY}"
```

**Gemini CLI**, `settings.json` :

```json
{
  "mcpServers": {
    "nettools": {
      "httpUrl": "http://127.0.0.1:8742/mcp",
      "headers": { "Authorization": "Bearer ${NETTOOLS_API_KEY}" }
    }
  }
}
```

### Client MCP stdio (passerelle)

Pour les clients qui lancent un processus local (Claude Desktop, Codex CLI...), `NetTools.exe --mcp-stdio` relaie stdin/stdout vers `/mcp`. La clé est lue dans `NETTOOLS_API_KEY`. NetTools (interface ou `--headless`) doit être démarré avec l'API active.

**Claude Desktop**, `claude_desktop_config.json` :

```json
{
  "mcpServers": {
    "nettools": {
      "command": "C:\\Program Files\\NetTools\\NetTools.exe",
      "args": ["--mcp-stdio", "--url", "http://127.0.0.1:8742"],
      "env": { "NETTOOLS_API_KEY": "<clé de l'agent>" }
    }
  }
}
```

**Codex CLI**, `config.toml` :

```toml
[mcp_servers.nettools]
command = "C:\\Program Files\\NetTools\\NetTools.exe"
args = ["--mcp-stdio"]
env = { NETTOOLS_API_KEY = "<clé de l'agent>" }
```

Ne versionnez jamais un fichier de configuration contenant une clé. Préférez une variable d'environnement ou le coffre de secrets du client.

## 4. Exemple de session MCP

```json
{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"playbooks_run","arguments":{"id":"<playbook>","group_id":"<groupe>","dry_run":true}}}
```

L'appel renvoie l'aperçu des étapes et des équipements ciblés. Après accord humain :

```json
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"playbooks_run","arguments":{"id":"<playbook>","group_id":"<groupe>","confirm":true,"wait":120}}}
```

Sans `confirm`, le résultat est `isError: true` avec `confirmation_required`.

## 5. Appel de fonctions sans MCP

- Générer les outils depuis `/api/v1/capabilities` : un outil par opération `allowed`, avec `input_schema` comme paramètres.
- À l'exécution, l'agent appelle `method` + `path` : les champs `in: path` vont dans l'URL, les champs de requête dans la chaîne de requête et le reste dans le corps JSON. Le schéma OpenAPI précise l'emplacement de chaque champ.
- Ajouter `dry_run=true` ou `confirm=true` en paramètre de requête.

## 6. Ce que l'agent ne verra jamais

- Les mots de passe, secrets SSH et communautés SNMP : en écriture seule, l'API indique seulement leur présence.
- Les clés API, une fois créées.
- Les lignes sensibles des sauvegardes, sauf avec le scope `backups:raw`, à ne pas accorder à un agent.

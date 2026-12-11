# Configurer un client IA (MCP)

NetTools expose un serveur MCP sur `http://127.0.0.1:8742/mcp` (transport HTTP « streamable », JSON-RPC 2.0) et une passerelle stdio (`NetTools.exe --mcp-stdio`) pour les clients qui lancent un processus local. La page **API › Clients IA** de NetTools génère ces configurations avec l'adresse de votre moteur.

Avant de commencer :

1. Activez l'API (page **API**) ou installez le service ([SERVICE.md](SERVICE.md)).
2. Créez **une clé par client**, avec le profil minimal et l'option **approbation requise** si la clé peut modifier quoi que ce soit.
3. Placez la clé dans une variable d'environnement (`NETTOOLS_API_KEY`) plutôt que dans un fichier versionné.

| Client | Transport conseillé | Validation (NetTools 1.9.0, moteur réel) |
| --- | --- | --- |
| Claude Code | HTTP | `claude mcp list` → `Connected` |
| Codex CLI 0.177 | HTTP ou stdio | Session `codex exec` : les deux serveurs sont initialisés et leurs outils (40 pour une clé `operator`) sont proposés au modèle |
| Gemini CLI 0.73 | HTTP ou stdio | `gemini mcp list` → `Connected` pour les deux transports |
| OpenCode 1.19 | HTTP ou stdio | `opencode mcp list` → `connected` pour les deux transports |
| MCP Inspector (`@modelcontextprotocol/inspector --cli`) | HTTP et stdio | Outils, ressources, prompts, appels |
| Claude Desktop | stdio (passerelle) | Non testé : pas de version Linux dans l'environnement de test ; même passerelle stdio que Gemini CLI et OpenCode |

Remplacez `C:\Program Files\NetTools\NetTools.exe` par l'emplacement réel de l'exécutable et `127.0.0.1:8742` par l'adresse de votre moteur.

## Claude Code

```bash
claude mcp add --transport http --scope user nettools http://127.0.0.1:8742/mcp --header "Authorization: Bearer <CLE_API>"
claude mcp list
```

## Claude Desktop

`claude_desktop_config.json` (Paramètres › Développeur › Modifier la configuration) :

```json
{
  "mcpServers": {
    "nettools": {
      "command": "C:\\Program Files\\NetTools\\NetTools.exe",
      "args": ["--mcp-stdio", "--url", "http://127.0.0.1:8742"],
      "env": { "NETTOOLS_API_KEY": "<CLE_API>" }
    }
  }
}
```

La passerelle ne démarre pas de moteur : NetTools (interface avec API active, service ou `--headless`) doit être en cours d'exécution.

## Codex CLI

`~/.codex/config.toml` :

```toml
[mcp_servers.nettools]
url = "http://127.0.0.1:8742/mcp"
bearer_token_env_var = "NETTOOLS_API_KEY"
```

Variante stdio :

```toml
[mcp_servers.nettools]
command = 'C:\Program Files\NetTools\NetTools.exe'
args = ["--mcp-stdio", "--url", "http://127.0.0.1:8742"]
env = { NETTOOLS_API_KEY = "<CLE_API>" }
```

## Gemini CLI

`~/.gemini/settings.json` (ou `.gemini/settings.json` dans le projet) :

```json
{
  "mcpServers": {
    "nettools": {
      "httpUrl": "http://127.0.0.1:8742/mcp",
      "headers": { "Authorization": "Bearer <CLE_API>" }
    }
  }
}
```

Variante stdio : `"command": "C:\\Program Files\\NetTools\\NetTools.exe"`, `"args": ["--mcp-stdio", "--url", "http://127.0.0.1:8742"]`, `"env": { "NETTOOLS_API_KEY": "<CLE_API>" }`.

Gemini CLI n'active les serveurs MCP que dans un dossier approuvé (`/permissions` dans Gemini, ou `~/.gemini/trustedFolders.json`) : sinon `gemini mcp list` les affiche « Disabled ».

## OpenCode

`opencode.json` (projet) ou `~/.config/opencode/opencode.json` :

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "nettools": {
      "type": "remote",
      "url": "http://127.0.0.1:8742/mcp",
      "enabled": true,
      "headers": { "Authorization": "Bearer {env:NETTOOLS_API_KEY}" }
    }
  }
}
```

Variante stdio :

```json
"nettools": {
  "type": "local",
  "command": ["C:\\Program Files\\NetTools\\NetTools.exe", "--mcp-stdio", "--url", "http://127.0.0.1:8742"],
  "enabled": true,
  "environment": { "NETTOOLS_API_KEY": "{env:NETTOOLS_API_KEY}" }
}
```

## Autres clients

- **HTTP** : URL `http://127.0.0.1:8742/mcp`, en-tête `Authorization: Bearer <CLE_API>`.
- **stdio** : commande `NetTools.exe`, arguments `--mcp-stdio --url http://127.0.0.1:8742`, variable `NETTOOLS_API_KEY`.

## Vérifier la connexion

Avec le MCP Inspector (Node.js requis) :

```bash
npx @modelcontextprotocol/inspector --cli http://127.0.0.1:8742/mcp --transport http --header "Authorization: Bearer <CLE_API>" --method tools/list
```

Dans NetTools, **API › Moteur** liste les clients REST et MCP vus pendant les 15 dernières minutes, et **API › Diagnostic** vérifie que l'API et le serveur MCP répondent.

## Ce que le client découvre seul

- **Outils** : uniquement ceux autorisés par la clé, avec leur intention (`[observation]`, `[diagnostic]`, `[modification]`), leur permission et la simulation disponible.
- **Ressources** : guide d'intégration, état du moteur, inventaire, groupes, tâches, sauvegardes, approbations en attente.
- **Prompts** : diagnostic d'un équipement, audit d'un groupe, sauvegarde d'un groupe, changement contrôlé, analyse d'une tâche.

Le déroulé des modifications (simulation, jeton de confirmation, approbation) est décrit dans le [guide d'intégration](AGENTS_IA.md).

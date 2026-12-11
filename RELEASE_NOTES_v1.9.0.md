# NetTools v1.9.0 — Notes de release

NetTools devient un moteur d'administration réseau autonome : il tourne en service Windows, se pilote entièrement par API REST et MCP — y compris par des agents IA — et applique strictement les permissions définies par l'administrateur.

## Nouveautés

### API REST et serveur MCP

Toutes les fonctions métier sont pilotables par API (`/api/v1`, OpenAPI 3.1, Swagger UI hors ligne) et par MCP (`/mcp`, outils, ressources et prompts), avec le même moteur que l'interface. L'API est désactivée par défaut, locale (`127.0.0.1`), et exige TLS pour un accès distant. Voir [docs/api](docs/api/README.md).

### Service Windows

```powershell
NetTools.exe --service install   # console administrateur ; affiche une clé d'administration une seule fois
NetTools.exe --service start
```

- Démarrage automatique, redémarrage contrôlé en cas d'incident, compte `LocalService`, données dans `%ProgramData%\NetTools` avec des droits restreints.
- L'interface lancée sur le poste **se connecte au service** au lieu de démarrer un second moteur : les tâches planifiées ne s'exécutent jamais deux fois.
- Supervision : `/api/v1/health`, `/api/v1/engine`, `/api/v1/metrics` (Prometheus).

Vous utilisiez déjà l'application ? Reprenez vos données (inventaire, identifiants, sauvegardes, tâches planifiées) en installant le service depuis votre session, NetTools fermé :

```powershell
NetTools.exe --service install --import-from "$env:APPDATA\NetTools"
```

Détails, identifiants et compte de service : [docs/api/SERVICE.md](docs/api/SERVICE.md).

### Fiabilité

- Historique des tâches, idempotence et confirmations conservés en base (rétention configurable).
- Après un arrêt brutal, les tâches interrompues sont signalées et **rien n'est relancé automatiquement** : une modification réseau au résultat incertain doit être vérifiée par un humain.
- Arrêt propre : tâches annulées, planificateur arrêté, base fermée.

### Agents IA

- Configurations prêtes à l'emploi pour Claude Code, Claude Desktop, Codex CLI, Gemini CLI et OpenCode (connexion vérifiée pour tous sauf Claude Desktop) ([docs/api/CLIENTS_IA.md](docs/api/CLIENTS_IA.md)), aussi générées par la page **API › Clients IA**.
- Chaque opération est classée **observation**, **diagnostic** ou **modification** ; les modifications se simulent (`dry_run`) avant d'être confirmées.
- Ressources (inventaire, groupes, tâches, documentation) et prompts (diagnostic, audit, sauvegarde, changement contrôlé) découverts automatiquement.
- Réponses compactes et filtrables (`fields`, pagination) pour limiter les tokens.

### Sécurité

- **Jeton de confirmation** à usage unique, lié au contenu exact de chaque opération destructive (cibles, commandes, paramètres) : il ne peut être ni rejoué, ni réutilisé pour autre chose.
- **Approbation humaine** par clé : les modifications demandées par un agent IA attendent votre accord dans **API › Approbations**. Aucune clé ne peut approuver ses propres demandes ni créer une clé plus puissante qu'elle.
- **Clés d'hôte SSH vérifiées** : une clé qui change est refusée jusqu'à l'approbation de la nouvelle empreinte (**API › Diagnostic**). Les équipements très anciens peuvent être exclus individuellement.
- Les identifiants stockés ne peuvent pas être redirigés vers un autre hôte sans le droit `credentials:write`.
- **Périmètre réseau autorisé** (Paramètres) : limitez l'API, les agents IA et les tâches planifiées à vos réseaux d'administration.
- Le dossier de sauvegarde ne peut être déplacé par l'API que par un administrateur, et jamais vers un partage réseau ou un dossier système.
- Secrets masqués dans les sorties de commandes, comparaisons, journaux et événements ; sorties d'équipements nettoyées et signalées comme non fiables aux agents IA (protection contre l'injection de prompt).

### Interface

La page **API** est repensée : état du moteur et clients connectés, tâches en direct et historique, approbations, clés et permissions, clients IA, autodiagnostic et clés d'hôte SSH, audit, configuration et documentation.

## Changements de comportement

- **`confirm=true` ne suffit plus** pour une opération destructive via l'API : relisez l'aperçu de la réponse 428, puis répétez l'appel avec `confirm=<confirmation_token>`. Les scripts d'exemple sont à jour.
- **Clés d'hôte SSH** : la première connexion à chaque équipement mémorise sa clé. Si un équipement a été remplacé depuis, la connexion est refusée jusqu'à l'approbation de sa nouvelle empreinte.
- `tasks.cancel` et `tasks.stop_all` exigent désormais le scope `api:admin`.
- Une seule instance du moteur par dossier de données : une deuxième fenêtre NetTools se connecte à la première (si son API est active) ou l'indique, mais ne démarre jamais un second moteur.

## Installation

Téléchargez `NetTools-1.9.0.exe` et le fichier `.sha256` joint à la release. Aucun installateur n'est nécessaire pour l'usage de bureau ; pour le service, placez l'exécutable dans `C:\Program Files\NetTools` avant `--service install`.

**Prérequis** : Windows 10/11 x64 et Microsoft Edge WebView2 Runtime.

Vérifiez l'empreinte :

```powershell
Get-FileHash .\NetTools-1.9.0.exe -Algorithm SHA256
Get-Content .\NetTools-1.9.0.exe.sha256
```

Les données de bureau restent sous `%APPDATA%\NetTools` ; inventaire, groupes, identifiants, sauvegardes, playbooks et tâches planifiées des versions précédentes sont conservés et migrés automatiquement au premier lancement (migration vérifiée depuis une base 1.8.1).

## Sécurité et limites

Les playbooks et commandes peuvent modifier les équipements : validez-les et n'intervenez que sur des réseaux autorisés. Les identifiants du service sont chiffrés pour le compte du service : créez-les depuis l'interface connectée au service, ou reprenez ceux de l'application avec `--import-from`. Limites détaillées : `SECURITY.md` et [docs/api/COUVERTURE.md](docs/api/COUVERTURE.md).

# Service Windows et mode headless

Le moteur NetTools (planificateur, sauvegardes, audits, API REST et MCP) peut fonctionner sans interface graphique :

- en **service Windows** : démarrage automatique avec le poste, redémarrage contrôlé en cas d'incident, compte de service à privilèges réduits ;
- en **console** avec `--headless` (tests, serveurs Linux sous systemd).

L'interface graphique reste utilisable : lancée pendant que le service tourne, elle **se connecte au service** au lieu de démarrer un second moteur.

## Un seul moteur par dossier de données

Chaque moteur prend un verrou exclusif sur `engine.lock` dans son dossier de données. Un second moteur sur les mêmes données est refusé : le planificateur ne peut pas s'exécuter deux fois, et les tâches non plus. Le verrou est libéré automatiquement si le processus s'arrête, même brutalement.

| Situation | Comportement |
| --- | --- |
| Interface lancée, aucun autre moteur | Mode autonome (moteur intégré), comme avant |
| Interface lancée, service NetTools sur le poste | L'interface se connecte au service (clé d'administration demandée une fois) |
| Interface lancée, autre moteur sur les mêmes données | L'interface se connecte à ce moteur ; elle provisionne elle-même sa clé si elle a accès à la base |
| `--headless` sur des données déjà utilisées | Refusé, code de sortie 3, avec le mode et le PID du moteur en place |

## Installer le service

Dans une console **administrateur** :

```powershell
NetTools.exe --service install
NetTools.exe --service start
NetTools.exe --service status
```

`install` :

- enregistre le service `NetTools` en **démarrage automatique différé**, sous le compte `NT AUTHORITY\LocalService` ;
- configure la **récupération** : redémarrage après 30 s, trois tentatives, compteur remis à zéro après 24 h sans incident, y compris lorsque le moteur s'arrête sur une erreur fatale ;
- crée le dossier de données `%ProgramData%\NetTools` avec des droits restreints : Administrateurs et SYSTEM en contrôle total, compte du service en modification, héritage supprimé (les utilisateurs du poste n'y ont pas accès) ;
- affiche **une seule fois** une clé API d'administration : conservez-la dans un coffre de mots de passe.

Options :

| Option | Rôle |
| --- | --- |
| `--data-dir DIR` | Dossier de données (défaut `%ProgramData%\NetTools`) |
| `--listen ADRESSE`, `--port N` | Adresse et port de l'API (défaut `127.0.0.1:8742`) |
| `--account COMPTE` | Compte du service (ex. compte de service géré `DOMAINE\svc-nettools$`) ; mot de passe éventuel dans la variable `NETTOOLS_SERVICE_PASSWORD` |
| `--no-key` | Ne pas créer de clé d'administration |
| `--import-from DIR` | Reprendre les données d'une installation de bureau (voir ci-dessous) |

Installez l'exécutable dans un dossier protégé en écriture (par exemple `C:\Program Files\NetTools`) **avant** `--service install` : le service exécute le fichier à l'emplacement où il a été installé.

Arrêt, désinstallation (les données sont conservées) :

```powershell
NetTools.exe --service stop
NetTools.exe --service uninstall
```

## Identifiants et compte de service

Les secrets (mots de passe SSH, communautés SNMP) sont chiffrés avec DPAPI **pour le compte qui exécute le moteur**. Conséquences :

- les identifiants créés **par le moteur du service** (interface connectée au service, API `POST /api/v1/credentials`, client MCP avec `credentials:write`) sont chiffrés pour le compte du service ;
- des identifiants créés par l'application de bureau (`%APPDATA%\NetTools`) ne sont lisibles que par l'utilisateur qui les a créés : reprenez-les avec `--import-from` (ci-dessous) ;
- changer le compte du service rend les secrets existants illisibles : il faut alors les saisir de nouveau.

### Reprendre les données de l'application de bureau

Fermez NetTools, puis, dans une console administrateur **ouverte avec le compte qui utilisait l'application** :

```powershell
NetTools.exe --service install --import-from "$env:APPDATA\NetTools"
NetTools.exe --service start
```

L'import copie la base (inventaire, groupes, identifiants, playbooks, tâches planifiées, règles d'audit, journal, clés API et clés d'hôte SSH) et les fichiers de sauvegarde dans le dossier du service ; les paramètres sont repris, le dossier de sauvegarde devient celui du service. Les identifiants sont déchiffrés avec le compte courant puis chiffrés par DPAPI au niveau de la machine, le temps du transfert : au premier démarrage, le service les re-chiffre pour son propre compte (journal : « identifiants importés re-chiffrés »). Pendant ce court intervalle, ils ne sont protégés que par les droits du dossier du service (Administrateurs, SYSTEM et compte du service).

L'import est refusé si l'application ou le service utilise l'un des dossiers, ou si le dossier du service contient déjà un inventaire. Les données d'origine ne sont pas modifiées.

## Connecter l'interface au service

1. Démarrez NetTools normalement. L'interface détecte le service sur `127.0.0.1:8742` (ou la connexion enregistrée).
2. Saisissez l'adresse du moteur et la clé d'administration. La clé doit avoir le scope `desktop:control` (profil Administrateur) ; elle est vérifiée puis conservée chiffrée (DPAPI) pour votre session Windows dans `%APPDATA%\NetTools\desktop-engine.json`.
3. L'interface fonctionne comme en mode autonome : toutes ses actions sont exécutées par le service (opération interne `desktop.call`, auditée sous `desktop_call`), et la progression des tâches est relayée en temps réel. Les boîtes de dialogue (export, import) s'ouvrent sur votre poste ; les fichiers sont produits par le moteur.
4. Le bas de la barre latérale indique « Moteur service » ou « Moteur local ». En cas de coupure, un bandeau le signale et la connexion est rétablie automatiquement.

Une clé soumise à approbation ne peut pas piloter l'interface. La clé de l'interface n'est jamais transmise aux clients MCP.

## Supervision

| Point d'accès | Clé | Contenu |
| --- | --- | --- |
| `GET /api/v1/health` | non | `status` (ok, degraded), `mode` (desktop, headless, service), version ; HTTP 503 si la base est indisponible |
| `GET /api/v1/engine` | `system:read` | Mode, PID, uptime, base, planificateur, tâches en cours, approbations en attente, clés d'hôte à examiner, clients récents |
| `GET /api/v1/metrics` | `system:read` | Format Prometheus (`nettools_up`, `nettools_uptime_seconds`, `nettools_api_requests_total`, `nettools_api_jobs`, `nettools_api_pending_approvals`...) |

Journaux : `<dossier de données>\logs\` ; les erreurs de démarrage du service sont aussi écrites dans `logs\service-errors.log`. L'onglet **API › Diagnostic** de l'interface lance un autodiagnostic complet.

## Arrêt et reprise

- **Arrêt du service** (ou Ctrl+C en `--headless`) : refus des nouvelles tâches, annulation des tâches en cours avec attente bornée (25 s), arrêt du planificateur, fermeture de la base, libération du verrou.
- **Arrêt brutal** (coupure, plantage) : au démarrage suivant, les tâches interrompues sont marquées `interrupted` et les requêtes idempotentes en cours `outcome_unknown`. **Aucune modification réseau n'est relancée automatiquement** : vérifiez l'état des équipements.

## Linux (systemd)

Le mode service Windows n'existe que sous Windows. Sous Linux, utilisez `--headless` :

```ini
[Unit]
Description=NetTools
After=network-online.target

[Service]
User=nettools
ExecStart=/opt/nettools/NetTools --headless --data-dir /var/lib/nettools
Restart=on-failure
RestartSec=30
KillSignal=SIGTERM
TimeoutStopSec=40

[Install]
WantedBy=multi-user.target
```

Sous Linux, les secrets sont chiffrés avec la clé fournie par la variable `NETTOOLS_SECRET_KEY` : définissez-la (par exemple avec `Environment=` ou un fichier `EnvironmentFile=` lisible uniquement par `nettools`).

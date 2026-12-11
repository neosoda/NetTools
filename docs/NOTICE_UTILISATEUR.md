# NetTools : notice rapide pour l'utilisateur

Cette notice couvre l'installation, la vérification de l'exécutable, le service Windows et PowerShell. Le manuel complet des fonctions (profils, inventaire, sauvegardes, audit, playbooks, planificateur) est dans [NOTICE.md](../NOTICE.md) ; la présentation est dans le [README](../README.md).

## 1. Installer

Prérequis : Windows 10/11 64 bits avec Microsoft Edge WebView2 Runtime (généralement déjà présent).

1. Ouvrez la [dernière version](https://github.com/neosoda/NetTools/releases/latest).
2. Téléchargez `NetTools-<version>.exe` et `NetTools-<version>.exe.sha256`, dans le même dossier.
3. Vérifiez l'empreinte SHA-256 dans PowerShell :

```powershell
$exe = Get-ChildItem -File .\NetTools-*.exe | Select-Object -First 1
(Get-FileHash -LiteralPath $exe.FullName -Algorithm SHA256).Hash
Get-Content -LiteralPath "$($exe.FullName).sha256"
```

Les deux valeurs doivent être identiques (ignorez la casse). Si elles diffèrent, ne lancez pas le fichier. Une empreinte identique prouve l'intégrité du téléchargement, pas sa provenance : téléchargez uniquement depuis la page officielle.

4. Lancez l'exécutable, puis ouvrez **Paramètres** pour créer vos profils d'accès et choisir le dossier de sauvegarde.

## 2. Utiliser l'application

Mode bureau : l'application embarque son moteur (planificateur, sauvegardes, audits). Les données sont dans `%APPDATA%\NetTools`. Voir [NOTICE.md](../NOTICE.md) pour chaque module.

## 3. Service Windows (optionnel)

Le service fait tourner le moteur sans session ouverte (tâches planifiées, API REST et MCP). Dans une console PowerShell **administrateur**, après avoir placé l'exécutable dans un dossier protégé (par exemple `C:\Program Files\NetTools`) :

```powershell
.\NetTools.exe --service install   # affiche une clé d'administration une seule fois : conservez-la
.\NetTools.exe --service start
.\NetTools.exe --service status
```

- Données du service : `%ProgramData%\NetTools` ; API locale sur `127.0.0.1:8742`, désactivée par défaut, TLS exigé pour un accès distant.
- Une fois le service démarré, l'interface s'y connecte (clé d'administration demandée une fois) au lieu de lancer un second moteur.
- Reprendre vos données de l'application de bureau, NetTools fermé, console ouverte avec le compte qui l'utilisait :

```powershell
.\NetTools.exe --service install --import-from "$env:APPDATA\NetTools"
```

- Arrêt et désinstallation (les données sont conservées) : `--service stop`, `--service uninstall`.
- Après un arrêt brutal, les tâches interrompues sont signalées et rien n'est relancé automatiquement : vérifiez l'état des équipements.

Détails (options, compte de service, supervision) : [api/SERVICE.md](api/SERVICE.md).

## 4. En cas de problème

- Journaux : dossier de données, sous-dossier `logs\` ; l'onglet **API › Diagnostic** lance un autodiagnostic.
- Consultez [SUPPORT.md](../SUPPORT.md) et la section Dépannage de [NOTICE.md](../NOTICE.md).
- Vulnérabilité : [SECURITY.md](../SECURITY.md).

# NetTools v1.8.0 — Notes de release

Version de NetTools pour Windows 10 et 11 x64.

## Nouveautés

- **Export multi-format de l'inventaire et du scan réseau** : depuis les pages Inventaire et Scan réseau, choisissez le format d'export souhaité — **JSON**, **CSV** ou **Excel (XLSX)** — via un sélecteur dédié à côté du bouton d'export. L'export Excel conserve la mise en forme existante (en-têtes stylisés, lignes alternées, panneau figé, feuille de résumé pour le scan).

## Installation

Téléchargez `NetTools-1.8.0.exe` et le fichier `.sha256` joint à la release. Aucun installateur n'est nécessaire.

**Prérequis** : Windows 10/11 x64 et Microsoft Edge WebView2 Runtime.

Vérifiez l'empreinte :

```powershell
Get-FileHash .\NetTools-1.8.0.exe -Algorithm SHA256
Get-Content .\NetTools-1.8.0.exe.sha256
```

Les données utilisateur restent stockées sous `%APPDATA%\NetTools`. Les groupes, profils et inventaires existants sont conservés.

## Sécurité et limites

Les playbooks peuvent exécuter des commandes sur les équipements. Les audits et sauvegardes ne remplacent pas la validation sur les matériels réels et autorisés. Le comportement de l'outil reste local, avec les limites documentées dans `SECURITY.md`.

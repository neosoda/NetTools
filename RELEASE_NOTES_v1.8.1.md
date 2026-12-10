# NetTools v1.8.1 — Notes de release

Version de maintenance de NetTools pour Windows 10 et 11 x64 : export sélectif de l'inventaire, mises à jour de sécurité et de dépendances.

## Inventaire

- Export JSON, CSV et Excel limité aux équipements cochés, qu'ils appartiennent à un ou plusieurs groupes.
- Sans sélection, le bouton « Exporter tout » conserve l'export complet de l'inventaire.
- Le bouton indique le nombre d'équipements sélectionnés.

## Sécurité et dépendances

- Mises à jour : `golang.org/x/crypto` 0.60.0, `golang.org/x/net` 0.63.0, `gosnmp` 1.47.0, `excelize` 2.11.1, Wails 2.17.1, `react-router` 8.5.1, React 19.3, TypeScript 7 ; toolchain Go 1.26.12.
- Corrige les vulnérabilités signalées par `govulncheck` (bibliothèque standard Go et `golang.org/x/net`) et par `npm audit` (`react-router`).

## Compatibilité SSH

`golang.org/x/crypto` ne prend plus en charge les clés d'hôte DSA (`ssh-dss`). Les équipements très anciens qui n'annoncent que ce type de clé d'hôte ne pourront plus être joints. Les échanges de clés et chiffrements hérités du produit (DH group1/14-sha1, CBC, 3DES) restent disponibles.

## Installation

Téléchargez `NetTools-1.8.1.exe` et le fichier `.sha256` joint à la release. Aucun installateur n'est nécessaire.

**Prérequis** : Windows 10/11 x64 et Microsoft Edge WebView2 Runtime.

Vérifiez l'empreinte :

```powershell
Get-FileHash .\NetTools-1.8.1.exe -Algorithm SHA256
Get-Content .\NetTools-1.8.1.exe.sha256
```

Les données utilisateur restent stockées sous `%APPDATA%\NetTools`. Les groupes, profils et inventaires existants sont conservés.

## Sécurité et limites

Les playbooks peuvent exécuter des commandes sur les équipements. Les audits et sauvegardes ne remplacent pas la validation sur les matériels réels et autorisés. Le comportement de l'outil reste local, avec les limites documentées dans `SECURITY.md`.

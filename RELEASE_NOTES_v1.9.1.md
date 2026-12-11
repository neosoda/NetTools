# NetTools v1.9.1 — Notes de release

Version corrective de NetTools pour Windows 10 et 11 x64.

## Correction

- **Plantage au lancement d'une découverte réseau** : l'émission des événements de progression vers l'interface s'appelait elle-même en boucle (v1.9.0), ce qui faisait planter l'EXE. Corrigé, avec un test de non-régression.

Aucun autre changement : les fonctions, l'API, le service Windows et les données sont identiques à la v1.9.0. Notes de la version précédente : [RELEASE_NOTES_v1.9.0.md](RELEASE_NOTES_v1.9.0.md).

## Installation

Téléchargez `NetTools-1.9.1.exe` et `NetTools-1.9.1.exe.sha256`, puis comparez l'empreinte :

```powershell
(Get-FileHash .\NetTools-1.9.1.exe -Algorithm SHA256).Hash
Get-Content .\NetTools-1.9.1.exe.sha256
```

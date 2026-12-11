# Changelog

Toutes les modifications notables de ce projet sont documentées dans ce fichier.

Le format est basé sur [Keep a Changelog](https://keepachangelog.com/fr/1.0.0/).

---

## [Non publié]

## [1.9.1] - 2026-12-11

### Corrigé

- Plantage de l'EXE au lancement d'une découverte réseau (récursion infinie dans l'émission des événements de l'interface).

## [1.9.0] - 2026-12-11

### Ajouts — autonomie et exploitation
- **Service Windows** : `NetTools.exe --service install|start|stop|status|uninstall`. Le service démarre automatiquement (démarrage différé) sous `NT AUTHORITY\LocalService`, se relance de façon contrôlée après incident (3 tentatives) et stocke ses données dans `%ProgramData%\NetTools` (ACL restreintes). La clé d'administration est affichée une seule fois. Voir [docs/api/SERVICE.md](docs/api/SERVICE.md).
- **Reprise des données de bureau dans le service** : `--service install --import-from %APPDATA%\NetTools` copie inventaire, identifiants, sauvegardes, playbooks, tâches planifiées et clés d'hôte ; les identifiants sont re-chiffrés par DPAPI pour le compte du service à son premier démarrage.
- **Un seul moteur par dossier de données** (verrou `engine.lock`) : l'interface, `--headless` et le service ne peuvent plus exécuter le planificateur en double. Un second `--headless` sort avec le code 3.
- **Interface connectée au moteur existant** : lancée pendant qu'un service ou un moteur headless tourne, l'interface le pilote via l'API (écran de connexion, clé conservée chiffrée, événements relayés en temps réel, indicateur dans la barre latérale) au lieu d'en démarrer un second. Le mode de bureau autonome est inchangé.
- **Persistance** : l'historique des tâches API, les clés d'idempotence et les confirmations sont enregistrés dans SQLite (WAL, `busy_timeout`, clés étrangères actives sur chaque connexion), avec une rétention configurable (`job_retention_days`, `job_retention_max`, `result_max_bytes`).
- **Reprise sûre** : après un arrêt brutal, les tâches en cours passent à `interrupted` et les requêtes idempotentes à `outcome_unknown` ; rien n'est relancé automatiquement. Arrêt propre sur Ctrl+C, arrêt du service ou fermeture : tâches annulées, planificateur arrêté, base fermée, verrou libéré.
- **Planificateur** : aucune exécution en chevauchement, et réservation atomique de chaque occurrence en base.
- **Supervision** : `GET /api/v1/engine` (mode, uptime, base, planificateur, tâches, approbations, clients récents), `GET /api/v1/metrics` (Prometheus), `GET /api/v1/health` indique le mode et l'état de la base (503 si dégradée).

### Ajouts — IA et MCP
- **Ressources MCP** (guide, état du moteur, inventaire, groupes, tâches, sauvegardes, approbations, modèles d'URI) et **prompts MCP** (diagnostic, audit, sauvegarde, changement contrôlé, analyse de tâche), soumis aux mêmes permissions que les outils.
- **Intentions** `observation` / `diagnostic` / `modification` sur chaque opération (catalogue et descriptions MCP).
- **Réponses économes** : résultats MCP en un seul bloc JSON compact, 50 éléments par défaut, projection `fields` sur les listes.
- Validation de l'en-tête `MCP-Protocol-Version`. Interopérabilité vérifiée sur le moteur réel avec Claude Code, Codex CLI, Gemini CLI, OpenCode (HTTP et stdio) et MCP Inspector.
- Configurations prêtes à l'emploi pour Claude Code, Claude Desktop, Codex CLI, Gemini CLI et OpenCode ([docs/api/CLIENTS_IA.md](docs/api/CLIENTS_IA.md)), générées aussi par la page API.

### Sécurité
- **Confirmation liée au contenu** : une opération destructive renvoie un jeton `ntc_…` à usage unique (15 min), lié à la clé, à l'opération, aux paramètres et aux cibles exactes. `confirm=true` ne suffit plus ; un jeton ne peut ni être rejoué ni servir pour d'autres équipements ou commandes.
- **Approbation humaine** par clé (`require_approval`) : les opérations destructives d'un agent IA attendent l'accord d'un administrateur (page API › Approbations ou `/api/v1/approvals`) ; aucune clé ne peut approuver ses propres demandes.
- **Vérification des clés d'hôte SSH** : mémorisation à la première connexion, refus si la clé change, approbation de l'empreinte exacte (page API › Diagnostic ou `/api/v1/ssh/host-keys`). Politiques `tofu` (défaut), `strict`, `off` ; exclusion individuelle des équipements anciens (`host_key_policy: legacy`).
- **Pas d'exfiltration d'identifiants** : sans `credentials:write`, impossible d'associer un identifiant, de changer l'adresse ou le port d'un équipement qui en utilise un, de désactiver la vérification de clé d'hôte ou d'importer des équipements avec identifiant.
- **Pas d'élévation de privilèges** : une clé ne peut créer qu'une clé de droits inférieurs ou égaux ; le flux d'événements ne montre à une clé non administratrice que ses propres tâches ; `tasks.cancel` et `tasks.stop_all` réservés à `api:admin`.
- **Secrets masqués** dans les sorties de commandes et du terminal, les comparaisons de sauvegardes, les fichiers journaux, les événements SSE et les entrées historisées (sauf `backups:raw`).
- **Sorties d'équipements non fiables** : séquences ANSI et caractères de contrôle supprimés ; avertissement anti-injection de prompt pour les agents MCP.
- Une redirection (`>`, `| redirect`, `| tee`, `| append`, `| save`…) n'est plus considérée comme une commande en lecture seule.
- Les requêtes de navigateur d'une autre origine sont refusées par l'API locale.
- **Périmètre réseau autorisé** (`allowed_networks`, page Paramètres) : l'API, MCP et les tâches planifiées ne peuvent viser que ces réseaux. Vide par défaut (aucune restriction).
- **Chemins de stockage protégés** : `backup_dir` modifiable par l'API uniquement avec `api:admin`, jamais vers un partage UNC, un chemin relatif ou un dossier système.
- **Netmiko** : la passerelle est épinglée sur la clé d'hôte SSH vérifiée par NetTools.

### Interface
- **Page API repensée** : état du moteur et clients connectés, tâches en direct et historique (filtre « interrompues »), approbations, clés (option « approbation requise »), générateur de configuration des clients IA, autodiagnostic et clés d'hôte SSH, audit, configuration, documentation interactive.

### Ajouts (API-first, depuis 1.8.1)
- **API REST et serveur MCP** : toutes les fonctions métier de NetTools sont pilotables par API (`/api/v1`) et par MCP (`/mcp`) avec le même moteur que l'interface. Fonctions incluses :
  - Contrat OpenAPI 3.1 et Swagger UI embarqué hors ligne.
  - Catalogue `/capabilities` pour les agents IA.
  - Tâches asynchrones avec progression SSE et annulation.
  - Simulation (`dry_run`) et confirmation obligatoire des opérations destructives.
  - Idempotence, pagination et recherche.

  Voir [docs/api](docs/api/README.md).
- **Sécurité de l'API** :
  - API désactivée par défaut et locale (`127.0.0.1`) ; TLS obligatoire pour un accès distant, avec liste de réseaux autorisés.
  - Clés révocables et expirables, stockées sous forme d'empreinte.
  - Scopes granulaires (profils lecture, opérateur, administrateur) et restriction par groupe d'équipements.
  - Secrets jamais renvoyés et sauvegardes masquées par défaut.
  - Audit de chaque action, limitation de débit et de concurrence, validation stricte des entrées.
- **Page API** dans l'application : activation, adresse et port, clés et permissions, requêtes et tâches API, journal d'audit, lien Swagger et exemples à copier.
- **Mode service** `--headless`, création de clé en ligne de commande (`--create-api-key`), passerelle MCP stdio (`--mcp-stdio`).
- Commutateurs SSH simulés (`tools/simswitch`) et exemples PowerShell, Python et cURL pour essayer l'API sans équipement réel.

### Maintenance
- Workflow GitHub Actions `release.yml` : publication automatique de la release Windows (exe versionné + SHA-256) lorsque la version de `wails.json` change sur `master`.
- CI : test de bout en bout du service Windows sur commutateurs simulés (import des données de bureau, LocalService, ACL, DPAPI, garde-fous, arrêt brutal et redémarrage automatique, démonstration PowerShell 5.1 et 7).
- Tests de non-régression : parité interface/API/MCP, migration depuis une base 1.8.1, périmètre réseau, chemins de stockage, épinglage Netmiko.
- Commutateur simulé enrichi : sortie piégée (`show logging`) et nouvelle clé d'hôte à chaque démarrage.

## [1.8.1] - 2026-12-10

### Corrections
- Export de l'inventaire limité aux équipements sélectionnés (un ou plusieurs groupes, ou sélection individuelle) en JSON, CSV et Excel. Sans sélection, l'export reste intégral.

### Sécurité et dépendances
- Mises à jour : `golang.org/x/crypto` 0.60.0, `golang.org/x/net` 0.63.0, `gosnmp` 1.47.0, `excelize` 2.11.1, Wails 2.17.1, `react-router` 8.5.1, TypeScript 7 ; toolchain Go 1.26.12 (correctif `net/http` GO-2026-6859).
- **Compatibilité SSH** : `golang.org/x/crypto` ne prend plus en charge les clés d'hôte DSA (`ssh-dss`). Les équipements très anciens qui n'annoncent que ce type de clé d'hôte ne pourront plus être joints ; les échanges de clés et chiffrements hérités du produit (DH group1/14-sha1, CBC, 3DES) restent disponibles.
- Dependabot : mises à jour mineures/correctives groupées, fusion automatique uniquement après réussite de tous les contrôles CI ; les mises à jour majeures et `golang.org/x/*` restent manuelles.

## [1.8.0] - 2026-12-06

### Ajouts
- **Export multi-format de l'inventaire et du scan réseau** : choix entre JSON, CSV et Excel (XLSX) depuis les pages Inventaire et Scan réseau.

### Documentation et contribution

- Préparation des releases Windows avec un nom d'exécutable versionné (`NetTools-<version>.exe`), déterminé depuis `wails.json`, et son empreinte SHA-256 ; documentation de téléchargement et packaging mise à jour.

- Migration proposée du code original sous Apache 2.0, avec conservation des attributions tierces.
- README et manuel réécrits autour du périmètre courant : inventaire persistant par défaut, audit fondé sur les preuves et recommandations consultatives.
- Guides de développement, architecture et support, notices HTML synchronisées et outils de génération hors ligne.
- Modèles GitHub, code de conduite, politique de sécurité et contrôles CI ajoutés.
- Commandes npm, Makefile et configuration Wails alignées sur l'installation verrouillée et les vérifications documentées.

### Sécurité et maintenance

- Intégration validée des mises à jour Dependabot : Wails 2.17, Vite 8 et plugin React 6, Lucide 1, bibliothèques Go et actions GitHub récentes. Les cibles navigateur de Vite 7 sont conservées explicitement.

- Toolchain Go et dépendances mises à jour dans la branche de migration ; détail et réserves dans `docs/OPEN_SOURCE_AUDIT.md`.
- Ancienne clé HMAC Sentinel retirée du suivi avec autorisation et déclarée compromise, sans réécriture d'historique ; rotation externe requise avant toute nouvelle signature.

Cette section décrit des modifications en préparation, sans annoncer une nouvelle release ni modifier les conditions des anciennes versions.

## [1.7.1] - 2026-11-03

### Améliorations
- Gestion des groupes depuis l'assignation multiple : création et sélection automatique du nouveau groupe, renommage, modification de la description, suppression confirmée et conservation des équipements dans « Non classés ».
- Préparation des fichiers Windows `NetTools-<version>.exe` et empreinte SHA-256 ; procédure locale complète de validation, compilation et publication GitHub sans Actions.
- Version Windows et version visible dans l'interface alignées sur 1.7.1.

## [1.7.0] - 2026-10-22

### Ajouts
- **Suivi en temps réel des playbooks** : barre de progression avec pourcentage réel, compteurs (traités, réussites, échecs, annulations, restants), affichage en direct de l'équipement (hostname, IP), de l'étape et de la commande SSH active.
- **Terminal en direct** : sortie de commandes en continu avec défilement automatique, pause intelligente en cas de consultation des messages précédents et bouton de reprise.
- **Récapitulatif détaillé d'exécution** : affichage accordéon par équipement avec durées, détail des étapes exécutées, codes retour et messages d'erreur.
- **Organisation de l'inventaire par groupes** : création, renommage, suppression de groupes personnalisés (sites, bâtiments, etc.), maintien automatique du groupe « Non classés », badges de comptage.
- **Sélection hiérarchique par groupes** : sélection/désélection globale et par groupe, support des états indéterminés (sélection partielle), action en lot « Assigner au groupe… », intégration du sélecteur hiérarchique dans les Playbooks, Sauvegardes et Audits.
- **Interruption des opérations longues** : bouton d'arrêt rouge visible en continu pendant les playbooks, sauvegardes et scans, avec transitions claires (« Arrêt demandé… », « Annulé par l'utilisateur »).
- **Contrôle d'exécution Go** : gestion thread-safe des annulations via `context.Context` (`CancelPlaybook`, `CancelBackup`, `CancelScan`, `StopAllTasks`), fermeture propre des sessions SSH, préservation des résultats partiels et absence de rollback destructif.

### Sécurité et données
- Persistance SQLite intégrale des groupes et compatibilité ascendante avec les imports/exports JSON existants.
- Les identifiants sensibles et secrets SSH/SNMP restent protégés via DPAPI et ne sont jamais exposés dans les événements d'avancement ni les logs.

## [1.6.0] - 2026-10-16

### Ajouts
- **Découverte SNMP** : ciblage CIDR, plages et listes d'adresses avec validation, déduplication et plafond de 1 024 cibles ; import TXT/CSV et restitution distincte des réponses et absences de réponse.
- **Inventaire** : persistance SQLite, fusion des imports, déduplication et conservation des métadonnées de découverte.
- **Audit de conformité** : conclusions explicites `conforme`, `non conforme`, `non applicable`, `indéterminé` et `erreur`, accompagnées de preuves contextualisées et d'un score limité aux contrôles évaluables.

### Changements
- Retrait des modules Port Tracker / utilisation des ports et Topologie du produit public.
- Le catalogue d'audit est recentré sur des contrôles génériques et constructeur vérifiables (Cisco, Aruba, AlliedWare Plus, Huawei et Fortinet). Les règles historiques livrées qui portaient des hypothèses de déploiement sont désactivées, sans suppression des données ni des règles créées par l'utilisateur.
- Les recommandations d'audit sont consultatives : NetTools ne génère ni n'exécute de script de remédiation.
- L'audit utilise la dernière sauvegarde et refuse de conclure si elle est absente, `suspect` ou `failed`.

### Sécurité
- Les preuves et recommandations d'audit masquent les éléments de configuration sensibles.
- Les dépendances npm auditées ne signalent aucune vulnérabilité au moment de cette release.

### Validation
- Tests ciblés Go, vérification TypeScript, build frontend et compilation Wails Windows de production.
- Aucun scan réseau ni connexion SSH n'a été exécuté pendant la préparation de cette release.

## [1.5.2] - 2026-10-14

### Corrigé
- **Backups Allied Telesis** : passage au mode privilégié `#` par `enable` dans le repli interactif lorsqu'une session démarre au prompt `>` ; erreur explicite si ce passage est refusé ou nécessite une authentification supplémentaire.
- **Lecture SSH** : réponse délimitée par commande, prompt appris pour les backups, suppression des fins prématurées sur marqueur ou silence et traitement des fermetures de canal.
- **Pagination Allied** : prise en charge de `--More--`, `<cr>` et `Press any key` en dernière ligne de terminal ; un acquittement par occurrence, sans réagir aux tokens contenus dans les lignes de configuration.
- **Erreurs SSH** : propagation des erreurs d'écriture, annulations et limites ; attente exec bornée ; traitement d'une fermeture propre sans statut distant ; erreurs CLI détectées avant nettoyage.
- **Sortie terminal** : conservation des séparateurs CR-only et reconnaissance des prompts après nettoyage ANSI.

### Ajouts
- Diagnostics de récupération corrélés par backup, sans secrets ni contenu de configuration.
- Analyse de l'historique SSH, tests de non-régression et utilitaire isolé de diagnostic en lecture seule.

### Validation
- Tests Go, contrôles statiques et compilation Windows de production.
- Récupération SSH vérifiée sur deux switches Allied, avec exec et le repli interactif corrigé. Ces essais ne valident pas tous les modèles/firmwares ni tous les échecs historiques.

---

## [1.5.1] - 2026-10-11

### Ajouts
- **Port Tracker** :
  - Mapping équipement (Hostname / IP) enrichi sur chaque port avec colonne dédiée dans le tableau.
  - Filtre interactif par commutateur / switch pour isoler rapidement les interfaces.
  - Export CSV complet au format UTF-8 avec BOM (RFC 4180) pour ouverture directe dans Excel.
- **Gestion des Backups** :
  - Cartes métriques récapitulatives d'état (Total, Succès, Échecs, Dernier backup).
  - Indicateur visuel d'intégrité SHA256 avec infobulle du hash sur chaque sauvegarde.
  - Bouton d'export d'archive ZIP vérifiée (`ExportBackupsZip`).
- **SNMPv3 USM** :
  - Bouton « Tester » sur chaque profil d'identification SNMP configuré dans les Paramètres.
  - Modal interactif de diagnostic en direct avec test de connectivité et rapport détaillé (`TestSNMPHostWithCredential`).

---

## [1.5.0] - 2026-08-29

### Ajouts
- **Module Port Tracker** : suivi historique de l'utilisation des ports (Last UP, Last DOWN).
- **Classification et Score de confiance** pour l'identification des ports libres.
- **Enrichissement FDB et LLDP** pour fiabiliser la détection d'infrastructure.
- **Job scheduler `port_scan`** dédié à la mise à jour de l'historique des ports.
- **Page Interface UI** pour visualiser, filtrer et rechercher dans le statut des ports.

---

## [1.4.1] - 2026-07-26

### Sécurité
- Mise à jour des dépendances Go signalées par Dependabot
- Migration vers React 19 et React Router 8 pour supprimer les alertes npm
- Compilation imposée avec Go 1.26.5 afin d'intégrer les correctifs de sécurité de la bibliothèque standard
- Mise à jour de `golang.org/x/text` vers la version corrigée

### Changements
- Prérequis de développement alignés sur Go 1.26.5 et Node.js 22.22
- Résolution TypeScript modernisée pour les exports de modules utilisés par Vite

---

## [1.4.0] - 2026-07-26

### Ajouts
- **SNMPv3 USM complet** avec les niveaux `noAuthNoPriv`, `authNoPriv` et `authPriv`
- Authentification MD5, SHA-1, SHA-224, SHA-256, SHA-384 et SHA-512
- Chiffrement DES, AES-128, AES-192 et AES-256, variantes Blumenthal et Reeder
- Diagnostic SNMP ciblé utilisant le credential global actif
- Tests unitaires de validation des niveaux et protocoles SNMPv3

### Changements
- Configuration USM centralisée pour le scan, la collecte de métadonnées et LLDP
- Chargement systématique des secrets SNMPv3 chiffrés depuis le credential actif
- Interface des credentials enrichie avec le choix explicite du niveau de sécurité
- Validation du nom utilisateur et des phrases secrètes SNMPv3

### Corrigé
- Le scan et LLDP ne forcent plus systématiquement le niveau `authPriv`
- Le collecteur SNMP configure désormais correctement les paramètres USM
- Le diagnostic ciblé respecte maintenant la version SNMP demandée

---

## [1.3.2] - 2026-04-29

### Ajouts
- **Inventaire stateless** : aucune persistance implicite, import/export JSON explicites
- **Auto-activation des credentials** : nouveau credential complet activé automatiquement
- **Badge "ACTIF"** visible dans la liste des credentials (Paramètres)
- **Vue Split refonte** dans le comparateur : scroll synchronisé côte à côte

### Changements
- **Diff sémantique** : appariement delete+insert → ligne `changed` (ambre)
- **Code couleur enrichi** : 🟢 insertion · 🔴 suppression · 🟡 modification · gris neutre
- **Filtre "Diff only"** : masque les lignes inchangées dans les deux modes
- **Toggle Split/Unifié** dans la barre d'options du comparateur
- **Stats diff enrichies** : +ajouts / −suppressions / ~modifiés / =inchangés
- Suppression du credential actif : réinitialisation propre de la sélection

### Corrigé
- Nettoyage approprié du credential actif lors de la suppression

---

## [1.3.1] - 2026-04-15

### Ajouts
- **Terminal SSH persistant** dans les backups et playbooks
- **Smart Syntax Agent** : auto-correction intelligente des commandes (ex: `vlan database`)
- Support **AlliedWare Plus** avec syntaxe adaptée

### Changements
- Amélioration de la fiabilité du socle avant audit

---

## [1.3.0] - 2026-03-31

### Ajouts
- **Logo NetTools** intégré dans la barre latérale de l'application
- **Icône ICO** haute résolution (6 tailles : 16, 32, 48, 64, 128, 256px)
- **Types TypeScript** centralisés dans `frontend/src/types/models.ts`

### Changements
- Rebranding complet : **NetworkTools → NetTools**
- Module Go renommé : `networktools` → `nettools`
- Répertoire de données : `%APPDATA%\NetTools\`
- Variable d'environnement : `NETWORKTOOLS_SECRET_KEY` → `NETTOOLS_SECRET_KEY`
- Binaire de sortie : `NetTools.exe`
- Communauté SNMP par défaut : `TICE` → `public`
- Placeholders IP génériques : `10.113.76.x` → `192.168.1.x`
- Règles d'audit généralisées (syslog, NTP, SNMP, RADIUS)
- README redesigné avec logo, badges et structure moderne

### Corrigé
- Suppression de toutes les références internes spécifiques
- Nommage cohérent dans l'ensemble du projet

---

## [1.2.0] - 2025-12-01

### Ajouts
- **Topologie réseau LLDP** : collecte réelle des voisins LLDP via SNMP
- **Tooltips** sur les contrôles de filtre du comparateur
- **Tooltips** sur les options du comparateur de configurations
- Tests unitaires pour diff comparator, SNMP vendor parser, topology builder et logger
- **Toast notifications** remplaçant les alertes navigateur
- **Confirmations de suppression** sur les équipements et credentials de l'inventaire
- **Makefile** pour les tâches courantes de développement
- **Configuration golangci-lint**
- **Arêtes de topologie basées sur les sous-réseaux** avec sélection heuristique du nœud racine
- **Nettoyage de la rétention des logs** pour les anciens fichiers
- **Validation des entrées** pour les plages CIDR, adresses IP et patterns regex des règles d'audit
- **Mode comparaison de backups** dans la page diff
- **Page Inventaire** ajoutée à la navigation
- **WindowTitleSync** pour les mises à jour dynamiques du titre de fenêtre
- **Champs SNMPv3** (protocoles auth/priv et clés) dans les paramètres
- **Scan SNMP renforcé** avec validation et utilisation des credentials SNMPv3

### Corrigé
- Erreurs `json.Unmarshal` silencieuses dans le scheduler et l'app
- Lookup N+1 dans les callbacks de backup (maintenant O(1) avec map IP)
- Gestion des erreurs DB manquante dans la persistance des résultats d'audit
- Race condition du mode "once" du scheduler (fallback +2min)
- Erreur de format `fmt.Sprintf` dans le CSS HTML du diff (`width:100%`)
- Index GORM sur `Backup.CreatedAt` et `AuditLog.CreatedAt`

### Changements
- Sortie d'erreur dans main.go via `os.Stderr` au lieu de `println`
- Le fallback secret avertit sur stderr lors de l'utilisation de la clé dérivée du hostname

---

## [1.1.0] - 2025-10-15

### Ajouts
- **Planificateur** avec interface calendrier + horloge
- **Page Journaux** avec lecteur de fichiers `.log` mensuels
- **Terminal SSH temps réel** dans les playbooks et les backups
- **Export ZIP** des sauvegardes
- **4 templates de playbooks** prêts à l'emploi

### Corrigé
- Stabilité du pool de workers SSH
- Gestion des connexions SSH interactive vs exec

---

## [1.0.0] - 2025-08-01

### Ajouts
- Scan SNMP v2c/v3 par plage CIDR
- Backup SSH multi-vendor (Cisco, Aruba, HP, Huawei, Fortinet)
- Audit de conformité avec règles configurables
- Comparateur de configurations avec export HTML
- Playbooks SSH YAML
- Topologie réseau (ReactFlow)
- Inventaire CRUD
- Chiffrement DPAPI / AES-256-GCM des credentials
- Export Excel des résultats de scan

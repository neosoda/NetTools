-- Base de données NetTools 1.8.1 (données fictives) produite par le code du tag v1.8.1.
-- Utilisée par TestMigrationFrom181. Identifiants chiffrés avec NETTOOLS_SECRET_KEY=fixture.
BEGIN TRANSACTION;
CREATE TABLE `audit_logs` (`id` text,`action` text NOT NULL,`entity_type` text,`entity_id` text,`details` text,`status` text,`duration_ms` integer,`created_at` datetime,PRIMARY KEY (`id`));
INSERT INTO "audit_logs" VALUES('log-1','device_created','device','dev-sw1','','success',0,'2026-09-01 08:00:00+00:00');
CREATE TABLE `audit_results` (`id` text,`device_id` text,`rule_id` text,`rule_name` text,`passed` numeric,`status` text,`category` text,`expected` text,`risk` text,`details` text,`evidence` text,`severity` text,`remediation` text,`created_at` datetime,PRIMARY KEY (`id`));
CREATE TABLE `audit_rules` (`id` text,`name` text NOT NULL,`description` text,`category` text,`risk` text,`pattern` text NOT NULL,`must_match` numeric,`vendor` text,`severity` text,`remediation` text,`enabled` numeric DEFAULT true,`created_at` datetime,PRIMARY KEY (`id`));
INSERT INTO "audit_rules" VALUES('generic-default-snmp-community','Communauté SNMP par défaut interdite','La configuration ne doit pas utiliser les communautés SNMP par défaut public ou private.','Sécurité des accès','Une communauté par défaut facilite l’accès non autorisé aux informations de supervision.','^\s*(?:snmp-server|snmp-agent).*community\s+(?:public|private)\b',0,'','high','Remplacer la communauté par une valeur gérée de manière sécurisée et restreindre les sources autorisées.',1,'2026-12-11 13:35:00.888265009+00:00');
INSERT INTO "audit_rules" VALUES('cisco-telnet-vty','Cisco : Telnet interdit sur les lignes VTY','Les lignes VTY ne doivent pas autoriser Telnet.','Sécurité des accès','Telnet transmet les identifiants et les sessions en clair.','^\s*transport input .*\btelnet\b',0,'cisco','critical','Vérifier la politique d’administration distante puis limiter les lignes VTY à SSH.',1,'2026-12-11 13:35:00.888925037+00:00');
INSERT INTO "audit_rules" VALUES('cisco-http-server','Cisco : serveur HTTP non chiffré interdit','Le serveur HTTP Cisco ne doit pas être activé sans chiffrement.','Services réseau','Une interface HTTP d’administration expose des identifiants en clair.','^\s*ip http server\b',0,'cisco','high','Désactiver HTTP ou basculer vers HTTPS selon la politique d’administration validée.',1,'2026-12-11 13:35:00.889494775+00:00');
INSERT INTO "audit_rules" VALUES('aruba-web-management-disabled','Aruba AOS-S : administration Web désactivée','La configuration doit apporter une preuve explicite de désactivation de l’administration Web.','Services réseau','Une interface Web non maîtrisée accroît la surface d’administration.','^\s*no web-management\b',1,'aruba','medium','Vérifier la politique d’administration Web et documenter la configuration retenue.',1,'2026-12-11 13:35:00.890047094+00:00');
INSERT INTO "audit_rules" VALUES('allied-telnet-disabled','AlliedWare Plus : Telnet désactivé','La configuration doit apporter une preuve explicite de désactivation de Telnet.','Sécurité des accès','Telnet expose les sessions d’administration en clair.','^\s*no service telnet\b',1,'allied','high','Vérifier la syntaxe correspondant à la version AlliedWare Plus et la politique SSH.',1,'2026-12-11 13:35:00.89062858+00:00');
INSERT INTO "audit_rules" VALUES('huawei-telnet-disabled','Huawei : Telnet désactivé','La configuration doit apporter une preuve explicite de désactivation du serveur Telnet.','Sécurité des accès','Telnet ne protège pas les identifiants ni les commandes d’administration.','^\s*undo telnet server enable\b',1,'huawei','high','Vérifier la politique d’accès distante et la configuration SSH/Stelnet applicable.',1,'2026-12-11 13:35:00.891140215+00:00');
INSERT INTO "audit_rules" VALUES('fortinet-telnet-disabled','Fortinet : Telnet d’administration désactivé','La configuration doit apporter une preuve explicite de désactivation de Telnet pour l’administration.','Sécurité des accès','Telnet expose les identifiants et les sessions d’administration en clair.','^\s*set admin-telnet disable\b',1,'fortinet','high','Vérifier les accès d’administration autorisés dans la configuration système Fortinet.',1,'2026-12-11 13:35:00.891682332+00:00');
INSERT INTO "audit_rules" VALUES('rule-custom','Règle maison','','','','service password-encryption',1,'','medium','',1,'2026-09-01 08:00:00+00:00');
CREATE TABLE `backups` (`id` text,`device_id` text NOT NULL,`config_type` text,`file_path` text,`file_size_bytes` integer,`sha256_hash` text,`status` text,`duration_ms` integer,`error_message` text,`created_at` datetime,PRIMARY KEY (`id`));
INSERT INTO "backups" VALUES('bak-1','dev-sw1','running','',0,'','failed',0,'fixture','2026-09-01 08:00:00+00:00');
CREATE TABLE `credentials` (`id` text,`name` text NOT NULL,`username` text,`password_enc` blob,`private_key_enc` blob,`snmp_community_enc` blob,`snmp_auth_enc` blob,`snmp_priv_enc` blob,`snmp_version` text,`snmp_auth_protocol` text,`snmp_priv_protocol` text,`snmp_username` text,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`));
INSERT INTO "credentials" VALUES('cred-lab','Lab SSH','netops',X'4551753066684A6C44484C324F4F79684C4E73377470615866344F37745031704E33746E6A62326A3568696375386567345751316D7A4C68524E6F3D',NULL,X'726A7A716A716A4F394F676E666B6C6F492F4551474A626A6247796679486A78623139456573342B6A7A6437553230743458436D6170722F31656B31',NULL,NULL,'v2c','','','','2026-09-01 08:00:00+00:00','2026-09-01 08:00:00+00:00');
CREATE TABLE `device_groups` (`id` text,`name` text NOT NULL,`description` text,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`));
INSERT INTO "device_groups" VALUES('grp-lab','Lab','Groupe de test','2026-09-01 08:00:00+00:00','2026-09-01 08:00:00+00:00');
CREATE TABLE `devices` (`id` text,`ip` text NOT NULL,`hostname` text,`vendor` text,`model` text,`os_version` text,`location` text,`contact` text,`uptime_seconds` integer,`mac_address` text,`serial_number` text,`tags` text,`snmp_version` text,`snmp_port` integer DEFAULT 161,`ssh_port` integer DEFAULT 22,`credential_id` text,`description` text,`group_id` text,`group_name` text,`last_seen_at` datetime,`last_connectivity_check_at` datetime,`connectivity_status` text,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`));
INSERT INTO "devices" VALUES('dev-sw1','127.0.0.1','SW-LAB-1','cisco','','','','',0,'','','','',161,22,'cred-lab','','grp-lab','Lab',NULL,NULL,'reachable','2026-09-01 08:00:00+00:00','2026-09-01 08:00:00+00:00');
INSERT INTO "devices" VALUES('dev-sw2','192.0.2.20','SW-LAB-2','aruba','','','','',0,'','','','',161,22,'','','','',NULL,NULL,'','2026-09-01 08:00:00+00:00','2026-09-01 08:00:00+00:00');
CREATE TABLE `playbook_executions` (`id` text,`playbook_id` text,`device_id` text,`status` text,`output` text,`duration_ms` integer,`created_at` datetime,PRIMARY KEY (`id`));
CREATE TABLE `playbooks` (`id` text,`name` text NOT NULL,`description` text,`content` text NOT NULL,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`));
INSERT INTO "playbooks" VALUES('pb-ntp','NTP','','name: NTP
steps:
  - name: ntp
    command: ntp server 192.0.2.123
','2026-09-01 08:00:00+00:00','2026-09-01 08:00:00+00:00');
CREATE TABLE `scheduled_jobs` (`id` text,`name` text NOT NULL,`job_type` text,`cron_expression` text NOT NULL,`payload` text,`enabled` numeric DEFAULT true,`last_run_at` datetime,`last_status` text,`created_at` datetime,`updated_at` datetime,PRIMARY KEY (`id`));
INSERT INTO "scheduled_jobs" VALUES('job-nightly','Sauvegarde nocturne','backup','0 30 2 * * *','{"device_ids":["dev-sw1"],"config_type":"running"}',1,NULL,'','2026-09-01 08:00:00+00:00','2026-09-01 08:00:00+00:00');
CREATE TABLE `schema_migrations` (`version` integer PRIMARY KEY AUTOINCREMENT,`applied_at` datetime);
INSERT INTO "schema_migrations" VALUES(3,'2026-12-11 13:35:00.892120388+00:00');
CREATE INDEX `idx_devices_group_id` ON `devices`(`group_id`);
CREATE UNIQUE INDEX `idx_devices_ip` ON `devices`(`ip`);
CREATE UNIQUE INDEX `idx_device_groups_name` ON `device_groups`(`name`);
CREATE INDEX `idx_backups_created_at` ON `backups`(`created_at`);
CREATE INDEX `idx_backups_device_id` ON `backups`(`device_id`);
CREATE INDEX `idx_audit_logs_created_at` ON `audit_logs`(`created_at`);
CREATE INDEX `idx_audit_results_device_id` ON `audit_results`(`device_id`);
CREATE INDEX `idx_playbook_executions_device_id` ON `playbook_executions`(`device_id`);
CREATE INDEX `idx_playbook_executions_playbook_id` ON `playbook_executions`(`playbook_id`);
COMMIT;

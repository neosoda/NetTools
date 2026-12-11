package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"nettools/internal/db"
	"nettools/internal/db/models"
	"nettools/internal/enginelock"
	"nettools/internal/logger"
	"nettools/internal/secret"

	"gorm.io/gorm"
)

// ImportReport summarizes the transfer of a desktop data folder to the
// engine of the Windows service.
type ImportReport struct {
	Devices     int64    `json:"devices"`
	Credentials int      `json:"credentials"`
	Backups     int      `json:"backups"`
	Warnings    []string `json:"warnings,omitempty"`
}

// importEngineData copies the data of a desktop installation (inventory,
// groups, credentials, backups, playbooks, schedules, API keys, SSH host
// keys) into an empty engine data folder. It runs under the account that
// owns the desktop data: credentials are decrypted with its keys and
// re-encrypted in the transfer format, which the target engine re-encrypts
// for its own account on its next start. Both engines must be stopped.
func importEngineData(from, to string) (ImportReport, error) {
	var rep ImportReport
	from, _ = filepath.Abs(from)
	to, _ = filepath.Abs(to)
	if from == to {
		return rep, errors.New("les dossiers source et cible sont identiques")
	}
	if _, err := os.Stat(filepath.Join(from, "nettools.db")); err != nil {
		return rep, fmt.Errorf("aucune base NetTools dans %s", from)
	}
	for _, dir := range []string{from, to} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return rep, err
		}
		l, err := enginelock.Acquire(dir, enginelock.Info{Mode: "import"})
		if err != nil {
			return rep, fmt.Errorf("%s : %w (fermez NetTools et arrêtez le service avant l'import)", dir, err)
		}
		defer l.Release()
	}
	target := filepath.Join(to, "nettools.db")
	if _, err := os.Stat(target); err == nil {
		tdb, err := db.OpenExisting(to)
		if err != nil {
			return rep, err
		}
		var devices, creds int64
		tdb.Model(&models.Device{}).Count(&devices)
		tdb.Model(&models.Credential{}).Count(&creds)
		closeGorm(tdb)
		if devices+creds > 0 {
			return rep, fmt.Errorf("le dossier %s contient déjà un inventaire ou des identifiants : import refusé", to)
		}
		for _, suffix := range []string{"", "-wal", "-shm"} {
			_ = os.Remove(target + suffix)
		}
	}

	src, err := db.OpenExisting(from)
	if err != nil {
		return rep, err
	}
	// VACUUM INTO writes a consistent copy, including the WAL content.
	err = src.Exec("VACUUM INTO ?", target).Error
	closeGorm(src)
	if err != nil {
		return rep, fmt.Errorf("copie de la base : %w", err)
	}
	dst, err := db.OpenExisting(to)
	if err != nil {
		return rep, err
	}
	defer closeGorm(dst)

	if err := transferCredentials(dst, &rep); err != nil {
		closeGorm(dst)
		for _, suffix := range []string{"", "-wal", "-shm"} {
			_ = os.Remove(target + suffix)
		}
		return rep, err
	}
	copyBackupFiles(dst, filepath.Join(to, "backups"), &rep)
	dst.Model(&models.Device{}).Count(&rep.Devices)
	copySettings(from, to, &rep)
	return rep, nil
}

func closeGorm(g *gorm.DB) {
	if sqlDB, err := g.DB(); err == nil {
		_ = sqlDB.Close()
	}
}

func transferCredentials(g *gorm.DB, rep *ImportReport) error {
	sm := secret.New()
	var creds []models.Credential
	if err := g.Find(&creds).Error; err != nil {
		return err
	}
	for _, c := range creds {
		fields := map[string][]byte{"password_enc": c.PasswordEnc, "private_key_enc": c.PrivateKeyEnc,
			"snmp_community_enc": c.SNMPCommunityEnc, "snmp_auth_enc": c.SNMPAuthEnc, "snmp_priv_enc": c.SNMPPrivEnc}
		updates := map[string]any{}
		for col, enc := range fields {
			if len(enc) == 0 || sm.NeedsRewrap(enc) {
				continue
			}
			plain, err := sm.Decrypt(enc)
			if err != nil {
				return fmt.Errorf("identifiant « %s » illisible pour ce compte Windows : lancez l'import depuis la session qui a créé ces identifiants", c.Name)
			}
			moved, err := sm.EncryptForTransfer(plain)
			if err != nil {
				return err
			}
			updates[col] = moved
		}
		if len(updates) > 0 {
			if err := g.Model(&models.Credential{}).Where("id = ?", c.ID).Updates(updates).Error; err != nil {
				return err
			}
		}
		rep.Credentials++
	}
	return nil
}

// copyBackupFiles brings configuration backups into the engine folder: the
// service account cannot read the user's profile.
func copyBackupFiles(g *gorm.DB, dir string, rep *ImportReport) {
	var backups []models.Backup
	g.Where("file_path <> ''").Find(&backups)
	for _, b := range backups {
		dest := filepath.Join(dir, filepath.Base(b.FilePath))
		if err := copyFile(b.FilePath, dest); err != nil {
			rep.Warnings = append(rep.Warnings, fmt.Sprintf("sauvegarde %s non copiée : %v", filepath.Base(b.FilePath), err))
			continue
		}
		g.Model(&models.Backup{}).Where("id = ?", b.ID).Update("file_path", dest)
		rep.Backups++
	}
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// copySettings keeps the preferences but lets the engine use its own backup
// folder (the desktop one is usually in the user's profile).
func copySettings(from, to string, rep *ImportReport) {
	data, err := os.ReadFile(filepath.Join(from, "settings.json"))
	if err != nil {
		return
	}
	var s AppSettings
	if json.Unmarshal(data, &s) != nil {
		rep.Warnings = append(rep.Warnings, "settings.json illisible : paramètres par défaut")
		return
	}
	s.BackupDir = ""
	out, _ := json.MarshalIndent(s, "", "  ")
	if err := os.WriteFile(filepath.Join(to, "settings.json"), out, 0o600); err != nil {
		rep.Warnings = append(rep.Warnings, "paramètres non copiés : "+err.Error())
	}
}

// rewrapSecrets re-encrypts, for the current account, the credentials handed
// over in the transfer format (import into the Windows service).
func (a *App) rewrapSecrets() {
	var creds []models.Credential
	if err := db.DB.Find(&creds).Error; err != nil {
		return
	}
	n := 0
	for _, c := range creds {
		fields := map[string][]byte{"password_enc": c.PasswordEnc, "private_key_enc": c.PrivateKeyEnc,
			"snmp_community_enc": c.SNMPCommunityEnc, "snmp_auth_enc": c.SNMPAuthEnc, "snmp_priv_enc": c.SNMPPrivEnc}
		updates := map[string]any{}
		for col, enc := range fields {
			if !a.secretMgr.NeedsRewrap(enc) {
				continue
			}
			plain, err := a.secretMgr.Decrypt(enc)
			if err != nil {
				logger.Error(fmt.Sprintf("identifiant %s : re-chiffrement impossible", c.Name), err)
				continue
			}
			if updates[col], err = a.secretMgr.Encrypt(plain); err != nil {
				delete(updates, col)
			}
		}
		if len(updates) > 0 && db.DB.Model(&models.Credential{}).Where("id = ?", c.ID).Updates(updates).Error == nil {
			n++
		}
	}
	if n > 0 {
		logger.Info(fmt.Sprintf("identifiants importés re-chiffrés pour le compte du moteur : %d", n))
	}
}

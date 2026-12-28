package app

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/hawawa4/eirin/internal/store"
)

const (
	autoBackupInterval = 30 * time.Minute
	// autoBackupKeep is how long automatic backups are kept. The newest one is
	// kept however old it is.
	autoBackupKeep = 48 * time.Hour
)

// BackupDatabase writes a consistent copy of the SQLite database (including
// changes still in the WAL) to the same directory, e.g.
// prefs_manual_2026-06-05T153000.db. Unlike the automatic backups, it is never
// deleted by Eirin. Returns the backup path.
func (a *App) BackupDatabase() (string, error) {
	return a.backupTo(store.ManualBackupPath)
}

// backupTo backs up the database to the path name gives it, then deletes the
// automatic backups that are too old.
func (a *App) backupTo(name func(dbPath string, t time.Time) string) (string, error) {
	if err := a.requireWritable(); err != nil {
		return "", err
	}
	st := a.store()
	if st == nil {
		return "", fmt.Errorf("store not initialised")
	}
	dst := name(st.DBPath(), time.Now())
	if err := st.Backup(dst); err != nil {
		return "", fmt.Errorf("backup: %w", err)
	}
	a.pruneBackups()
	return dst, nil
}

// pruneBackups deletes old automatic backups. Failures are only logged: they
// must not stop backups.
func (a *App) pruneBackups() {
	if a.requireWritable() != nil || a.store() == nil {
		return
	}
	deleted, err := store.PruneBackups(a.store().DBPath(), time.Now(), autoBackupKeep)
	if err != nil {
		slog.Warn("auto-backup: could not delete old backups", "err", err)
	}
	if len(deleted) > 0 {
		slog.Info("auto-backup: deleted old backups", "count", len(deleted))
	}
}

// autoBackup makes the automatic backups, skipping those that would be
// identical to the previous one.
type autoBackup struct {
	app       *App
	done      bool  // a backup was made since the app started
	lastCount int64 // store change count at that backup
}

// run backs up the database if it changed since the last run (or if this is
// the first one). It returns the backup's path, empty when skipped.
func (b *autoBackup) run() (string, error) {
	st := b.app.store()
	if st == nil {
		return "", fmt.Errorf("store not initialised")
	}
	// Read before copying: a write during the copy makes the next run copy again.
	count, err := st.ChangeCount()
	if err != nil {
		return "", err
	}
	if b.done && count == b.lastCount {
		b.app.pruneBackups()
		return "", nil
	}
	path, err := b.app.backupTo(store.AutoBackupPath)
	if err != nil {
		return "", err
	}
	b.done, b.lastCount = true, count
	return path, nil
}

// startAutoBackup deletes old automatic backups, then runs a background
// goroutine that backs up the database every 30 minutes, if it changed, for as
// long as the app is running. Errors are logged but do not stop the loop.
func (a *App) startAutoBackup() {
	go func() {
		a.pruneBackups()
		b := &autoBackup{app: a}
		ticker := time.NewTicker(autoBackupInterval)
		defer ticker.Stop()
		for range ticker.C {
			if path, err := b.run(); err != nil {
				slog.Warn("auto-backup", "err", err)
			} else if path != "" {
				slog.Info("auto-backup: database backed up")
			}
		}
	}()
}

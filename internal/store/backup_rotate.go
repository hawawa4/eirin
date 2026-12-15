package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// backupStamp is the timestamp in a backup's file name (local time).
const backupStamp = "2006-01-02T150405"

// AutoBackupPath returns where an automatic backup of dbPath taken at t goes:
// next to it, e.g. prefs_2026-06-05T153000.db. PruneBackups deletes old ones.
func AutoBackupPath(dbPath string, t time.Time) string {
	base, ext := splitExt(dbPath)
	return base + "_" + t.Format(backupStamp) + ext
}

// ManualBackupPath is AutoBackupPath for a backup the user asked for, e.g.
// prefs_manual_2026-06-05T153000.db. PruneBackups never deletes these.
func ManualBackupPath(dbPath string, t time.Time) string {
	base, ext := splitExt(dbPath)
	return base + "_manual_" + t.Format(backupStamp) + ext
}

// Backup writes a consistent copy of the database to path. The copy only gets
// its final name once it is complete, so an interrupted one is never taken for
// the newest backup.
func (s *Store) Backup(path string) error {
	s.backupMu.Lock()
	defer s.backupMu.Unlock()
	tmp := s.path + ".backup.tmp" // a fixed name: the next backup replaces a leftover
	if err := s.VacuumInto(tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// PruneBackups deletes automatic backups of dbPath older than keepFor, always
// keeping the newest one. Their age is the timestamp in the file name, read in
// now's time zone; files not named exactly like a backup are left alone. It
// returns the deleted paths; a file that can't be deleted doesn't stop the rest.
func PruneBackups(dbPath string, now time.Time, keepFor time.Duration) ([]string, error) {
	dir := filepath.Dir(dbPath)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("list backups: %w", err)
	}

	type backup struct {
		path string
		at   time.Time
	}
	var backups []backup
	newest := -1
	for _, e := range entries {
		at, ok := backupTime(filepath.Base(dbPath), e.Name(), now.Location())
		if !ok || !e.Type().IsRegular() {
			continue
		}
		backups = append(backups, backup{filepath.Join(dir, e.Name()), at})
		if newest < 0 || at.After(backups[newest].at) {
			newest = len(backups) - 1
		}
	}

	var deleted []string
	var errs []error
	for i, b := range backups {
		if i == newest || now.Sub(b.at) <= keepFor {
			continue
		}
		if err := os.Remove(b.path); err != nil {
			errs = append(errs, err)
			continue
		}
		deleted = append(deleted, b.path)
	}
	return deleted, errors.Join(errs...)
}

// backupTime returns when the automatic backup called name was taken, or false
// if name isn't one of the database called dbName.
func backupTime(dbName, name string, loc *time.Location) (time.Time, bool) {
	base, ext := splitExt(dbName)
	stamp, ok := strings.CutPrefix(name, base+"_")
	if !ok {
		return time.Time{}, false
	}
	stamp, ok = strings.CutSuffix(stamp, ext)
	if !ok {
		return time.Time{}, false
	}
	// time.Parse also accepts variants (fractional seconds, a one-digit hour);
	// only the exact form is a backup. Checked in UTC, which has no DST gaps.
	utc, err := time.Parse(backupStamp, stamp)
	if err != nil || utc.Format(backupStamp) != stamp {
		return time.Time{}, false
	}
	at, err := time.ParseInLocation(backupStamp, stamp, loc)
	return at, err == nil
}

func splitExt(path string) (base, ext string) {
	ext = filepath.Ext(path)
	return strings.TrimSuffix(path, ext), ext
}

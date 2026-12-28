package app

import (
	"os"
	"testing"
	"time"

	"github.com/hawawa4/eirin/internal/store"
)

func fileExists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return err == nil
}

func TestBackupDatabaseRotatesAutomaticOnly(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	db := a.store().DBPath()
	now := time.Now()
	recent := store.AutoBackupPath(db, now.Add(-time.Hour))
	old := store.AutoBackupPath(db, now.AddDate(0, 0, -5))
	oldManual := store.ManualBackupPath(db, now.AddDate(0, 0, -5))
	for _, p := range []string{recent, old, oldManual} {
		must(t, os.WriteFile(p, nil, 0o644))
	}

	path, err := a.BackupDatabase()
	must(t, err)

	for _, p := range []string{db, path, recent, oldManual} {
		if !fileExists(t, p) {
			t.Errorf("%s is missing", p)
		}
	}
	if fileExists(t, old) {
		t.Error("the old automatic backup was kept")
	}
}

func TestAutoBackupSkipsUnchangedDatabase(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	b := &autoBackup{app: a}

	first, err := b.run()
	must(t, err)
	if first == "" || !fileExists(t, first) {
		t.Fatalf("first run made no backup (%q)", first)
	}
	if path, err := b.run(); err != nil || path != "" {
		t.Errorf("run() without changes = %q, %v, want it skipped", path, err)
	}
	must(t, a.store().Set(store.KeyTheme, "red"))
	if path, err := b.run(); err != nil || path == "" {
		t.Errorf("run() after a change = %q, %v, want a backup", path, err)
	}
}

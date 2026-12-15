package store

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestPruneBackups(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.Local)
	const day = 24 * time.Hour
	auto := func(age time.Duration) string { return AutoBackupPath("prefs.db", now.Add(-age)) }

	tests := []struct {
		name         string
		keep, delete []string
	}{
		{
			name:   "keeps the last 48 hours",
			keep:   []string{auto(time.Hour), auto(47 * time.Hour), auto(48 * time.Hour)},
			delete: []string{auto(49 * time.Hour), auto(30 * day)},
		},
		{
			name:   "keeps the newest however old",
			keep:   []string{auto(5 * day)},
			delete: []string{auto(10 * day)},
		},
		{
			name: "leaves other files alone",
			keep: []string{
				auto(time.Hour),
				"prefs.db", "prefs.db-wal", "prefs.db-shm", "prefs.db.backup.tmp", "bk.bak",
				ManualBackupPath("prefs.db", now.Add(-30*day)),
				"prefs_garbage.db",
				"prefs_.db",
				"other_2026-12-01T000000.db",
				"prefs_2026-12-01T000000.db-wal",
				"prefs_2026-12-01T000000.bak",
				"prefs_2026-12-01T000000.5.db", // accepted by time.Parse
				"prefs_2026-13-01T000000.db",
				"old_prefs_2026-12-01T000000.db",
			},
			delete: []string{"prefs_2026-12-01T000000.db"},
		},
		{name: "empty folder"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range slices.Concat(tt.keep, tt.delete) {
				must(t, os.WriteFile(filepath.Join(dir, name), nil, 0o644))
			}

			deleted, err := PruneBackups(filepath.Join(dir, "prefs.db"), now, 48*time.Hour)
			must(t, err)

			var got []string
			for _, p := range deleted {
				got = append(got, filepath.Base(p))
			}
			assertSameNames(t, "deleted", got, tt.delete)
			assertSameNames(t, "left", dirNames(t, dir), tt.keep)
		})
	}
}

func TestPruneBackupsUsesNameNotMtime(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.Local)
	db := filepath.Join(t.TempDir(), "prefs.db")
	recent, old := AutoBackupPath(db, now.Add(-time.Hour)), AutoBackupPath(db, now.AddDate(0, 0, -9))
	for _, p := range []string{recent, old} {
		must(t, os.WriteFile(p, nil, 0o644))
	}
	must(t, os.Chtimes(recent, now.AddDate(0, 0, -30), now.AddDate(0, 0, -30)))
	must(t, os.Chtimes(old, now, now))

	deleted, err := PruneBackups(db, now, 48*time.Hour)
	must(t, err)
	assertSameNames(t, "deleted", deleted, []string{old})
}

func TestPruneBackupsIgnoresDirectories(t *testing.T) {
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.Local)
	db := filepath.Join(t.TempDir(), "prefs.db")
	old := AutoBackupPath(db, now.AddDate(0, 0, -5))
	must(t, os.WriteFile(old, nil, 0o644))
	must(t, os.Mkdir(AutoBackupPath(db, now), 0o755)) // must not count as the newest

	deleted, err := PruneBackups(db, now, 48*time.Hour)
	must(t, err)
	assertSameNames(t, "deleted", deleted, nil)
}

func TestPruneBackupsMissingFolder(t *testing.T) {
	if _, err := PruneBackups(filepath.Join(t.TempDir(), "nope", "prefs.db"), time.Now(), time.Hour); err == nil {
		t.Error("PruneBackups on a missing folder succeeded")
	}
}

func TestBackup(t *testing.T) {
	s := newTestStore(t)
	must(t, s.Set(KeyRootFolder, "/nas"))
	// Left over from an interrupted backup.
	must(t, os.WriteFile(s.DBPath()+".backup.tmp", []byte("partial"), 0o644))

	before, err := s.ChangeCount()
	must(t, err)
	dst := AutoBackupPath(s.DBPath(), time.Now())
	must(t, s.Backup(dst))
	after, err := s.ChangeCount()
	must(t, err)
	if after != before {
		t.Errorf("a backup counts as a change: %d -> %d", before, after)
	}

	if _, err := os.Stat(s.DBPath() + ".backup.tmp"); !os.IsNotExist(err) {
		t.Errorf("temporary file left behind (%v)", err)
	}
	c, err := NewStoreAt(dst)
	must(t, err)
	defer c.Close()
	if got := c.Load().RootFolder; got != "/nas" {
		t.Errorf("backup root folder = %q, want /nas", got)
	}
}

func dirNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	must(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func assertSameNames(t *testing.T, what string, got, want []string) {
	t.Helper()
	got, want = slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(want))
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

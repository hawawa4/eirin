package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hawawa4/eirin/internal/importer"
	"github.com/hawawa4/eirin/internal/indexer"
	"github.com/hawawa4/eirin/internal/store"
)

func TestIsFitsFile(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"image.fits", true},
		{"image.fit", true},
		{"image.FITS", true},
		{"image.FIT", true},
		{"image.Fits", true},
		{"image.Fit", true},
		{"image.jpg", false},
		{"image.fits.bak", false},
		{"fits", false},
		{"fit", false},
		{"", false},
		{"noextension", false},
	}

	for _, tt := range tests {
		if got := indexer.IsFitsFile(tt.name); got != tt.want {
			t.Errorf("IsFitsFile(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// scanAndWait runs a library scan to its end.
func scanAndWait(t *testing.T, a *App, root string, force bool) {
	t.Helper()
	a.BuildIndex(root, force)
	for start := time.Now(); a.indexer.running(); time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatal("the scan doesn't end")
		}
	}
}

// A scan hashes a file once: the hash is stored when the file is first indexed
// (or filled in for an older record), and later scans, forced ones too, neither
// read the file for it again nor replace it.
func TestBuildIndexHashesOnce(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	root := t.TempDir()
	fresh, old := filepath.Join(root, "Light_new.fit"), filepath.Join(root, "Light_old.fit")
	for _, p := range []string{fresh, old} {
		writeHeaderFITS(t, p, 10, 10)
	}
	must(t, a.store().UpsertFrame(old, store.Frame{FrameType: "light", FileSize: 1}))
	want, err := importer.HashFilePrefix(fresh)
	must(t, err)
	check := func(when, wantHash string) {
		t.Helper()
		frames, err := a.store().GetFrames([]string{fresh, old})
		must(t, err)
		for _, p := range []string{fresh, old} {
			if got := frames[p].FileHash; got != wantHash {
				t.Errorf("%s, %s: hash %q, want %q", when, filepath.Base(p), got, wantHash)
			}
		}
	}

	scanAndWait(t, a, root, false)
	check("first scan", want)

	// A marker in place of the hash survives only if the file isn't hashed again.
	for _, p := range []string{fresh, old} {
		f := store.Frame{FrameType: "light", FileSize: 1, FileHash: "stored"}
		must(t, a.store().UpsertFrame(p, f))
	}
	scanAndWait(t, a, root, false)
	check("second scan", "stored")

	scanAndWait(t, a, root, true)
	check("forced scan", "stored")
}

// A scan stores the size of new FITS files, and of ones indexed before sizes
// were stored, without touching the rest of their record.
func TestBuildIndexStoresSizes(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	root := t.TempDir()
	fresh, old := filepath.Join(root, "Light_new.fit"), filepath.Join(root, "Light_old.fit")
	for _, p := range []string{fresh, old} {
		writeHeaderFITS(t, p, 10, 10)
	}
	must(t, a.store().UpsertFrame(old, store.Frame{FrameType: "light", Object: "M 31", CachedAt: 1, FileHash: "x"}))
	scanAndWait(t, a, root, false)
	frames, err := a.store().GetFrames([]string{fresh, old})
	must(t, err)
	for p, f := range frames {
		if info, err := os.Stat(p); err != nil || f.FileSize != info.Size() {
			t.Errorf("%s: size %d (%v)", p, f.FileSize, err)
		}
	}
	if len(frames) != 2 || frames[old].Object != "M 31" {
		t.Errorf("%+v", frames)
	}
}

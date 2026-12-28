package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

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
	a.BuildIndex(root, false)
	for start := time.Now(); a.indexer.running(); time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatal("the scan doesn't end")
		}
	}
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

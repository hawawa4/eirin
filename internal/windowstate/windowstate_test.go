package windowstate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFirstStartIsMaximised(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	if s := Load(path); s != Default() || !s.Maximised {
		t.Errorf("Load without a file = %+v", s)
	}
	for _, bad := range []string{"", "{", `{"maximised":true,"width":0,"height":-5}`} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if s := Load(path); s != Default() {
			t.Errorf("Load of %q = %+v", bad, s)
		}
	}
}

func TestSaveRemembersSizeAcrossMaximising(t *testing.T) {
	path := filepath.Join(t.TempDir(), "eirin", FileName)
	left := State{Width: 1100, Height: 700}
	if err := Save(path, left); err != nil {
		t.Fatal(err)
	}
	if s := Load(path); s != left {
		t.Errorf("Load = %+v, want %+v", s, left)
	}
	if err := Save(path, State{Maximised: true, Width: 1536, Height: 820}); err != nil {
		t.Fatal(err)
	}
	if s := Load(path); s != (State{Maximised: true, Width: 1100, Height: 700}) {
		t.Errorf("after maximising: %+v", s)
	}
}

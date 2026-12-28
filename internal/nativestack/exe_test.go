package nativestack

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestExecutablePrefersTheConfiguredPath(t *testing.T) {
	if got := Executable("/opt/x/eirin-stack"); got != "/opt/x/eirin-stack" {
		t.Fatalf("got %q", got)
	}
	if got := Executable(""); got == "" {
		t.Fatal("empty executable")
	}
}

func TestCheck(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("exec bits")
	}
	dir := t.TempDir()
	exe := filepath.Join(dir, "eirin-stack")
	if Check(exe).Available {
		t.Fatal("missing file reported available")
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if Check(exe).Available {
		t.Fatal("non-executable file reported available")
	}
	if err := os.Chmod(exe, 0o755); err != nil {
		t.Fatal(err)
	}
	if info := Check(exe); !info.Available || info.Executable != exe {
		t.Fatalf("got %+v", info)
	}
	if Check(dir).Available {
		t.Fatal("a folder reported available")
	}
}

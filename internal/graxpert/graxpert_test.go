package graxpert

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExecutablePrefersConfigured(t *testing.T) {
	if got := Executable("/opt/gx/GraXpert"); got != "/opt/gx/GraXpert" {
		t.Errorf("Executable = %q", got)
	}
}

func TestExecutableFindsOnPath(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "GraXpert")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if got := Executable(""); got != exe {
		t.Errorf("Executable = %q, want %q", got, exe)
	}
	t.Setenv("PATH", t.TempDir())
	if got := Executable(""); got != "graxpert" {
		t.Errorf("Executable without GraXpert = %q", got)
	}
}

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "graxpert")
	plain := filepath.Join(dir, "notexec")
	if err := os.WriteFile(good, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(plain, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !Check(good).Available {
		t.Error("an executable file should be available")
	}
	for _, p := range []string{plain, filepath.Join(dir, "missing"), dir} {
		if Check(p).Available {
			t.Errorf("%s shouldn't be available", p)
		}
	}
	t.Setenv("PATH", dir)
	if !Check("graxpert").Available || Check("nothing-here").Available {
		t.Error("PATH lookup")
	}
}

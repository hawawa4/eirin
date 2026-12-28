package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

func TestGraXpertExecutableConfigured(t *testing.T) {
	a := newTestApp(t)
	must(t, a.store().Set(store.KeyGraXpertPath, "/opt/graxpert/GraXpert"))
	if got := a.graxpertExecutable(); got != "/opt/graxpert/GraXpert" {
		t.Errorf("graxpertExecutable() = %q", got)
	}
}

func TestRequireGraXpert(t *testing.T) {
	skipInServer(t)
	a := newTestApp(t)
	t.Setenv("PATH", t.TempDir()) // none on PATH
	gx := stacking.DefaultOptions()
	gx.Engine = stacking.EngineSiril
	gx.BackgroundExtraction, gx.BackgroundMethod = true, stacking.BGEGraXpert

	if err := a.requireGraXpert(gx); err == nil || !strings.Contains(err.Error(), "GraXpert not found") {
		t.Errorf("missing GraXpert: %v", err)
	}
	// Not needed: another method, or background extraction off.
	siril := gx
	siril.BackgroundMethod = stacking.BGESiril
	off := gx
	off.BackgroundExtraction = false
	for name, o := range map[string]stacking.Options{"siril": siril, "off": off} {
		if err := a.requireGraXpert(o); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	exe := filepath.Join(t.TempDir(), "GraXpert")
	must(t, os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755))
	must(t, a.SetGraXpertPath(exe))
	if err := a.requireGraXpert(gx); err != nil {
		t.Errorf("configured GraXpert: %v", err)
	}
	if !a.CheckGraXpert().Available {
		t.Error("CheckGraXpert should find the configured file")
	}
}

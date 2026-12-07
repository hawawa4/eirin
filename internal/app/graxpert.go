package app

import (
	"fmt"

	"github.com/hawawa4/eirin/internal/graxpert"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

// GraXpertInfo describes the detected (or user-configured) GraXpert
// installation. Re-exported from the graxpert package for Wails binding
// compatibility.
type GraXpertInfo = graxpert.Info

// CheckGraXpert looks for the configured GraXpert executable.
func (a *App) CheckGraXpert() GraXpertInfo {
	return graxpert.Check(a.graxpertExecutable())
}

// SelectGraXpertExecutable opens a file-picker so the user can locate GraXpert.
func (a *App) SelectGraXpertExecutable() (string, error) {
	path, err := a.wails.Dialog.OpenFile().
		SetTitle("Select GraXpert Executable").
		PromptForSingleSelection()
	if err != nil {
		return "", err
	}
	return path, nil
}

// SetGraXpertPath persists a custom GraXpert executable path. Pass an empty
// string to go back to the PATH lookup.
func (a *App) SetGraXpertPath(path string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	return a.store().Set(store.KeyGraXpertPath, path)
}

func (a *App) graxpertExecutable() string {
	return graxpert.Executable(a.store().Load().GraXpertPath)
}

// requireGraXpert fails if opts use GraXpert and it can't be found.
func (a *App) requireGraXpert(opts stacking.Options) error {
	if !opts.UsesGraXpert() {
		return nil
	}
	exe := a.graxpertExecutable()
	if !graxpert.Check(exe).Available {
		return fmt.Errorf("GraXpert not found (%s) — set its location in Settings, or pick Siril's background extraction", exe)
	}
	return nil
}

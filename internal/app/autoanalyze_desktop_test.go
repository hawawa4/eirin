//go:build !server

package app

import (
	"testing"

	"github.com/hawawa4/eirin/internal/store"
)

func TestAutoAnalysisWaitsForOtherWork(t *testing.T) {
	a := newTestApp(t)
	if busy := a.autoAnalysisBusy(); busy != "" {
		t.Errorf("idle app busy with %q", busy)
	}
	a.stacks.running = true
	if busy := a.autoAnalysisBusy(); busy != "a stack" {
		t.Errorf("busy = %q during a stack", busy)
	}
	a.stacks.running = false
	a.checks.working = true
	if busy := a.autoAnalysisBusy(); busy != "a project's frame check" {
		t.Errorf("busy = %q during a frame check", busy)
	}
	a.checks.working = false
}

func TestAutoAnalysisPassOffDoesNothing(t *testing.T) {
	a := newTestApp(t)
	must(t, a.store().Set(store.KeyRootFolder, t.TempDir()))
	must(t, a.SetAutoAnalysis(false))
	a.autoAnalysisPass(t.Context()) // must return without touching Siril
	if s := a.GetAutoAnalysisStatus(); s.Phase != AutoPhaseIdle || s.LastRun != "" {
		t.Errorf("a disabled pass ran: %+v", s)
	}
}

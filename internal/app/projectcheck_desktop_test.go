//go:build !server

package app

import (
	"context"
	"testing"

	"github.com/hawawa4/eirin/internal/store"
)

func TestCheckQueue(t *testing.T) {
	a := newTestApp(t)
	a.checks.working = true // no worker: nothing runs Siril
	a.enqueueCheck("/p/a")
	a.enqueueCheck("/p/b")
	a.enqueueCheck("/p/a") // already queued
	if len(a.checks.queue) != 2 {
		t.Fatalf("queue = %v, want a and b once", a.checks.queue)
	}
	if p := a.checks.progressOf("/p/b"); p.Phase != CheckPhaseQueued {
		t.Errorf("b phase = %q, want queued", p.Phase)
	}
	a.CancelProjectCheck("/p/a")
	if len(a.checks.queue) != 1 || a.checks.queue[0] != "/p/b" {
		t.Errorf("after cancel: %v, want b", a.checks.queue)
	}
	if p := a.checks.progressOf("/p/a"); p.Phase != CheckPhaseCancelled {
		t.Errorf("a phase = %q, want cancelled", p.Phase)
	}
	if p := a.checks.progressOf("/p/none"); p.Phase != "" {
		t.Errorf("unknown project phase = %q, want none", p.Phase)
	}
}

func TestCheckProjectNothingToAnalyze(t *testing.T) {
	a, p, _ := checkFixture(t, 3) // every light already analyzed
	a.checkProject(context.Background(), p.Folder)
	if got := a.checks.progressOf(p.Folder); got.Phase != CheckPhaseDone || got.Total != 0 {
		t.Errorf("progress = %+v, want done with nothing to do", got)
	}
}

func TestCheckProjectWaitsForStack(t *testing.T) {
	a, p, _ := checkFixture(t, 3, 0)
	if _, err := a.stacks.begin(store.ProjectRow{Folder: "/other"}, "project"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancelled while waiting: Siril never runs
	a.checkProject(ctx, p.Folder)
	if got := a.checks.progressOf(p.Folder); got.Phase != CheckPhaseCancelled || got.Total != 1 || got.Done != 0 {
		t.Errorf("progress = %+v, want cancelled before analyzing its 1 frame", got)
	}
}

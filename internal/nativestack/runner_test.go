package nativestack

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeStacker writes a shell script that prints script's lines as its output.
func fakeStacker(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell script")
	}
	exe := filepath.Join(t.TempDir(), "eirin-stack")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

func testSpec(t *testing.T) Spec {
	return Spec{Version: SpecVersion, Subs: []string{"a.fit", "b.fit"}, WorkDir: filepath.Join(t.TempDir(), "work"),
		Outputs: Outputs{Stack: "/x/s.fit"}}
}

func TestExecRunnerSuccess(t *testing.T) {
	big := strings.Repeat(`{"file":"a.fit","registered":true,"kept":true,"reasons":[],"fwhm":1,"wfwhm":1,"roundness":1,"background":0,"stars":1,"noise":[0,0,0],"weight":[1,1,1]},`, 3000)
	big = strings.TrimSuffix(big, ",")
	exe := fakeStacker(t, `
[ "$1" = job ] && [ "$2" = --spec ] && [ -f "$3" ] || exit 9
echo "WARNING: radv is not a conformant Vulkan implementation" >&2
echo '[MANGOHUD] info'
echo '{"event":"start","version":"0.1.0","subs":2}'
echo '{"event":"step","step":"analyze","label":"Measuring frames","done":1,"total":2}'
echo '{"event":"frames","total":2,"registered":2,"kept":2,"frames":[`+big+`]}'
echo '{"event":"output","kind":"stack","path":"/x/s.fit","stackcnt":2}'
echo '{"event":"done","ok":true,"seconds":1.5}'
`)
	var events []Event
	var raw []string
	r := ExecRunner{Exe: exe, Raw: func(s string) { raw = append(raw, s) }}
	spec := testSpec(t)
	if err := r.Run(context.Background(), spec, func(e Event) { events = append(events, e) }); err != nil {
		t.Fatal(err)
	}
	kinds := []string{}
	for _, e := range events {
		kinds = append(kinds, e.Event)
	}
	if strings.Join(kinds, ",") != "start,step,frames,output,done" {
		t.Fatalf("events %v", kinds)
	}
	if len(events[2].Frames) != 3000 {
		t.Fatalf("long frames line: %d frames", len(events[2].Frames))
	}
	joined := strings.Join(raw, "\n")
	if !strings.Contains(joined, "radv") || !strings.Contains(joined, "MANGOHUD") || !strings.Contains(joined, "frame list omitted") {
		t.Fatalf("raw lines: %s", joined)
	}
	if strings.Contains(joined, `"wfwhm"`) {
		t.Fatal("the frame list should not go to the log")
	}
	// The spec was written where the job reads it.
	b, err := os.ReadFile(filepath.Join(spec.WorkDir, SpecFile))
	if err != nil {
		t.Fatal(err)
	}
	var back Spec
	if err := json.Unmarshal(b, &back); err != nil || back.Outputs.Stack != "/x/s.fit" {
		t.Fatalf("spec file: %v %+v", err, back)
	}
}

func TestExecRunnerFailure(t *testing.T) {
	exe := fakeStacker(t, `
echo '{"event":"start","version":"0.1.0","subs":2}'
echo '{"event":"error","step":"stack","msg":"no frames could be registered"}'
echo '{"event":"done","ok":false,"seconds":3}'
exit 1
`)
	err := ExecRunner{Exe: exe}.Run(context.Background(), testSpec(t), nil)
	var je *JobError
	if !errors.As(err, &je) || je.Step != "stack" || je.Msg != "no frames could be registered" {
		t.Fatalf("got %v", err)
	}
	if err.Error() != "stack failed: no frames could be registered" {
		t.Fatalf("message %q", err)
	}
}

func TestExecRunnerCrashAndMissingDone(t *testing.T) {
	exe := fakeStacker(t, `echo '{"event":"start","version":"0.1.0","subs":2}'; kill -SEGV $$`)
	if err := (ExecRunner{Exe: exe}).Run(context.Background(), testSpec(t), nil); err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("crash: %v", err)
	}
	exe = fakeStacker(t, `echo '{"event":"start","version":"0.1.0","subs":2}'`)
	if err := (ExecRunner{Exe: exe}).Run(context.Background(), testSpec(t), nil); err == nil || !strings.Contains(err.Error(), "without finishing") {
		t.Fatalf("no done: %v", err)
	}
	if err := (ExecRunner{Exe: filepath.Join(t.TempDir(), "missing")}).Run(context.Background(), testSpec(t), nil); err == nil {
		t.Fatal("missing executable ran")
	}
}

func TestExecRunnerCancel(t *testing.T) {
	exe := fakeStacker(t, `echo '{"event":"start","version":"0.1.0","subs":2}'; exec sleep 30`)
	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		done <- ExecRunner{Exe: exe}.Run(ctx, testSpec(t), func(e Event) {
			if e.Event == "start" {
				started <- struct{}{}
			}
		})
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("cancel did not stop the stacker")
	}
}

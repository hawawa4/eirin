package nativestack

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

// SpecFile is the name of the job spec written into the work folder.
const SpecFile = "job.json"

// Runner runs a job and reports its events as they come. Tests use a fake.
type Runner interface {
	Run(ctx context.Context, spec Spec, onEvent func(Event)) error
}

// JobError is a job that failed: the step and message of its error event.
type JobError struct {
	Step string
	Msg  string
}

func (e *JobError) Error() string {
	if e.Step == "" {
		return e.Msg
	}
	return fmt.Sprintf("%s failed: %s", e.Step, e.Msg)
}

// ExecRunner runs the eirin-stack executable.
type ExecRunner struct {
	Exe string
	Env []string // nil = Eirin's environment
	// Raw receives every line the program prints, events included (for the
	// stack log). May be nil.
	Raw func(line string)
}

// Run writes spec to <work_dir>/job.json, runs the job and passes each event
// to onEvent. It returns nil only when the job reported success; a cancelled
// ctx kills the program and returns ctx.Err().
func (r ExecRunner) Run(ctx context.Context, spec Spec, onEvent func(Event)) error {
	if err := os.MkdirAll(spec.WorkDir, 0o750); err != nil {
		return err
	}
	b, err := json.MarshalIndent(spec, "", " ")
	if err != nil {
		return err
	}
	specPath := filepath.Join(spec.WorkDir, SpecFile)
	if err := os.WriteFile(specPath, b, 0o640); err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, r.Exe, "job", "--spec", specPath)
	cmd.Env = r.Env
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting %s: %w", r.Exe, err)
	}

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			if r.Raw != nil {
				r.Raw(sc.Text())
			}
		}
	}()

	res := readEvents(stdout, r.Raw, onEvent)
	wg.Wait()
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return res.outcome(waitErr)
}

// result is what the event stream said about the job.
type result struct {
	done    bool
	ok      bool
	errEv   *Event
	readErr error
}

// readEvents reads JSON-lines events until EOF. Lines can be long (the frame
// report of a large stack is several hundred KB), so it reads whole lines
// without a size limit.
func readEvents(rd io.Reader, raw func(string), onEvent func(Event)) result {
	return readLines(rd, raw, func(ev Event, _ []byte) {
		if onEvent != nil {
			onEvent(ev)
		}
	})
}

// readLines is readEvents passing each event's own line too, for events
// with fields Event doesn't have.
func readLines(rd io.Reader, raw func(string), onEvent func(Event, []byte)) result {
	var res result
	br := bufio.NewReaderSize(rd, 256*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) > 0 {
			ev, ok := ParseEvent(line)
			if raw != nil {
				if ok && ev.Event == "frames" {
					raw(fmt.Sprintf(`{"event":"frames","total":%d,"registered":%d,"kept":%d} (frame list omitted)`, len(ev.Frames), ev.Registered, ev.Kept))
				} else {
					raw(strings.TrimRight(string(line), "\r\n"))
				}
			}
			if ok {
				switch ev.Event {
				case "error":
					e := ev
					res.errEv = &e
				case "done":
					res.done = true
					res.ok = ev.OK != nil && *ev.OK
				}
				onEvent(ev, line)
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				res.readErr = err
			}
			return res
		}
	}
}

func (res result) outcome(waitErr error) error {
	if res.done && res.ok && waitErr == nil {
		return nil
	}
	if res.errEv != nil {
		return &JobError{Step: res.errEv.Step, Msg: res.errEv.Msg}
	}
	if waitErr != nil {
		return fmt.Errorf("the stacker stopped: %w", waitErr)
	}
	if res.readErr != nil {
		return fmt.Errorf("reading the stacker's output: %w", res.readErr)
	}
	return errors.New("the stacker ended without finishing the job")
}

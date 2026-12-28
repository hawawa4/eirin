package stacking

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/procgroup"
)

// Runner runs one Siril script (a list of commands) and reports whether it
// finished successfully. Each pipeline step is one script, so the pipeline
// can check the step's outputs, choose a fallback, and be cancelled between
// steps. Sequences live on disk (.seq files), so steps don't share state
// beyond the files.
type Runner interface {
	// Run executes commands; line receives each line of Siril's log output.
	// ok is false if Siril didn't report "Script execution finished
	// successfully". err is for failures to run Siril at all, or ctx ending.
	Run(ctx context.Context, commands []string, line func(string)) (ok bool, tail []string, err error)
}

// SirilRunner runs scripts with a Siril executable (siril-cli, or siril -s).
type SirilRunner struct {
	Exe string
	// Raw, when set, receives every output line unfiltered (for a log file).
	Raw func(string)
}

// successMarker is what Siril prints when a script ran to the end.
const successMarker = "Script execution finished successfully"

// tailLines is how many log lines are kept to explain a failed step.
const tailLines = 12

// Run implements Runner.
func (r SirilRunner) Run(ctx context.Context, commands []string, line func(string)) (bool, []string, error) {
	tmp, err := os.CreateTemp("", "eirin-stack-*.ssf")
	if err != nil {
		return false, nil, fmt.Errorf("writing Siril script: %w", err)
	}
	defer os.Remove(tmp.Name())
	script := "requires 1.3.6\n" + strings.Join(commands, "\n") + "\n"
	if _, err := tmp.WriteString(script); err != nil {
		tmp.Close()
		return false, nil, fmt.Errorf("writing Siril script: %w", err)
	}
	tmp.Close()

	cmd := exec.CommandContext(ctx, r.Exe, "-s", tmp.Name())
	procgroup.Set(cmd)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return false, nil, err
	}
	cmd.Stderr = cmd.Stdout // one stream, in order
	if err := cmd.Start(); err != nil {
		return false, nil, fmt.Errorf("starting Siril (%s): %w", r.Exe, err)
	}

	ok := false
	var tail []string
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		raw := sc.Text()
		if r.Raw != nil {
			r.Raw(raw)
		}
		msg, isLog := LogLine(raw)
		if !isLog {
			continue
		}
		if strings.Contains(msg, successMarker) {
			ok = true
		}
		tail = append(tail, msg)
		if len(tail) > tailLines {
			tail = tail[len(tail)-tailLines:]
		}
		if line != nil {
			line(msg)
		}
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return false, tail, ctx.Err()
	}
	// Siril's exit status isn't reliable (it can exit non-zero after a
	// successful script), so the success marker decides; a failure to run at
	// all shows up as no output.
	if waitErr != nil && !ok && len(tail) == 0 {
		var exitErr *exec.ExitError
		if !errors.As(waitErr, &exitErr) {
			return false, tail, fmt.Errorf("running Siril: %w", waitErr)
		}
	}
	return ok, tail, nil
}

// LogLine extracts the message of a Siril log line ("log: ..."); isLog is
// false for everything else Siril prints (Qt/GIO warnings, pipe chatter).
func LogLine(raw string) (msg string, isLog bool) {
	if !strings.HasPrefix(raw, "log: ") {
		return "", false
	}
	msg = strings.TrimSpace(strings.TrimPrefix(raw, "log: "))
	// Siril's log uses a little Pango markup in help/notices.
	msg = strings.NewReplacer("<b>", "", "</b>", "", "<i>", "", "</i>", "").Replace(msg)
	return msg, msg != ""
}

// quote wraps a Siril command argument in double quotes (paths and names may
// contain spaces); embedded quotes are escaped.
func quote(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
}

package nativestack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"
)

// DoctorCheck is one line of the stacker's self-check.
type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // OK | WARN | FAIL
	Detail string `json:"detail"`
}

// Report is what `eirin-stack doctor --json` says about this machine.
type Report struct {
	Version  string        `json:"version"`
	GPU      string        `json:"gpu"`  // "" = no GPU, stacking runs on the CPU
	ONNX     []string      `json:"onnx"` // execution providers, best first
	CacheDir string        `json:"cache_dir"`
	Checks   []DoctorCheck `json:"checks"`
}

// DoctorTimeout bounds a doctor run (it probes the GPU, which can take a few
// seconds the first time).
const DoctorTimeout = 30 * time.Second

// Doctor runs `exe doctor --json` with env and parses its report.
func Doctor(ctx context.Context, exe string, env []string) (Report, error) {
	ctx, cancel := context.WithTimeout(ctx, DoctorTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "doctor", "--json")
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout = &out
	runErr := cmd.Run() // exit 1 = a check failed; the report is still printed
	rep, err := ParseReport(out.Bytes())
	if err != nil {
		if runErr != nil {
			return Report{}, fmt.Errorf("running %s: %w", exe, runErr)
		}
		return Report{}, err
	}
	return rep, nil
}

// ParseReport finds the JSON report among the lines of doctor's output.
func ParseReport(out []byte) (Report, error) {
	lines := bytes.Split(out, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		l := bytes.TrimSpace(lines[i])
		if len(l) == 0 || l[0] != '{' {
			continue
		}
		var r Report
		if err := json.Unmarshal(l, &r); err == nil && r.Version != "" {
			return r, nil
		}
	}
	return Report{}, errors.New("the stacker printed no report")
}

package nativestack

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

// Measurement is what the stacker's frame filters look at in one sub: the
// numbers a stack of uncalibrated subs would measure itself. Error is set
// instead when the sub couldn't be read.
type Measurement struct {
	File       string  `json:"file"`
	FWHM       float64 `json:"fwhm"` // pixels
	Roundness  float64 `json:"roundness"`
	Background float64 `json:"background"` // 0–1
	Stars      int     `json:"stars"`
	// RegStars is the (capped) star count that weighs the FWHM into the
	// wFWHM the filter uses; that depends on the best frame of the set.
	RegStars int    `json:"reg_stars"`
	Error    string `json:"error,omitempty"`
}

// measureSpec is the input of `eirin-stack measure` (stacker/src/measure.rs).
type measureSpec struct {
	Version int      `json:"version"`
	Subs    []string `json:"subs"`
}

// Measure measures subs without stacking them, passing each one to onFrame
// as it is done (in no particular order). A cancelled ctx kills the program
// and returns ctx.Err().
func Measure(ctx context.Context, exe string, subs []string, onFrame func(Measurement)) error {
	dir, err := os.MkdirTemp("", "eirin-measure-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	b, err := json.Marshal(measureSpec{Version: SpecVersion, Subs: subs})
	if err != nil {
		return err
	}
	specPath := filepath.Join(dir, "measure.json")
	if err := os.WriteFile(specPath, b, 0o600); err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, exe, "measure", "--spec", specPath)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting %s: %w", exe, err)
	}
	res := readLines(stdout, nil, func(ev Event, line []byte) {
		if ev.Event != "frame" {
			return
		}
		var m Measurement
		if json.Unmarshal(line, &m) == nil && m.File != "" {
			onFrame(m)
		}
	})
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return res.outcome(waitErr)
}

package stacking

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/procgroup"
)

// BackgroundExtractor runs GraXpert's AI background extraction on one image.
// It is an interface so tests can use a fake, like Runner for Siril.
type BackgroundExtractor interface {
	// Extract reads the FITS file in and writes the corrected image next to
	// outStem (a path without extension; GraXpert adds its own, usually
	// .fits, so the caller looks the file up with FindFITS). tail is the last
	// lines of GraXpert's output, to explain a failure.
	Extract(ctx context.Context, in, outStem string, smoothing float64) (tail []string, err error)
}

// GraXpertRunner runs the GraXpert command line (graxpert -cli).
type GraXpertRunner struct {
	Exe string
	// Raw, when set, receives every output line (for a log file).
	Raw func(string)
}

// ExtractArgs are the GraXpert arguments of one background extraction. The
// model runs on the CPU (-gpu is left at its default) and is the latest one
// GraXpert has downloaded.
func ExtractArgs(in, outStem string, smoothing float64) []string {
	return []string{
		"-cli", "-cmd", "background-extraction",
		"-correction", "Subtraction",
		"-smoothing", strconv.FormatFloat(smoothing, 'f', -1, 64),
		"-output", outStem,
		in,
	}
}

// Extract implements BackgroundExtractor.
func (r GraXpertRunner) Extract(ctx context.Context, in, outStem string, smoothing float64) ([]string, error) {
	cmd := exec.CommandContext(ctx, r.Exe, ExtractArgs(in, outStem, smoothing)...)
	procgroup.Set(cmd)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	cmd.Stderr = cmd.Stdout // one stream, in order
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting GraXpert (%s): %w", r.Exe, err)
	}
	var tail []string
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		if r.Raw != nil {
			r.Raw(line)
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		tail = append(tail, strings.TrimSpace(line))
		if len(tail) > tailLines {
			tail = tail[len(tail)-tailLines:]
		}
	}
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return tail, ctx.Err()
	}
	if waitErr != nil {
		return tail, fmt.Errorf("GraXpert failed: %w", waitErr)
	}
	return tail, nil
}

// dirGraXpertWork holds the pass results of the frame being processed, in
// the pipeline's work folder.
const dirGraXpertWork = "graxpert"

// seqFiles lists the FITS files of the sequence seq (names starting with it)
// in the work folder, in name order.
func (p *pipeline) seqFiles(seq string) ([]string, error) {
	entries, err := os.ReadDir(p.proc)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), seq) && IsFITSName(e.Name()) {
			files = append(files, filepath.Join(p.proc, e.Name()))
		}
	}
	sort.Strings(files)
	return files, nil
}

// graxpertBackground runs GraXpert's background extraction (Options passes
// times, each on the previous result) on every frame of the sequence seq and
// puts the result back under the frame's own name, so seq stays a valid
// sequence for the next step. A frame that GraXpert can't process fails the
// step: a stack with a few uncorrected frames would be worse than none.
func (p *pipeline) graxpertBackground(seq string) error {
	const step = "Background extraction (GraXpert)"
	if p.gx == nil {
		return &StepError{Step: step, Tail: []string{"GraXpert isn't set up"}}
	}
	files, err := p.seqFiles(seq)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return &StepError{Step: step, Tail: []string{"no frames to process"}}
	}
	tmp := filepath.Join(p.proc, dirGraXpertWork)
	defer os.RemoveAll(tmp)

	for i, f := range files {
		if err := p.ctx.Err(); err != nil {
			return err
		}
		p.h.step(fmt.Sprintf("%s: frame %d of %d", step, i+1, len(files)))
		if err := os.RemoveAll(tmp); err != nil {
			return err
		}
		if err := os.MkdirAll(tmp, 0o750); err != nil {
			return err
		}
		cur := f
		for pass := 1; pass <= p.opts.GraXpertPasses; pass++ {
			stem := fmt.Sprintf("pass%d", pass)
			tail, err := p.gx.Extract(p.ctx, cur, filepath.Join(tmp, stem), p.opts.GraXpertSmoothing)
			if err != nil {
				if p.ctx.Err() != nil {
					return p.ctx.Err()
				}
				return &StepError{Step: step, Tail: append(tail, fmt.Sprintf("(%s, pass %d)", filepath.Base(f), pass))}
			}
			res := FindFITS(tmp, stem)
			if res == "" {
				return &StepError{Step: step, Tail: append(tail, fmt.Sprintf("GraXpert wrote no result for %s (pass %d)", filepath.Base(f), pass))}
			}
			cur = res
		}
		// Same file system, so the rename is atomic; for a link it replaces
		// the link itself, never the file it points to.
		if err := os.Rename(cur, f); err != nil {
			return fmt.Errorf("replacing %s: %w", filepath.Base(f), err)
		}
	}
	return nil
}

// extractBackground runs the background extraction chosen in the options on
// the sequence seq and returns the sequence the next step should use: a new
// one (Siril's, bkg_<seq>), or seq itself, its frames corrected in place
// (GraXpert's).
func (p *pipeline) extractBackground(seq string) (string, error) {
	if p.opts.BackgroundMethod == BGEGraXpert {
		return seq, p.graxpertBackground(seq)
	}
	if err := p.run("Background extraction", []string{
		"cd " + quote(p.proc),
		"seqsubsky " + seq + " 1 -samples=10 -tolerance=2.0",
	}, nil); err != nil {
		return "", err
	}
	if err := p.requireSeq("Background extraction", "bkg_"+seq); err != nil {
		return "", err
	}
	return "bkg_" + seq, nil
}

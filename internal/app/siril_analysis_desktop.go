//go:build !server

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/hawawa4/eirin/internal/catalog"
	"github.com/hawawa4/eirin/internal/indexer"
	sirilpkg "github.com/hawawa4/eirin/internal/siril"
	"github.com/hawawa4/eirin/internal/store"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// AnalysisProgress is emitted as "analysis:progress" during frame analysis.
// Re-exported from the siril package for Wails binding compatibility.
type AnalysisProgress = sirilpkg.AnalysisProgress

var (
	analysisMu     sync.Mutex
	analysisCancel context.CancelFunc
)

// AnalyzeFrames runs Siril headless analysis (findstar + stat + platesolve) on each
// NAS path sequentially. Raw output is written to $TMPDIR/eirin-siril-debug.txt.
// A frame that gets a WCS solve and has no telescope yet is also best-effort
// tagged from its field of view (see tagTelescopeByFOV).
func (a *App) AnalyzeFrames(nasPaths []string) error {
	if len(nasPaths) == 0 {
		return nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	analysisMu.Lock()
	if analysisCancel != nil {
		analysisCancel()
	}
	analysisCancel = cancel
	analysisMu.Unlock()
	defer func() {
		analysisMu.Lock()
		analysisCancel = nil
		analysisMu.Unlock()
		cancel()
	}()

	exe := a.sirilCliExecutable()
	debugPath := resetAnalysisDebugLog(analysisDebugName, exe)
	total := len(nasPaths)
	errCount := 0

	// Pre-fetch DB records so we can pass stored RA/Dec as a plate-solve hint.
	// This is essential for raster files (PNG/TIFF) which have no embedded WCS.
	frameMap, _ := a.store().GetFrames(nasPaths)

	for i, path := range nasPaths {
		select {
		case <-ctx.Done():
			a.emitAnalysisProgress("cancelled", total, i, "", errCount)
			return nil
		default:
		}
		a.emitAnalysisProgress("analyzing", total, i, filepath.Base(path), errCount)
		f, known := frameMap[path]
		if !a.analyzeFrame(ctx, exe, path, f, known, debugPath) {
			errCount++
		}
	}

	a.emitAnalysisProgress("done", total, total, "", errCount)
	a.wails.Event.EmitEvent(&application.CustomEvent{Name: "library:updated"})
	return nil
}

// analysisDebugName is the raw Siril output of the last analysis run, in the
// temp folder.
const analysisDebugName = "eirin-siril-debug.txt"

// resetAnalysisDebugLog starts a fresh debug log (name, in the temp folder)
// and returns its path.
func resetAnalysisDebugLog(name, exe string) string {
	debugPath := filepath.Join(os.TempDir(), name)
	if df, err := os.OpenFile(debugPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644); err == nil {
		fmt.Fprintf(df, "=== eirin Siril debug log ===\nexe: %s\n", exe)
		df.Close()
	}
	return debugPath
}

// analyzeFrame runs Siril's analysis on one frame and stores its quality
// metrics (and WCS, when the plate solve worked); f is the frame's DB record
// (known=false if it has none). A frame Siril definitively can't read is
// marked so it isn't offered again. It reports whether the analysis worked.
func (a *App) analyzeFrame(ctx context.Context, exe, path string, f store.Frame, known bool, debugPath string) bool {
	var hintRA, hintDec float64
	if known {
		if f.RA != nil && f.Dec != nil {
			hintRA = *f.RA
			hintDec = *f.Dec
		} else {
			// Try object name first, then the filename itself — filenames like
			// "M_86_1584x..." contain the object name as the first token.
			for _, c := range []string{f.Object, filepath.Base(path)} {
				if c == "" {
					continue
				}
				if ra, dec, found := catalog.LookupByName(c); found {
					hintRA = ra
					hintDec = dec
					break
				}
			}
		}
	}
	// Raster files may have been indexed before FrameTypeImage existed; correct it now.
	if indexer.IsRasterFile(path) {
		if uerr := a.store().SetFrameType(path, store.ClassifyRasterType(path)); uerr != nil {
			slog.Warn("analysis: set frame type image", "err", uerr)
		}
	}

	quality, wcs, wcsSolved, rawOutput, err := sirilpkg.AnalyzeSingleFrame(ctx, exe, path, hintRA, hintDec)

	if df, ferr := os.OpenFile(debugPath, os.O_APPEND|os.O_WRONLY, 0644); ferr == nil {
		fmt.Fprintf(df, "\n--- %s ---\n%s\n", filepath.Base(path), string(rawOutput))
		df.Close()
	}
	slog.Info("siril output\n" + string(rawOutput))

	if err != nil {
		slog.Warn("analysis", "err", err)
		// Remember a definitive failure so the frame stops being offered for
		// analysis; transient ones (timeout, cancel, no Siril) stay retryable.
		var bad *sirilpkg.UnanalyzableError
		if errors.As(err, &bad) {
			if uerr := a.store().SetAnalysisFailed(path, bad.Reason); uerr != nil {
				slog.Warn("analysis: db failure mark", "err", uerr)
			}
		}
		return false
	}
	if uerr := a.store().UpdateFrameQuality(path, quality); uerr != nil {
		slog.Warn("analysis: db quality update", "err", uerr)
		return false
	}
	if wcsSolved {
		if uerr := a.store().UpdateWCS(path, wcs); uerr != nil {
			slog.Warn("analysis: db wcs update", "err", uerr)
		} else {
			a.tagTelescopeByFOV(path)
		}
	}
	return true
}

// CancelAnalysis interrupts an in-progress AnalyzeFrames call.
func (a *App) CancelAnalysis() {
	analysisMu.Lock()
	if analysisCancel != nil {
		analysisCancel()
	}
	analysisMu.Unlock()
}

func (a *App) emitAnalysisProgress(phase string, total, done int, current string, errors int) {
	a.wails.Event.EmitEvent(&application.CustomEvent{Name: "analysis:progress", Data: AnalysisProgress{
		Phase:   phase,
		Total:   total,
		Done:    done,
		Current: current,
		Errors:  errors,
	}})
}

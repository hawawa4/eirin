package app

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"time"

	"log/slog"

	"github.com/hawawa4/eirin/internal/catalog"
	"github.com/hawawa4/eirin/internal/fits"
	"github.com/hawawa4/eirin/internal/importer"
	"github.com/hawawa4/eirin/internal/indexer"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/store"
)

type indexProgressEvent = indexer.ProgressEvent

type appIndexer struct {
	mu     sync.Mutex
	cancel context.CancelFunc
	gen    uint64 // incremented per BuildIndex call; identifies the current run
}

// isCurrent reports whether gen is still the latest BuildIndex run.
func (ix *appIndexer) isCurrent(gen uint64) bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.gen == gen
}

// running reports whether a scan is running.
func (ix *appIndexer) running() bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.cancel != nil
}

// BuildIndex traverses every subdirectory under rootPath, reads FITS headers
// for files not yet in the cache, and stores them. Progress is reported via
// "index:progress" Wails events. When force is true, already-indexed files are
// re-read and overwritten (WCS plate-solve results are preserved).
//
// Starting a new run supersedes (cancels) any run in progress; the superseded
// run stops emitting events so it can't overwrite the new run's progress.
// Every run ends with a "done" or "cancelled" event — if rootPath is empty or
// not an accessible directory, a "done" event carrying Error is emitted.
func (a *App) BuildIndex(rootPath string, force bool) {
	if a.requireWritable() != nil {
		return
	}
	a.indexer.mu.Lock()
	if a.indexer.cancel != nil {
		a.indexer.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.indexer.cancel = cancel
	a.indexer.gen++
	gen := a.indexer.gen
	a.indexer.mu.Unlock()

	go func() {
		defer func() {
			a.indexer.mu.Lock()
			if a.indexer.gen == gen {
				a.indexer.cancel = nil
			}
			a.indexer.mu.Unlock()
			cancel()
		}()

		// Drop events from a run that has been superseded by a newer one.
		emitIndexProgress := func(evt indexProgressEvent) {
			if a.indexer.isCurrent(gen) {
				a.emitIndexProgress(evt)
			}
		}

		if rootPath == "" {
			emitIndexProgress(indexProgressEvent{Phase: "done", Error: "no root folder configured"})
			return
		}
		// Stat on its own goroutine: on a stalled NAS mount it may never
		// return, and CancelIndex must still be able to end the run.
		rootOK := make(chan bool, 1)
		go func() {
			info, err := os.Stat(rootPath)
			rootOK <- err == nil && info.IsDir()
		}()
		select {
		case ok := <-rootOK:
			if !ok {
				emitIndexProgress(indexProgressEvent{Phase: "done", Error: "root folder is not accessible: " + rootPath})
				return
			}
		case <-ctx.Done():
			emitIndexProgress(indexProgressEvent{Phase: "cancelled"})
			return
		}

		emitIndexProgress(indexProgressEvent{Phase: "scanning", Current: "Scanning directories…"})

		// ── Phase 1: collect all indexable paths under rootPath ─────────────
		// fitsPaths need header parsing; rasterPaths are indexed as-is.
		// The walk runs on its own goroutine: a stalled NAS mount can block a
		// single readdir/lstat syscall indefinitely, and WalkDir only notices
		// ctx cancellation between callbacks, so it may never return. Waiting
		// on it via select lets CancelIndex (or a shutdown) unstick the UI
		// even if the walk goroutine itself is left stuck and leaked.
		type scanResult struct {
			fitsPaths, rasterPaths []string
			sizes                  map[string]int64
			complete               bool // false if any directory could not be read
		}
		scanDone := make(chan scanResult, 1)
		go func() {
			res := scanResult{complete: true, sizes: map[string]int64{}}
			scanned := 0
			lastScanEmit := time.Now()
			_ = filepath.WalkDir(rootPath, func(path string, d fs.DirEntry, err error) error {
				if err != nil || ctx.Err() != nil {
					res.complete = false
					return nil
				}
				if d.IsDir() {
					return nil
				}
				switch {
				case indexer.IsFitsFile(d.Name()):
					res.fitsPaths = append(res.fitsPaths, path)
				case indexer.IsRasterFile(d.Name()):
					res.rasterPaths = append(res.rasterPaths, path)
				default:
					return nil
				}
				// Right after the listing a NAS mount knows the size already;
				// asking later is a round trip per file.
				if info, err := d.Info(); err == nil {
					res.sizes[path] = info.Size()
				}
				scanned++
				if time.Since(lastScanEmit) >= 80*time.Millisecond {
					emitIndexProgress(indexProgressEvent{
						Phase:   "scanning",
						Current: "Scanning directories… (" + filepath.Base(path) + ")",
						Total:   scanned,
					})
					lastScanEmit = time.Now()
				}
				return nil
			})
			scanDone <- res
		}()

		var fitsPaths, rasterPaths []string
		var sizes map[string]int64
		scanComplete := false
		select {
		case res := <-scanDone:
			fitsPaths, rasterPaths, sizes = res.fitsPaths, res.rasterPaths, res.sizes
			scanComplete = res.complete
		case <-ctx.Done():
			emitIndexProgress(indexProgressEvent{Phase: "cancelled"})
			return
		}

		if ctx.Err() != nil {
			emitIndexProgress(indexProgressEvent{Phase: "cancelled", Total: len(fitsPaths) + len(rasterPaths)})
			return
		}

		total := len(fitsPaths) + len(rasterPaths)
		emitIndexProgress(indexProgressEvent{Phase: "indexing", Total: total, Current: "Checking cache…"})

		if total == 0 {
			emitIndexProgress(indexProgressEvent{Phase: "done"})
			return
		}

		// ── Phase 2: find which paths are NOT yet indexed ────────────────────
		allPaths := append(fitsPaths, rasterPaths...)
		indexed0, err := a.store().GetFrames(allPaths)
		if err != nil {
			slog.Error("index: get frames", "err", err)
			indexed0 = map[string]store.Frame{}
		}

		toIndexFits := make([]string, 0, len(fitsPaths))
		for _, p := range fitsPaths {
			if f, ok := indexed0[p]; force || !ok || f.CachedAt == 0 {
				toIndexFits = append(toIndexFits, p)
			}
		}
		toIndexRaster := make([]string, 0, len(rasterPaths))
		for _, p := range rasterPaths {
			if f, ok := indexed0[p]; force || !ok || f.CachedAt == 0 {
				toIndexRaster = append(toIndexRaster, p)
			}
		}
		// Paths already indexed but missing a hash (rows from before hashes were
		// stored). A forced scan indexes every file again, which fills it in.
		toHashOnly := make([]string, 0)
		// And those without a size: FITS files indexed before it was stored.
		unsized := map[string]int64{}
		for _, p := range allPaths {
			if f, ok := indexed0[p]; ok && !force && f.CachedAt > 0 && f.FileHash == "" {
				toHashOnly = append(toHashOnly, p)
			}
			if f, ok := indexed0[p]; ok && f.FileSize == 0 && sizes[p] > 0 {
				unsized[p] = sizes[p]
			}
		}
		if err := a.store().SetFrameSizes(unsized); err != nil {
			slog.Error("index: set sizes", "err", err)
			unsized = nil
		}

		alreadyCached := total - len(toIndexFits) - len(toIndexRaster)
		emitIndexProgress(indexProgressEvent{
			Phase:   "indexing",
			Total:   total,
			Done:    alreadyCached,
			Indexed: 0,
			Current: "Reading headers…",
		})

		// ── Phase 3: read headers and batch-write to frames ─────────────────
		const batchSize = 100
		batch := make(map[string]store.Frame, batchSize)
		done := alreadyCached
		newlyIndexed := 0
		errs := 0
		lastEmit := time.Now()

		flushBatch := func() {
			if len(batch) == 0 {
				return
			}
			if err := a.store().BatchUpsertFrames(batch); err != nil {
				slog.Error("index: batch upsert", "err", err)
			}
			batch = make(map[string]store.Frame, batchSize)
		}

		// A known file keeps its hash (see BatchUpsertFrames), so only the
		// others are read for one.
		hashOf := func(p string) string {
			if h := indexed0[p].FileHash; h != "" {
				return h
			}
			h, err := importer.HashFilePrefix(p)
			if err != nil {
				slog.Warn("index: hash", "path", p, "err", err)
			}
			return h
		}

		for _, p := range toIndexFits {
			if ctx.Err() != nil {
				break
			}

			hdr, err := fits.ReadFITSHeader(p)
			if err != nil {
				errs++
			} else {
				f := store.Frame{
					FileSize:   sizes[p],
					Object:     hdr.Object,
					Filter:     hdr.Filter,
					ExpTime:    hdr.ExpTime,
					DateObs:    hdr.DateObs,
					Gain:       hdr.Gain,
					CCDTemp:    hdr.CCDTemp,
					Telescope:  hdr.Telescope,
					Instrument: hdr.Instrument,
					FrameType:  store.ClassifyFrameType(p),
				}
				headerPosition(&f, hdr)
				headerLivetime(&f, hdr)
				f.FileHash = hashOf(p)
				batch[p] = f
				newlyIndexed++
			}
			done++

			if len(batch) >= batchSize {
				flushBatch()
			}

			if time.Since(lastEmit) >= 80*time.Millisecond {
				emitIndexProgress(indexProgressEvent{
					Phase:   "indexing",
					Total:   total,
					Done:    done,
					Indexed: newlyIndexed,
					Errors:  errs,
					Current: filepath.Base(p),
				})
				lastEmit = time.Now()
			}
		}

		for _, p := range toIndexRaster {
			if ctx.Err() != nil {
				break
			}
			info, statErr := os.Stat(p)
			var fileSize int64
			if statErr == nil {
				fileSize = info.Size()
			}
			dm := a.store().GetDirMeta(filepath.Dir(p))
			obj := dm.Object
			if obj == "" {
				obj = filepath.Base(filepath.Dir(p))
			}
			f := store.Frame{
				FileSize:   fileSize,
				LastSeen:   time.Now().Unix(),
				FrameType:  store.ClassifyRasterType(p),
				Object:     obj,
				Telescope:  dm.Telescope,
				Instrument: dm.Instrument,
			}
			f.FileHash = hashOf(p)
			batch[p] = f
			newlyIndexed++
			done++

			if len(batch) >= batchSize {
				flushBatch()
			}

			if time.Since(lastEmit) >= 80*time.Millisecond {
				emitIndexProgress(indexProgressEvent{
					Phase:   "indexing",
					Total:   total,
					Done:    done,
					Indexed: newlyIndexed,
					Errors:  errs,
					Current: filepath.Base(p),
				})
				lastEmit = time.Now()
			}
		}

		flushBatch()

		// ── Phase 4: back-fill hashes for already-indexed rows that lack one ──
		for _, p := range toHashOnly {
			if ctx.Err() != nil {
				break
			}
			hash, err := importer.HashFilePrefix(p)
			if err != nil {
				slog.Warn("index: hash", "path", p, "err", err)
				continue
			}
			if err := a.store().SetFrameHash(p, hash); err != nil {
				slog.Warn("index: set hash", "path", p, "err", err)
			}
		}

		// ── Phase 5: drop records whose files have vanished from disk ────────
		pruned := 0
		if ctx.Err() == nil && scanComplete {
			pruned = a.pruneMissingFrames(ctx, rootPath, allPaths)
		}

		phase := "done"
		if ctx.Err() != nil {
			phase = "cancelled"
		}
		emitIndexProgress(indexProgressEvent{
			Phase:   phase,
			Total:   total,
			Done:    done,
			Indexed: newlyIndexed,
			Errors:  errs,
		})
		if phase == "done" && (newlyIndexed > 0 || pruned > 0 || len(unsized) > 0) {
			a.syncPublicPairs() // a new export of a public FITS is public too
			a.emitEvent("library:updated", nil)
			a.autoAnalysis.wake() // analyze the new frames
		}
	}()
}

// CancelIndex stops any running BuildIndex operation.
func (a *App) CancelIndex() {
	a.indexer.mu.Lock()
	defer a.indexer.mu.Unlock()
	if a.indexer.cancel != nil {
		a.indexer.cancel()
		a.indexer.cancel = nil
	}
}

func (a *App) emitIndexProgress(evt indexProgressEvent) {
	a.emitEvent("index:progress", evt)
}

// headerPosition copies a FITS header's position into f: where the
// telescope pointed (RA/DEC, which a Seestar writes on every sub) even
// without a WCS, so lights are placed before Siril analyzes them, plus the
// pixel scale and rotation when the header has a WCS. Footprints (Atlas,
// processed outlines) need the pixel scale, so a bare pointing never draws one.
func headerPosition(f *store.Frame, hdr *fits.FITSHeader) {
	if hdr.RA == 0 && hdr.Dec == 0 {
		return
	}
	ra, dec := hdr.RA, hdr.Dec
	if isJNow(hdr) {
		if at, ok := stacking.ParseDateObs(hdr.DateObs); ok {
			ra, dec = catalog.PrecessToJ2000(ra, dec, at)
		}
	}
	f.RA, f.Dec = &ra, &dec
	if hdr.PixelScale > 0 {
		ps, rot := hdr.PixelScale, hdr.Rotation
		f.PixelScale, f.Rotation = &ps, &rot
	}
}

// headerLivetime sets a stack's total exposure and sub count from its header.
func headerLivetime(f *store.Frame, hdr *fits.FITSHeader) {
	info := stacking.StackInfoOf(hdr)
	f.Livetime, f.StackCount = info.Livetime, info.StackCount
}

// isJNow reports whether the header's RA/DEC are of the equinox of date: a
// Seestar writes its pointing that way and says nothing about it (about
// 0.34° off J2000 in 2026, measured against plate solves of the user's
// subs). Anything that states an EQUINOX (Siril writes 2000) is taken as is.
func isJNow(hdr *fits.FITSHeader) bool {
	if _, ok := hdr.Extra["EQUINOX"]; ok {
		return false
	}
	creator, _ := hdr.Extra["CREATOR"].(string)
	return stacking.DetectModel(hdr.Telescope, hdr.Instrument, creator) != ""
}

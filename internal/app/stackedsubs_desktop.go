//go:build !server

package app

import (
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/importer"
	"github.com/hawawa4/eirin/internal/projectfs"
	"github.com/hawawa4/eirin/internal/store"
)

// Deleting subs once they are in a stack: the per-night form's option and the
// agents' delete_stacked_subs go through the same checks.

// maxUnregistered is the share of subs (percent) that may have failed to
// register: with more, something is wrong with the stack, not with the subs.
const maxUnregistered = 5

// stackedPercent is the share of subs in a stack, rounded down to 0.1.
func stackedPercent(stacked, subs int) float64 {
	if subs <= 0 {
		return 0
	}
	return math.Floor(1000*float64(stacked)/float64(subs)) / 10
}

// whyKeepSubs says why a set of subs can't be deleted after stacking ("" if
// they can): made of subs, the stack holds stacked of them.
func whyKeepSubs(stacked, subs, unregistered int, least float64) string {
	if stacked <= 0 || stackedPercent(stacked, subs) < least {
		return fmt.Sprintf("only %d of its %d subs are in the stack", stacked, subs)
	}
	if stackedPercent(unregistered, subs) > maxUnregistered {
		return fmt.Sprintf("%d of its %d subs couldn't be aligned", unregistered, subs)
	}
	return ""
}

// usedElsewhere names a project other than id that uses one of the subs, or "".
func usedElsewhere(entries []projectfs.Entry, uses map[string][]Project, id int64) string {
	for _, e := range entries {
		for _, p := range uses[e.SourcePath] {
			if p.ID != id {
				return p.Name
			}
		}
	}
	return ""
}

// addedAfter returns a sub that was added to the project after the stack was
// started, so it may not be in it, or "".
func addedAfter(entries []projectfs.Entry, started string) string {
	at, err := time.Parse(time.RFC3339, started)
	if err != nil && len(entries) > 0 {
		return entries[0].Name // can't tell: as if it was
	}
	for _, e := range entries {
		if link, err := os.Lstat(e.Path); err == nil && link.ModTime().After(at) {
			return e.Name
		}
	}
	return ""
}

// projectsByFrame maps every frame linked by a project to those projects.
func (a *App) projectsByFrame() (map[string][]Project, error) {
	projects, err := a.ListProjects()
	if err != nil {
		return nil, err
	}
	out := map[string][]Project{}
	for _, p := range projects {
		entries, err := projectfs.ListFrames(p.Folder)
		if errors.Is(err, os.ErrNotExist) {
			continue // its folder is gone, and its links with it
		}
		if err != nil {
			return nil, fmt.Errorf("couldn't check the project %q: %w", p.Name, err)
		}
		for _, e := range entries {
			if ps := out[e.SourcePath]; len(ps) == 0 || ps[len(ps)-1].ID != p.ID {
				out[e.SourcePath] = append(ps, p)
			}
		}
	}
	return out, nil
}

// projectLights lists a standard project's light frames.
func projectLights(folder string) ([]projectfs.Entry, error) {
	all, err := projectfs.ListFrames(folder)
	if err != nil {
		return nil, err
	}
	var out []projectfs.Entry
	for _, e := range all {
		if e.Subdir == projectfs.DirLights {
			out = append(out, e)
		}
	}
	return out, nil
}

// recordProjectStack remembers how many lights went into a standard project's
// stack, for delete_stacked_subs. started is when the stack was started.
func (a *App) recordProjectStack(run *stackRun, projectID int64, stackPath string, stacked, subs int, started time.Time) error {
	_, err := a.store().AddSessionStack(store.SessionStackRow{
		ProjectID: projectID, StackPath: stackPath, StackCount: stacked, Subs: subs,
		Unregistered: run.unregistered, Summary: run.summary,
		CreatedAt: started.UTC().Format(time.RFC3339Nano),
	})
	return err
}

// libraryCopy finds the library's copy of a project's output file, compared in
// full. Rejected files don't count: they are on their way out.
func (a *App) libraryCopy(path string) (string, error) {
	prefix, err := importer.HashFilePrefix(path)
	if err != nil {
		return "", err
	}
	candidates, err := a.store().GetFramePathsByHash(prefix)
	if err != nil {
		return "", err
	}
	frames, err := a.store().GetFrames(candidates)
	if err != nil {
		return "", err
	}
	root := filepath.Clean(a.store().Load().RootFolder)
	full := ""
	for _, c := range candidates {
		if c == path || frames[c].Rejected || !insideFolder(root, c) {
			continue
		}
		if full == "" {
			if full, err = importer.HashFileFull(path); err != nil {
				return "", err
			}
		}
		if h, err := importer.HashFileFull(c); err == nil && h == full {
			return c, nil
		}
	}
	return "", nil
}

// deleteStackedSubs deletes subs from the library (files and records) after
// their stack was saved as stackPath, and removes the project's links to them
// (lightsDir goes too if that empties it). Only light frames inside the
// library root are deleted. Their hashes are remembered first, so the importer
// never copies them back. Returns how many subs were deleted.
func (a *App) deleteStackedSubs(entries []projectfs.Entry, lightsDir, stackPath string) (int, error) {
	root := filepath.Clean(a.store().Load().RootFolder)
	if root == "" || root == "." {
		return 0, errors.New("library root not configured; subs kept")
	}
	srcs := make([]string, len(entries))
	for i, e := range entries {
		srcs[i] = e.SourcePath
	}
	frames, err := a.store().GetFrames(srcs)
	if err != nil {
		return 0, err
	}
	var victims []string
	var tombs []store.DeletedSub
	skipped := 0
	for _, e := range entries {
		f, ok := frames[e.SourcePath]
		rel, relErr := filepath.Rel(root, e.SourcePath)
		inside := relErr == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel)
		// The file must be there, at that very path: with the NAS gone, every
		// sub would look deleted already and lose its record.
		real, realErr := filepath.EvalSymlinks(e.Path)
		if !ok || f.FrameType != store.FrameTypeLight || !inside || realErr != nil || real != e.SourcePath {
			skipped++
			continue
		}
		hash := f.FileHash
		if hash == "" {
			hash, _ = importer.HashFilePrefix(e.SourcePath)
		}
		victims = append(victims, e.SourcePath)
		tombs = append(tombs, store.DeletedSub{FileHash: hash, NasPath: e.SourcePath, StackPath: stackPath})
	}
	if err := a.store().AddDeletedSubs(tombs); err != nil {
		return 0, fmt.Errorf("couldn't record the subs before deleting them (kept): %w", err)
	}
	var deleted []string
	failed := 0
	for _, p := range victims {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed++
			continue
		}
		deleted = append(deleted, p)
	}
	if err := a.store().BatchDeleteFrames(deleted); err != nil {
		slog.Warn("stacking: delete sub records", "err", err)
	}
	// Drop the project's links (or copies) to the deleted subs.
	gone := map[string]bool{}
	for _, p := range deleted {
		gone[p] = true
	}
	for _, e := range entries {
		if gone[e.SourcePath] {
			_ = os.Remove(e.Path)
		}
	}
	_ = os.Remove(lightsDir) // only if empty

	var problems []string
	if failed > 0 {
		problems = append(problems, fmt.Sprintf("%d sub(s) couldn't be deleted", failed))
	}
	if skipped > 0 {
		problems = append(problems, fmt.Sprintf("%d file(s) kept (not library light frames)", skipped))
	}
	if len(problems) > 0 {
		return len(deleted), errors.New(strings.Join(problems, "; "))
	}
	return len(deleted), nil
}

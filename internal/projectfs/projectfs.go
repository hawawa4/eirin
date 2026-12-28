// Package projectfs manages the on-disk layout of Siril project folders:
// frames are linked (or copied) from the NAS into Siril-conventional
// subfolders — lights/, darks/, flats/, biases/, plus stacks/ for existing
// stacks (e.g. per-night stacks) to merge — and processed outputs live
// directly in the project root.
//
// A nightly (per-night stacking) project instead keeps its lights grouped by
// session under nights/<session>/lights/, one folder per night to stack.
package projectfs

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/hawawa4/eirin/internal/importer"
	"github.com/hawawa4/eirin/internal/store"
)

// Frame subfolder names, following Siril's script conventions.
const (
	DirLights = "lights"
	DirDarks  = "darks"
	DirFlats  = "flats"
	DirBiases = "biases"
	DirStacks = "stacks"

	// DirNights holds a nightly project's sessions: nights/<session>/lights/.
	DirNights = "nights"
	// DirWork is eirin's own work folder for stacking (inside a project or a
	// session folder), kept apart from a process/ folder made by Siril itself.
	DirWork = ".eirin"
)

// Subdirs lists every frame subfolder of a project, lights first.
var Subdirs = []string{DirLights, DirDarks, DirFlats, DirBiases, DirStacks}

// Link modes accepted by AddFrame.
const (
	ModeSymlink = "symlink"
	ModeCopy    = "copy"
)

var subdirByType = map[string]string{
	store.FrameTypeLight: DirLights,
	store.FrameTypeDark:  DirDarks,
	store.FrameTypeFlat:  DirFlats,
	store.FrameTypeBias:  DirBiases,
	// Existing stacks (per-night stacks, or any stacked image) to merge.
	store.FrameTypeStacked: DirStacks,
}

// SubdirFor returns the project subfolder for a frame type. ok is false for
// types that don't belong in a Siril project (processed, image, "").
func SubdirFor(frameType string) (dir string, ok bool) {
	dir, ok = subdirByType[frameType]
	return dir, ok
}

// FrameTypeForSubdir is the inverse of SubdirFor ("" for unknown folders).
func FrameTypeForSubdir(dir string) string {
	for t, d := range subdirByType {
		if d == dir {
			return t
		}
	}
	return ""
}

// IsFrameSubdir reports whether name is one of the frame subfolders.
func IsFrameSubdir(name string) bool {
	return FrameTypeForSubdir(name) != ""
}

// ValidMode reports whether mode is a supported AddFrame mode.
func ValidMode(mode string) bool {
	return mode == ModeSymlink || mode == ModeCopy
}

// Create makes a new project folder with all frame subfolders. It fails if
// folder already exists, so two project names that sanitize to the same
// folder are never silently merged.
func Create(folder string) error {
	if err := os.MkdirAll(filepath.Dir(folder), 0o750); err != nil {
		return fmt.Errorf("creating projects folder: %w", err)
	}
	if err := os.Mkdir(folder, 0o750); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("a folder named %q already exists in the projects folder — choose a different project name", filepath.Base(folder))
		}
		return fmt.Errorf("creating project folder: %w", err)
	}
	for _, d := range Subdirs {
		if err := os.Mkdir(filepath.Join(folder, d), 0o750); err != nil {
			return fmt.Errorf("creating %s/: %w", d, err)
		}
	}
	return nil
}

// CreateNightly makes a new nightly project folder, with an empty nights/.
// Like Create, it fails if folder already exists.
func CreateNightly(folder string) error {
	if err := os.MkdirAll(filepath.Dir(folder), 0o750); err != nil {
		return fmt.Errorf("creating projects folder: %w", err)
	}
	if err := os.Mkdir(folder, 0o750); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("a folder named %q already exists in the projects folder — choose a different project name", filepath.Base(folder))
		}
		return fmt.Errorf("creating project folder: %w", err)
	}
	if err := os.Mkdir(filepath.Join(folder, DirNights), 0o750); err != nil {
		return fmt.Errorf("creating %s/: %w", DirNights, err)
	}
	return nil
}

// SessionDir is the folder of one session of a nightly project.
func SessionDir(projectFolder, sessionKey string) string {
	return filepath.Join(projectFolder, DirNights, sessionKey)
}

// SessionLightsSubdir is the AddFrame subdir for a session's lights.
func SessionLightsSubdir(sessionKey string) string {
	return filepath.Join(DirNights, sessionKey, DirLights)
}

// ListSessions returns the session folders of a nightly project, sorted.
func ListSessions(projectFolder string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(projectFolder, DirNights))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []string{}, nil
		}
		return nil, err
	}
	out := []string{}
	for _, e := range entries {
		if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// AddResult describes the outcome of AddFrame.
type AddResult struct {
	Path    string // project-local path of the (new or existing) entry
	Existed bool   // the same source was already present; nothing was written
}

// AddFrame links or copies src into projectFolder/subdir. If an entry with
// the same name exists and refers to the same source (same file through the
// symlink, or identical content for a copy) it is a no-op; if it refers to a
// different source, the frame is added under a numeric suffix (name_2.fit,
// name_3.fit, …) instead of replacing the existing entry.
func AddFrame(projectFolder, subdir, src, mode string) (AddResult, error) {
	if !ValidMode(mode) {
		return AddResult{}, fmt.Errorf("unknown mode %q — use symlink or copy", mode)
	}
	srcInfo, err := os.Stat(src)
	if err != nil {
		return AddResult{}, fmt.Errorf("source not accessible: %w", err)
	}
	dir := filepath.Join(projectFolder, subdir)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return AddResult{}, fmt.Errorf("creating %s/: %w", subdir, err)
	}

	base := filepath.Base(src)
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	srcHash := "" // full hash of src, computed at most once
	for n := 1; n < 10000; n++ {
		name := base
		if n > 1 {
			name = stem + "_" + strconv.Itoa(n) + ext
		}
		dst := filepath.Join(dir, name)
		lst, err := os.Lstat(dst)
		if errors.Is(err, os.ErrNotExist) {
			if err := place(src, dst, mode); err != nil {
				return AddResult{}, err
			}
			return AddResult{Path: dst}, nil
		}
		if err != nil {
			return AddResult{}, err
		}
		if lst.Mode()&os.ModeSymlink != 0 {
			info, statErr := os.Stat(dst)
			if statErr != nil {
				// Dangling link (its NAS file was moved/deleted): reuse the slot.
				if err := os.Remove(dst); err != nil {
					return AddResult{}, err
				}
				if err := place(src, dst, mode); err != nil {
					return AddResult{}, err
				}
				return AddResult{Path: dst}, nil
			}
			// A link is the same source only if it resolves to src itself;
			// a link to any other NAS path is a different source — no hashing.
			if os.SameFile(info, srcInfo) {
				return AddResult{Path: dst, Existed: true}, nil
			}
			continue
		}
		if sameCopy(dst, lst, src, srcInfo, &srcHash) {
			return AddResult{Path: dst, Existed: true}, nil
		}
	}
	return AddResult{}, fmt.Errorf("too many files named %s in %s/", base, subdir)
}

func place(src, dst, mode string) error {
	if mode == ModeSymlink {
		return os.Symlink(src, dst)
	}
	return CopyNoOverwrite(src, dst)
}

// hashFull computes a file's full SHA-256; a variable so tests can observe
// when hashing happens.
var hashFull = importer.HashFileFull

// sameCopy reports whether the existing non-symlink entry dst (lst is its
// Lstat info) holds the same content as src: the very same file, or a
// regular file with the same size and full-file SHA-256 (copy mode).
// *srcHash memoizes src's hash across calls ("" = not computed yet).
func sameCopy(dst string, lst os.FileInfo, src string, srcInfo os.FileInfo, srcHash *string) bool {
	if os.SameFile(lst, srcInfo) {
		return true
	}
	if !lst.Mode().IsRegular() || lst.Size() != srcInfo.Size() {
		return false
	}
	if *srcHash == "" {
		h, err := hashFull(src)
		if err != nil {
			return false
		}
		*srcHash = h
	}
	h, err := hashFull(dst)
	if err != nil {
		return false
	}
	return h == *srcHash
}

// Entry is one frame file found in a project's frame subfolders.
type Entry struct {
	Subdir     string // lights, darks, flats, biases or stacks
	Session    string // the session folder, for a nightly project's lights
	Name       string // file name inside Subdir
	Path       string // project-local path (symlink or copy)
	SourcePath string // the library file a symlink points at (it may be gone); Path for copies
}

// ListFrames returns every file in the project's frame subfolders, and the
// lights of every session of a nightly project. Legacy projects that kept
// darks/biases in lights/ are listed as-is; callers should use the frame type
// from the DB, not Subdir, as the source of truth.
//
// Only the project folder is read, never the library: checking each link's
// target would cost a NAS round trip per frame, minutes when it is busy.
// Callers that need the file to exist must check SourcePath themselves.
func ListFrames(projectFolder string) ([]Entry, error) {
	var out []Entry
	for _, sub := range Subdirs {
		var err error
		if out, err = appendEntries(out, filepath.Join(projectFolder, sub), sub, ""); err != nil {
			return out, err
		}
	}
	sessions, err := ListSessions(projectFolder)
	if err != nil {
		return out, err
	}
	for _, s := range sessions {
		if out, err = appendEntries(out, filepath.Join(SessionDir(projectFolder, s), DirLights), DirLights, s); err != nil {
			return out, err
		}
	}
	return out, nil
}

// ListSessionFrames returns the lights of one session of a nightly project.
func ListSessionFrames(projectFolder, sessionKey string) ([]Entry, error) {
	return appendEntries(nil, filepath.Join(SessionDir(projectFolder, sessionKey), DirLights), DirLights, sessionKey)
}

func appendEntries(out []Entry, dir, sub, session string) ([]Entry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return out, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		p := filepath.Join(dir, e.Name())
		src := p
		if e.Type()&os.ModeSymlink != 0 {
			src = linkTarget(p)
		}
		out = append(out, Entry{Subdir: sub, Session: session, Name: e.Name(), Path: p, SourcePath: src})
	}
	return out, nil
}

// linkTarget is the path the symlink p holds, made absolute (p itself if it
// can't be read). The target isn't looked at.
func linkTarget(p string) string {
	t, err := os.Readlink(p)
	if err != nil {
		return p
	}
	if !filepath.IsAbs(t) {
		t = filepath.Join(filepath.Dir(p), t)
	}
	return filepath.Clean(t)
}

// RemoveFrames deletes the project entries (symlinks or copies) that refer to
// any of paths. A path matches an entry if it equals the entry's project-local
// path or its source; one that matches none is compared again with symlinks
// resolved on both sides. As a fallback for old copy-mode projects, a path
// that still matched nothing removes regular files with the same basename.
// NAS files are never touched. Returns the number of removal failures.
func RemoveFrames(projectFolder string, paths []string) (failed int, err error) {
	entries, err := ListFrames(projectFolder)
	if err != nil {
		return 0, err
	}
	removed := map[string]bool{}
	remove := func(e Entry) {
		if removed[e.Path] {
			return
		}
		removed[e.Path] = true
		if err := os.Remove(e.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Warn("remove from project", "file", e.Path, "err", err)
			failed++
		}
	}
	for _, p := range paths {
		hit := false
		for _, e := range entries {
			if p == e.Path || p == e.SourcePath {
				hit = true
				remove(e)
			}
		}
		if hit {
			continue
		}
		if real, err := filepath.EvalSymlinks(p); err == nil {
			for _, e := range entries {
				if r, err := filepath.EvalSymlinks(e.Path); err == nil && r == real {
					hit = true
					remove(e)
				}
			}
		}
		if hit {
			continue
		}
		for _, e := range entries {
			if e.Name != filepath.Base(p) {
				continue
			}
			if lst, err := os.Lstat(e.Path); err == nil && lst.Mode().IsRegular() {
				remove(e)
			}
		}
	}
	return failed, nil
}

// CopyNoOverwrite copies src to dst, failing if dst already exists. A partial
// destination is removed if the copy fails.
func CopyNoOverwrite(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return err
}

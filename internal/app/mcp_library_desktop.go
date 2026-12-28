//go:build !server

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/indexer"
	"github.com/hawawa4/eirin/internal/mcpserver"
	"github.com/hawawa4/eirin/internal/previews"
	"github.com/hawawa4/eirin/internal/store"
)

// Page sizes of search_frames.
const (
	mcpPageDefault = 50
	mcpPageMax     = 500
)

// mcpImportExtensions are the files start_import copies: an agent can't make
// Eirin copy anything else into the library.
var mcpImportExtensions = []string{"fit", "fits", "fts", "png", "jpg", "jpeg", "tif", "tiff"}

// mcpNothing is the input of tools without arguments.
type mcpNothing struct{}

// mcpSelection chooses the frames a tool acts on.
type mcpSelection struct {
	Paths  []string               `json:"paths,omitempty" jsonschema:"paths of the frames, as other tools return them"`
	Filter *mcpserver.FrameFilter `json:"filter,omitempty" jsonschema:"instead of paths: every frame this matches"`
	Count  *int                   `json:"expectedCount,omitempty" jsonschema:"required with filter: how many frames it should match; nothing is done if it differs"`
}

func (a *App) mcpRoot() (string, error) {
	root := a.store().Load().RootFolder
	if root == "" {
		return "", errors.New("no library folder is set: the user has to choose it in Eirin's Settings")
	}
	return root, nil
}

func (a *App) mcpFilter(f mcpserver.FrameFilter) ([]store.Frame, string, error) {
	root, err := a.mcpRoot()
	if err != nil {
		return nil, "", err
	}
	frames, err := a.store().GetAllFramesUnder(root)
	if err != nil {
		return nil, "", err
	}
	out, err := f.Apply(frames, root, time.Local)
	return out, root, err
}

// mcpSelect returns the chosen frames. Every one is in the library: agents
// can't point Eirin at any other file.
func (a *App) mcpSelect(s mcpSelection) ([]store.Frame, error) {
	if s.Filter != nil {
		if len(s.Paths) > 0 {
			return nil, errors.New("give paths or a filter, not both")
		}
		if s.Count == nil {
			return nil, errors.New("a filter needs expectedCount: look first with search_frames or summarize_frames")
		}
		frames, _, err := a.mcpFilter(*s.Filter)
		if err != nil {
			return nil, err
		}
		if len(frames) != *s.Count {
			return nil, fmt.Errorf("the filter matches %d frames, not %d: nothing was done", len(frames), *s.Count)
		}
		return frames, nil
	}
	if len(s.Paths) == 0 {
		return nil, errors.New("no frames: give paths, or a filter with expectedCount")
	}
	root, err := a.mcpRoot()
	if err != nil {
		return nil, err
	}
	found, err := a.store().GetFrames(s.Paths)
	if err != nil {
		return nil, err
	}
	var frames []store.Frame
	var unknown []string
	seen := map[string]bool{}
	for _, p := range s.Paths {
		f, ok := found[p]
		switch {
		case !ok || !insideFolder(root, p):
			unknown = append(unknown, p)
		case !seen[p]:
			seen[p] = true
			frames = append(frames, f)
		}
	}
	if len(unknown) > 0 {
		shown := unknown[:min(len(unknown), 5)]
		return nil, fmt.Errorf("%d of the paths aren't in the library (nothing was done): %s", len(unknown), strings.Join(shown, ", "))
	}
	return frames, nil
}

// insideFolder reports whether path is inside folder.
func insideFolder(folder, path string) bool {
	rel, err := filepath.Rel(filepath.Clean(folder), filepath.Clean(path))
	return err == nil && filepath.IsLocal(rel) && rel != "."
}

func framePaths(frames []store.Frame) []string {
	out := make([]string, len(frames))
	for i, f := range frames {
		out[i] = f.NasPath
	}
	return out
}

func frameInfos(frames []store.Frame) []mcpserver.FrameInfo {
	out := make([]mcpserver.FrameInfo, len(frames))
	for i, f := range frames {
		out[i] = mcpserver.Info(f)
	}
	return out
}

type mcpOverview struct {
	Version        string `json:"version"`
	LibraryFolder  string `json:"libraryFolder"`
	ProjectsFolder string `json:"projectsFolder"`
	// Reachable: the library folder can be read now (the NAS is there).
	Reachable bool              `json:"libraryReachable"`
	Frames    []mcpserver.Group `json:"framesByType"`
	Rejected  mcpserver.Totals  `json:"rejected"`
	Public    int               `json:"publicFiles"`
	Projects  int               `json:"projects"`
	Queue     int               `json:"stackQueueEntries"`
	Access    string            `json:"access"`
	Stacking  string            `json:"stacking"`
	Import    ImportProgress    `json:"import"`
	Indexing  bool              `json:"indexing"`
}

func (a *App) mcpOverview() (any, error) {
	prefs := a.store().Load()
	o := mcpOverview{
		Version: a.GetAppVersion(), LibraryFolder: prefs.RootFolder, ProjectsFolder: prefs.ProjectsFolder,
		Access:   string(mcpserver.Load(a.mcpConfigPath()).Access),
		Stacking: a.GetStackingStatus().Phase, Import: a.GetImportStatus(), Indexing: a.indexer.running(),
	}
	if _, err := os.Stat(prefs.RootFolder); err == nil && prefs.RootFolder != "" {
		o.Reachable = true
	}
	if prefs.RootFolder != "" {
		frames, root, err := a.mcpFilter(mcpserver.FrameFilter{Rejected: mcpserver.RejectedInclude})
		if err != nil {
			return nil, err
		}
		var kept, rejected []store.Frame
		for _, f := range frames {
			if f.Rejected {
				rejected = append(rejected, f)
				continue
			}
			kept = append(kept, f)
			if f.Public {
				o.Public++
			}
		}
		if o.Frames, err = mcpserver.Summarize(kept, []string{"type"}, root, time.Local); err != nil {
			return nil, err
		}
		o.Rejected = mcpserver.Sum(rejected, time.Local)
	}
	if projects, err := a.ListProjects(); err == nil {
		o.Projects = len(projects)
	}
	if q, err := a.GetStackQueue(); err == nil {
		o.Queue = len(q.Entries)
	}
	return o, nil
}

type mcpSearch struct {
	mcpserver.FrameFilter
	Sort   string `json:"sort,omitempty" jsonschema:"date (newest first, default), oldest, size (biggest first) or name"`
	Limit  int    `json:"limit,omitempty" jsonschema:"frames per page: 50 by default, 500 at most"`
	Offset int    `json:"offset,omitempty" jsonschema:"frames to skip, for the next pages"`
}

type mcpSearchResult struct {
	Total   mcpserver.Totals      `json:"total"` // of all pages
	Frames  []mcpserver.FrameInfo `json:"frames"`
	HasMore bool                  `json:"hasMore"`
}

func (a *App) mcpSearch(in mcpSearch) (any, error) {
	frames, _, err := a.mcpFilter(in.FrameFilter)
	if err != nil {
		return nil, err
	}
	if err := mcpserver.Sort(frames, in.Sort); err != nil {
		return nil, err
	}
	if in.Limit <= 0 {
		in.Limit = mcpPageDefault
	}
	from := min(max(in.Offset, 0), len(frames))
	to := min(from+min(in.Limit, mcpPageMax), len(frames))
	return mcpSearchResult{
		Total: mcpserver.Sum(frames, time.Local), Frames: frameInfos(frames[from:to]), HasMore: to < len(frames),
	}, nil
}

// mcpSummaryMax is how many groups summarize_frames returns.
const mcpSummaryMax = 300

type mcpSummarize struct {
	mcpserver.FrameFilter
	GroupBy []string `json:"groupBy,omitempty" jsonschema:"one or more of type (default), object, telescope, filter, night, month, year, folder"`
}

type mcpSummary struct {
	Total  mcpserver.Totals  `json:"total"`
	Groups []mcpserver.Group `json:"groups"` // biggest on disk first
	// LeftOut counts the groups beyond the first mcpSummaryMax.
	LeftOut int `json:"groupsLeftOut,omitempty"`
}

func (a *App) mcpSummarize(in mcpSummarize) (any, error) {
	frames, root, err := a.mcpFilter(in.FrameFilter)
	if err != nil {
		return nil, err
	}
	groups, err := mcpserver.Summarize(frames, in.GroupBy, root, time.Local)
	if err != nil {
		return nil, err
	}
	s := mcpSummary{Total: mcpserver.Sum(frames, time.Local), Groups: groups}
	if len(groups) > mcpSummaryMax {
		s.Groups, s.LeftOut = groups[:mcpSummaryMax], len(groups)-mcpSummaryMax
	}
	return s, nil
}

type mcpTargets struct {
	WithoutPicture bool    `json:"withoutPicture,omitempty" jsonschema:"only objects with no finished picture"`
	MinHours       float64 `json:"minHours,omitempty" jsonschema:"only objects with at least this much light exposure"`
	Limit          int     `json:"limit,omitempty" jsonschema:"100 by default"`
}

func (a *App) mcpTargets(in mcpTargets) (any, error) {
	frames, _, err := a.mcpFilter(mcpserver.FrameFilter{})
	if err != nil {
		return nil, err
	}
	out := []mcpserver.Target{}
	for _, t := range mcpserver.Targets(frames, time.Local) {
		if (in.WithoutPicture && t.Pictures > 0) || t.Lights.Hours < in.MinHours {
			continue
		}
		out = append(out, t)
	}
	total := len(out)
	if in.Limit <= 0 {
		in.Limit = 100
	}
	return map[string]any{"total": total, "targets": out[:min(in.Limit, total)]}, nil
}

type mcpView struct {
	Path string `json:"path" jsonschema:"a frame of the library, or a project's output file"`
	Size int    `json:"size,omitempty" jsonschema:"longest side in pixels: 512, 1024 (default) or 2048"`
}

func (a *App) mcpView(ctx context.Context, in mcpView) (any, error) {
	path := filepath.Clean(in.Path)
	known, err := a.store().HasFrame(path)
	if err != nil {
		return nil, err
	}
	if !known && !a.isProjectOutput(path) {
		return nil, errors.New("not a frame of the library, nor a project's output file")
	}
	req := previews.Request{Path: path, Raster: indexer.IsRasterFile(path), Size: 1024}
	if !req.Raster {
		if !indexer.IsFitsFile(path) {
			return nil, errors.New("not a picture")
		}
		req.Stretch = 2
	}
	if in.Size > 0 {
		req.Size = min(in.Size, 2048)
	}
	svc := a.images.Load()
	if svc == nil {
		return nil, errors.New("still starting: try again in a moment")
	}
	img, err := svc.Get(ctx, req)
	if err != nil {
		return nil, err
	}
	text := filepath.Base(path)
	if !req.Raster {
		text += " (stretched for display)"
	}
	return mcpserver.Image{Data: img.Data, Text: text}, nil
}

// isProjectOutput reports whether path is a file directly in a project's folder.
func (a *App) isProjectOutput(path string) bool {
	if _, err := a.projectByFolder(filepath.Dir(path)); err != nil {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

type mcpReject struct {
	mcpSelection
	Rejected bool `json:"rejected" jsonschema:"true to reject, false to restore"`
}

type mcpPublic struct {
	Paths  []string `json:"paths" jsonschema:"processed or image files"`
	Public bool     `json:"public"`
}

func (a *App) mcpSetPublic(in mcpPublic) (any, error) {
	frames, err := a.mcpSelect(mcpSelection{Paths: in.Paths})
	if err != nil {
		return nil, err
	}
	for _, f := range frames {
		if in.Public && f.FrameType != store.FrameTypeProcessed && f.FrameType != store.FrameTypeImage {
			return nil, fmt.Errorf("%s is a %s frame: only finished pictures (processed, image) can be public", f.NasPath, f.FrameType)
		}
		if in.Public && f.Rejected {
			return nil, fmt.Errorf("%s is rejected", f.NasPath)
		}
	}
	if err := a.SetFilesPublic(framePaths(frames), in.Public); err != nil {
		return nil, err
	}
	return map[string]any{"changed": len(frames), "public": in.Public}, nil
}

type mcpFrameInfo struct {
	Paths     []string `json:"paths"`
	Type      string   `json:"type,omitempty" jsonschema:"light, dark, flat, bias, stacked, processed or image"`
	Object    string   `json:"object,omitempty"`
	Telescope string   `json:"telescope,omitempty"`
	Filter    string   `json:"filter,omitempty"`
}

func (a *App) mcpSetInfo(in mcpFrameInfo) (any, error) {
	if in.Type != "" {
		if _, err := (mcpserver.FrameFilter{Types: []string{in.Type}}).Apply(nil, "", nil); err != nil {
			return nil, err
		}
	}
	meta := store.FrameMeta{Object: in.Object, Telescope: in.Telescope, Filter: in.Filter}
	if in.Type == "" && meta == (store.FrameMeta{}) {
		return nil, errors.New("nothing to change")
	}
	frames, err := a.mcpSelect(mcpSelection{Paths: in.Paths})
	if err != nil {
		return nil, err
	}
	for _, f := range frames {
		if in.Type != "" {
			if err := a.SetFrameType(f.NasPath, in.Type); err != nil {
				return nil, err
			}
		}
		if meta != (store.FrameMeta{}) {
			if err := a.UpdateFrameMeta(f.NasPath, meta); err != nil {
				return nil, err
			}
		}
	}
	return map[string]any{"changed": len(frames)}, nil
}

type mcpRename struct {
	Path string `json:"path"`
	Name string `json:"name" jsonschema:"new file name, without a folder, with the same extension"`
}

func (a *App) mcpRename(in mcpRename) (any, error) {
	frames, err := a.mcpSelect(mcpSelection{Paths: []string{in.Path}})
	if err != nil {
		return nil, err
	}
	old := frames[0].NasPath
	if in.Name == "" || in.Name != filepath.Base(in.Name) || strings.ContainsAny(in.Name, `/\`) || strings.HasPrefix(in.Name, ".") {
		return nil, fmt.Errorf("%q is not a file name", in.Name)
	}
	if !strings.EqualFold(filepath.Ext(in.Name), filepath.Ext(old)) {
		return nil, fmt.Errorf("the extension must stay %s", filepath.Ext(old))
	}
	if _, err := os.Lstat(filepath.Join(filepath.Dir(old), in.Name)); err == nil {
		return nil, fmt.Errorf("there is already a file called %s", in.Name)
	}
	path, err := a.RenameFrame(old, in.Name)
	if err != nil {
		return nil, err
	}
	return map[string]any{"path": path}, nil
}

type mcpDelete struct {
	mcpSelection
	DryRun *bool `json:"dryRun,omitempty" jsonschema:"true (default) only says what would be deleted; false deletes it"`
}

// mcpDelete deletes rejected frames only: rejecting comes first, so the user
// can look at what is about to go in Eirin's Rejected view.
func (a *App) mcpDelete(in mcpDelete) (any, error) {
	if in.Filter != nil {
		in.Filter.Rejected = mcpserver.RejectedOnly
	}
	frames, err := a.mcpSelect(in.mcpSelection)
	if err != nil {
		return nil, err
	}
	for _, f := range frames {
		if !f.Rejected {
			return nil, fmt.Errorf("%s isn't rejected: only rejected frames can be deleted (nothing was done)", f.NasPath)
		}
	}
	total := mcpserver.Sum(frames, time.Local)
	if in.DryRun == nil || *in.DryRun {
		return map[string]any{
			"dryRun": true, "wouldDelete": total, "examples": frameInfos(frames[:min(len(frames), 10)]),
		}, nil
	}
	if err := a.BatchHardDeleteFiles(framePaths(frames)); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": total}, nil
}

type mcpImport struct {
	Folder string `json:"sourceFolder" jsonschema:"absolute path to copy from, e.g. the mounted Seestar's MyWorks folder"`
}

func (in mcpImport) check() error {
	if !filepath.IsAbs(in.Folder) {
		return errors.New("sourceFolder must be an absolute path")
	}
	if info, err := os.Stat(in.Folder); err != nil || !info.IsDir() {
		return fmt.Errorf("no folder at %s: is the telescope connected?", in.Folder)
	}
	return nil
}

func (a *App) mcpPreviewImport(in mcpImport) (any, error) {
	if err := in.check(); err != nil {
		return nil, err
	}
	found, err := a.ScanImportCandidates(in.Folder, mcpImportExtensions)
	if err != nil {
		return nil, err
	}
	type folder struct {
		Files  int     `json:"files"`
		SizeGB float64 `json:"sizeGB"`
	}
	byDir := map[string]folder{}
	var bytes int64
	for _, c := range found {
		bytes += c.FileSize
		d := byDir[filepath.Dir(c.RelativePath)]
		d.Files++
		d.SizeGB += float64(c.FileSize) / 1e9
		byDir[filepath.Dir(c.RelativePath)] = d
	}
	return map[string]any{"newFiles": len(found), "sizeGB": float64(bytes) / 1e9, "folders": byDir}, nil
}

func (a *App) addLibraryTools(r *mcpserver.Registry) {
	library := []string{eventLibrary}

	mcpTool(r, "get_overview", "Overview",
		"The library and app at a glance: folders, frames per type, rejected and public files, projects, stack queue, running jobs, and what you are allowed to do.",
		func(context.Context, mcpNothing) (any, error) { return a.mcpOverview() })
	mcpTool(r, "list_targets", "List targets",
		"The library per object: light exposure, nights, telescopes and filters, stacks and finished pictures. The way to find targets worth a new project.",
		func(_ context.Context, in mcpTargets) (any, error) { return a.mcpTargets(in) })
	mcpTool(r, "summarize_frames", "Summarize frames",
		"Counts, disk space, exposure and nights of the frames a filter matches, grouped as asked (e.g. old lights by object and year).",
		func(_ context.Context, in mcpSummarize) (any, error) { return a.mcpSummarize(in) })
	mcpTool(r, "search_frames", "Search frames",
		"The frames a filter matches, a page at a time, with their paths and measurements.",
		func(_ context.Context, in mcpSearch) (any, error) { return a.mcpSearch(in) })
	mcpTool(r, "view_picture", "View a picture",
		"Look at a frame, a stack or a finished picture (FITS are stretched for display).",
		a.mcpView)

	mcpChange(a, r, mcpserver.AccessWrite, library, "set_rejected", "Reject or restore frames",
		"Reject frames (hidden from the library, files untouched) or restore them.",
		func(_ context.Context, in mcpReject) (any, error) {
			if !in.Rejected && in.Filter != nil {
				in.Filter.Rejected = mcpserver.RejectedOnly
			}
			frames, err := a.mcpSelect(in.mcpSelection)
			if err != nil {
				return nil, err
			}
			if in.Rejected {
				err = a.BatchRejectFiles(framePaths(frames))
			} else {
				err = a.BatchUnrejectFiles(framePaths(frames))
			}
			return map[string]any{"changed": len(frames), "rejected": in.Rejected}, err
		})
	mcpChange(a, r, mcpserver.AccessWrite, library, "set_public", "Show or hide in the public gallery",
		"Mark finished pictures public (anyone can see them in the user's gallery) or private again. A picture's FITS and its export change together.",
		func(_ context.Context, in mcpPublic) (any, error) { return a.mcpSetPublic(in) })
	mcpChange(a, r, mcpserver.AccessWrite, library, "set_frame_info", "Correct frame details",
		"Correct the type, object, telescope or filter Eirin has for frames. The files themselves don't change.",
		func(_ context.Context, in mcpFrameInfo) (any, error) { return a.mcpSetInfo(in) })
	mcpChange(a, r, mcpserver.AccessWrite, library, "rename_frame", "Rename a file",
		"Rename a file of the library, in its folder. Projects that link to it lose the link.",
		func(_ context.Context, in mcpRename) (any, error) { return a.mcpRename(in) })
	mcpChange(a, r, mcpserver.AccessWrite, nil, "scan_library", "Scan for new files",
		"Look for files added to the library folder outside Eirin. Runs in the background: see get_overview.",
		func(context.Context, mcpNothing) (any, error) {
			root, err := a.mcpRoot()
			if err != nil {
				return nil, err
			}
			if a.indexer.running() {
				return nil, errors.New("a scan is already running")
			}
			a.BuildIndex(root, false)
			return map[string]any{"started": true}, nil
		})
	mcpTool(r, "preview_import", "Look for files to import",
		"What start_import would copy from a folder: files whose name isn't in the library yet.",
		func(_ context.Context, in mcpImport) (any, error) { return a.mcpPreviewImport(in) })
	mcpChange(a, r, mcpserver.AccessWrite, nil, "start_import", "Import files",
		"Copy new FITS and picture files from a folder (the telescope) to the library. Nothing is deleted from the source. Runs in the background: see get_overview.",
		func(_ context.Context, in mcpImport) (any, error) {
			if err := in.check(); err != nil {
				return nil, err
			}
			if err := a.StartImport(in.Folder, mcpImportExtensions, false); err != nil {
				return nil, err
			}
			return map[string]any{"started": true}, nil
		})
	mcpChange(a, r, mcpserver.AccessDelete, library, "delete_rejected_frames", "Delete rejected frames",
		"Delete rejected frames from the library folder for good. By default a dry run: show the user what would go and only then repeat it with dryRun false.",
		func(_ context.Context, in mcpDelete) (any, error) { return a.mcpDelete(in) })
}

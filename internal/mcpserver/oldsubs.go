package mcpserver

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/store"
	"github.com/hawawa4/eirin/internal/universe"
)

// OldSubs are the light frames of one target (object, telescope, optical
// filter and folder) up to some night: what one stack can replace.
type OldSubs struct {
	// Key names the target in later calls.
	Key       string `json:"key"`
	Object    string `json:"object"`
	Telescope string `json:"telescope"`
	Filter    string `json:"filter,omitempty"`
	Folder    string `json:"folder"` // relative to the library
	Totals
	// Exposures counts the subs per exposure time ("20s": 126).
	Exposures map[string]int `json:"exposures"`
	// Rejected and Later count the target's rejected subs up to that night, and
	// its subs from later nights. Neither are among the frames.
	Rejected int `json:"rejectedSubs,omitempty"`
	Later    int `json:"laterSubs,omitempty"`
	// Unreadable are damaged subs: they aren't among the frames either.
	Unreadable []string `json:"unreadableSubs,omitempty"`
	// Pictures counts the object's finished pictures, of any telescope.
	Pictures int `json:"finishedPictures"`

	Subs []store.Frame `json:"-"`
}

// GroupOldSubs groups the lights of frames up to the night to (YYYY-MM-DD) by
// target, biggest on disk first. Subs without a date are in none.
func GroupOldSubs(frames []store.Frame, to, root string, loc *time.Location) []OldSubs {
	groups := map[string]*OldSubs{}
	pictures := map[string]map[string]bool{}
	for _, f := range frames {
		object := universe.NormalizeName(f.Object)
		if f.FrameType == store.FrameTypeProcessed || f.FrameType == store.FrameTypeImage {
			if !f.Rejected {
				if pictures[object] == nil {
					pictures[object] = map[string]bool{}
				}
				// A FITS and its export, side by side, are one picture.
				pictures[object][strings.TrimSuffix(f.NasPath, filepath.Ext(f.NasPath))] = true
			}
			continue
		}
		n := night(f, loc)
		if f.FrameType != store.FrameTypeLight || n == "" {
			continue
		}
		folder, err := filepath.Rel(root, filepath.Dir(f.NasPath))
		if err != nil {
			continue
		}
		key := strings.Join([]string{folder, f.Object, f.Telescope, f.Filter}, "|")
		g := groups[key]
		if g == nil {
			g = &OldSubs{Key: key, Object: f.Object, Telescope: f.Telescope, Filter: f.Filter, Folder: folder, Exposures: map[string]int{}}
			groups[key] = g
		}
		switch {
		case n > to:
			g.Later++
		case f.Rejected:
			g.Rejected++
		case f.AnalysisError != "":
			g.Unreadable = append(g.Unreadable, f.NasPath)
		default:
			g.Subs = append(g.Subs, f)
			g.Exposures[fmt.Sprintf("%gs", f.ExpTime)]++
		}
	}
	out := []OldSubs{}
	for _, g := range groups {
		if len(g.Subs) == 0 {
			continue
		}
		g.Totals = Sum(g.Subs, loc)
		g.Pictures = len(pictures[universe.NormalizeName(g.Object)])
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].SizeGB != out[j].SizeGB {
			return out[i].SizeGB > out[j].SizeGB
		}
		return out[i].Key < out[j].Key
	})
	return out
}

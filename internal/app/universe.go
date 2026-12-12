package app

import (
	"errors"
	"log/slog"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/hawawa4/eirin/internal/linkedimg"
	"github.com/hawawa4/eirin/internal/stacking"
	"github.com/hawawa4/eirin/internal/universe"
)

// The Universe view shows the public pictures in 3-D, each object at its
// distance from the Sun. The logic is in internal/universe; this is the
// Wails layer.

// UniversePicture is one picture of a Universe target.
type UniversePicture struct {
	// Path is the picture's key (its primary file; an opaque id in the
	// gallery). ImgPath / HQPath are its export and processed FITS, as in
	// LibraryFrame.
	Path    string `json:"path"`
	ImgPath string `json:"imgPath"`
	HQPath  string `json:"hqPath"`
	// Name is the file name (empty in the gallery, which never shows one).
	Name string `json:"name"`
	Date string `json:"date"` // DATE-OBS
	// Solved: it has a plate solution, so the Sky Atlas can show it.
	Solved bool `json:"solved"`
}

// UniverseTarget is one object of the user's in the Universe view.
type UniverseTarget struct {
	Key      string `json:"key"`
	Name     string `json:"name"`
	Category string `json:"category"` // galaxy | nebula | cluster | star | other
	// RA/Dec (J2000) and galactic L/B, in degrees.
	RA  float64 `json:"ra"`
	Dec float64 `json:"dec"`
	L   float64 `json:"l"`
	B   float64 `json:"b"`
	// DistanceLY is the distance from the Sun in light years, 0 if unknown;
	// DistSource says where it comes from ("catalog", "user" or "").
	DistanceLY float64 `json:"distanceLy"`
	DistSource string  `json:"distSource"`
	// Names are the object names its pictures carry.
	Names []string `json:"names"`
	// Pictures are newest first.
	Pictures []UniversePicture `json:"pictures"`
	// Hours and Nights are the integration of its non-rejected lights
	// (desktop only; 0 in the gallery, whose snapshot has no lights).
	Hours  float64 `json:"hours"`
	Nights int     `json:"nights"`
}

// GetUniverse returns the public pictures under rootPath grouped into
// targets, as GetAtlasIndex picks them. Unlike the Atlas, a picture needs no
// plate solution: a header pointing, or an object name the catalog knows, is
// enough to place it.
func (a *App) GetUniverse(rootPath string) []UniverseTarget {
	st := a.store()
	if st == nil || rootPath == "" {
		return nil
	}
	pics, err := a.finalPictures(rootPath)
	if err != nil {
		slog.Error("universe: reading pictures", "err", err)
		return nil
	}
	var public []linkedimg.Picture
	for _, p := range pics {
		if p.Public() {
			public = append(public, p)
		}
	}
	dists, err := st.GetObjectDistances()
	if err != nil {
		slog.Warn("universe: reading user distances", "err", err)
	}
	var effort map[string]universe.Effort
	if lights, err := st.GetLightExposures(rootPath); err != nil {
		slog.Warn("universe: reading lights", "err", err)
	} else {
		ls := make([]universe.Light, len(lights))
		for i, l := range lights {
			night := stacking.NightOf(l.DateObs, time.Local)
			if night == stacking.NoNight {
				night = ""
			}
			ls[i] = universe.Light{Object: l.Object, ExpTime: l.ExpTime, Night: night}
		}
		effort = universe.Integration(ls)
	}
	return buildUniverse(public, dists, effort, func(path string) string { return path }, true)
}

// buildUniverse groups pictures into targets. id maps a library path to what
// the client may see (the path itself, or an opaque id in the gallery);
// withNames says whether file names may be shown.
func buildUniverse(pics []linkedimg.Picture, dists map[string]float64, effort map[string]universe.Effort,
	id func(string) string, withNames bool) []UniverseTarget {
	byID := make(map[string]linkedimg.Picture, len(pics))
	in := make([]universe.Picture, 0, len(pics))
	for _, p := range pics {
		f := p.Primary()
		ra, dec := derefFloat(f.RA), derefFloat(f.Dec)
		byID[f.NasPath] = p
		in = append(in, universe.Picture{
			ID:     f.NasPath,
			Object: f.Object,
			RA:     ra,
			Dec:    dec,
			HasPos: f.RA != nil && f.Dec != nil && (ra != 0 || dec != 0),
			Date:   f.DateObs,
		})
	}

	targets := universe.Group(in, dists)
	out := make([]UniverseTarget, 0, len(targets))
	for _, t := range targets {
		ut := UniverseTarget{
			Key:        t.Key,
			Name:       t.Name,
			Category:   t.Category,
			RA:         t.RA,
			Dec:        t.Dec,
			L:          t.L,
			B:          t.B,
			DistanceLY: t.DistanceLY,
			DistSource: t.DistSource,
			Names:      t.Names,
			Hours:      math.Round(effort[t.Key].Hours*100) / 100,
			Nights:     effort[t.Key].Nights,
		}
		if pic, ok := strings.CutPrefix(t.Key, "pic:"); ok {
			ut.Key = "pic:" + id(pic) // never a real path in the gallery
		}
		if ut.Names == nil {
			ut.Names = []string{}
		}
		if ut.Name == "" {
			ut.Name = "Untitled"
		}
		for _, pid := range t.Pictures {
			p := byID[pid]
			f := p.Primary()
			up := UniversePicture{
				Path:   id(f.NasPath),
				Date:   f.DateObs,
				Solved: derefFloat(f.RA) != 0 && derefFloat(f.PixelScale) != 0,
			}
			if p.Img != nil {
				up.ImgPath = id(p.Img.NasPath)
			}
			if p.Proc != nil {
				up.HQPath = id(p.Proc.NasPath)
			}
			if withNames {
				up.Name = filepath.Base(f.NasPath)
			}
			ut.Pictures = append(ut.Pictures, up)
		}
		out = append(out, ut)
	}
	return out
}

// SetObjectDistance sets the distance (light years) of a Universe target by
// its key, for objects the catalog lacks or gets wrong; ly <= 0 forgets it.
func (a *App) SetObjectDistance(key string, ly float64) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	st := a.store()
	if st == nil {
		return nil
	}
	key = strings.TrimSpace(key)
	if key == "" || strings.HasPrefix(key, "pic:") {
		return errors.New("only a named object can have a distance")
	}
	if math.IsNaN(ly) || math.IsInf(ly, 0) || ly > 1e11 {
		return errors.New("distance out of range")
	}
	if err := st.SetObjectDistance(key, ly); err != nil {
		return err
	}
	a.emitEvent("universe:updated", nil)
	return nil
}

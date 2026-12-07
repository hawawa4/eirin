// Package linkedimg groups the final files of the library into pictures.
//
// A finished picture often exists twice: the processed FITS (full dynamic
// range, "high quality", heavy) and an export of it as PNG/JPEG/TIFF (light).
// A Picture is that pair, and either half can be missing. Files are paired by
// the user's manual links first, then by name: an export sits next to its FITS
// with the same file name (indexer.FITSTwins).
package linkedimg

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hawawa4/eirin/internal/indexer"
	"github.com/hawawa4/eirin/internal/store"
)

// Picture is one finished picture: its processed FITS and/or its image export.
type Picture struct {
	// Proc is the processed FITS; nil when the picture only exists as an export.
	Proc *store.Frame
	// Img is the PNG/JPEG/TIFF export; nil when there is only the FITS.
	Img *store.Frame
}

// Key identifies the picture: the path of its FITS, or of its image when it has none.
func (p Picture) Key() string {
	if p.Proc != nil {
		return p.Proc.NasPath
	}
	return p.Img.NasPath
}

// Public is whether the user marked the picture for the public gallery: either file counts.
func (p Picture) Public() bool {
	return (p.Proc != nil && p.Proc.Public) || (p.Img != nil && p.Img.Public)
}

// Primary is the frame that describes the picture (object, date, …): the FITS
// when there is one (it has the real header), else the export.
func (p Picture) Primary() *store.Frame {
	if p.Proc != nil {
		return p.Proc
	}
	return p.Img
}

// Files returns the picture's frames, FITS first.
func (p Picture) Files() []*store.Frame {
	var out []*store.Frame
	if p.Proc != nil {
		out = append(out, p.Proc)
	}
	if p.Img != nil {
		out = append(out, p.Img)
	}
	return out
}

// IsProc reports whether f is a finished FITS that belongs in a Picture.
func IsProc(f store.Frame) bool {
	return f.FrameType == store.FrameTypeProcessed && indexer.IsFitsFile(f.NasPath)
}

// IsImg reports whether f is a raster export that belongs in a Picture.
func IsImg(f store.Frame) bool {
	return f.FrameType == store.FrameTypeImage && indexer.IsRasterFile(f.NasPath)
}

// rasterRank orders exports of the same FITS: the one a browser shows best wins.
func rasterRank(path string) int {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".png":
		return 0
	case ".jpg", ".jpeg":
		return 1
	}
	return 2 // TIFF and the rest
}

// Build pairs the final files among frames (anything else, and rejected
// frames, is ignored). links are the manual links (store.GetImageLinks): raster
// path → FITS path, or store.NoProc to keep a raster out of name pairing.
// A second export of a FITS that already has its picture is dropped: it is the
// same picture again. The result is sorted by key.
func Build(frames []store.Frame, links map[string]string) []Picture {
	var procs, imgs []*store.Frame
	procByPath := map[string]*store.Frame{}
	for i := range frames {
		f := &frames[i]
		if f.Rejected {
			continue
		}
		switch {
		case IsProc(*f):
			procs = append(procs, f)
			procByPath[f.NasPath] = f
		case IsImg(*f):
			imgs = append(imgs, f)
		}
	}
	// Exports in a fixed order, so which of several twins wins never varies.
	slices.SortFunc(imgs, func(a, b *store.Frame) int {
		return cmp.Or(cmp.Compare(rasterRank(a.NasPath), rasterRank(b.NasPath)), strings.Compare(a.NasPath, b.NasPath))
	})

	pairs := map[string]*store.Frame{} // FITS path → export
	claimed := map[*store.Frame]bool{} // exports placed (or dropped)
	// Manual links first.
	for _, img := range imgs {
		p, ok := links[img.NasPath]
		if !ok || p == store.NoProc {
			continue
		}
		if _, ok := procByPath[p]; ok && pairs[p] == nil {
			pairs[p] = img
			claimed[img] = true
		}
	}
	// Then by name.
	for _, img := range imgs {
		if claimed[img] || links[img.NasPath] == store.NoProc {
			continue
		}
		for _, twin := range indexer.FITSTwins(img.NasPath) {
			if _, ok := procByPath[twin]; !ok {
				continue
			}
			if pairs[twin] == nil {
				pairs[twin] = img
			}
			claimed[img] = true // paired, or a duplicate export of a paired FITS
			break
		}
	}

	out := make([]Picture, 0, len(procs)+len(imgs))
	for _, p := range procs {
		out = append(out, Picture{Proc: p, Img: pairs[p.NasPath]})
	}
	for _, img := range imgs {
		if !claimed[img] {
			out = append(out, Picture{Img: img})
		}
	}
	slices.SortFunc(out, func(a, b Picture) int { return strings.Compare(a.Key(), b.Key()) })
	return out
}

// PartnerOf returns the file path paired with path in pics ("" when it has none).
func PartnerOf(pics []Picture, path string) string {
	for _, p := range pics {
		if p.Proc == nil || p.Img == nil {
			continue
		}
		switch path {
		case p.Proc.NasPath:
			return p.Img.NasPath
		case p.Img.NasPath:
			return p.Proc.NasPath
		}
	}
	return ""
}

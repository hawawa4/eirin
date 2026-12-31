package app

import (
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"

	"github.com/hawawa4/eirin/internal/gallery"
	"github.com/hawawa4/eirin/internal/linkedimg"
	"github.com/hawawa4/eirin/internal/store"
)

// A picture is a finished image as the user sees it: its processed FITS (the
// "high quality" one) and its PNG/JPEG/TIFF export, either of which may be
// missing (internal/linkedimg). The viewers (Slideshow, Sky Atlas, gallery)
// show the export by default and the FITS on request; the Library lists the
// files and shows how they are linked.

// finalFrames returns the processed and image frames under root.
func (a *App) finalFrames(root string) ([]store.Frame, error) {
	st := a.store()
	if st == nil || root == "" {
		return nil, nil
	}
	procs, err := st.GetFramesUnderByType(root, store.FrameTypeProcessed)
	if err != nil {
		return nil, err
	}
	imgs, err := st.GetFramesUnderByType(root, store.FrameTypeImage)
	if err != nil {
		return nil, err
	}
	return append(procs, imgs...), nil
}

// finalPictures pairs the final files under root.
func (a *App) finalPictures(root string) ([]linkedimg.Picture, error) {
	frames, err := a.finalFrames(root)
	if err != nil {
		return nil, err
	}
	links, err := a.store().GetImageLinks()
	if err != nil {
		return nil, err
	}
	return linkedimg.Build(frames, links), nil
}

// describePicture works out a picture's capture details from its primary file.
func describePicture(f *store.Frame) gallery.Details {
	return gallery.Describe(filepath.Base(f.NasPath), gallery.Header{
		Telescope: f.Telescope, Filter: f.Filter, DateObs: f.DateObs,
		ExpTime: f.ExpTime, Livetime: f.Livetime, StackCount: f.StackCount,
	})
}

// pictureFrame is the LibraryFrame that stands for a picture: the primary
// file's data, carrying both paths.
func pictureFrame(p linkedimg.Picture) LibraryFrame {
	lf := toLibraryFrame(*p.Primary())
	lf.IsPublic = p.Public()
	if p.Img != nil {
		lf.ImgPath = p.Img.NasPath
	}
	if p.Proc != nil {
		lf.HQPath = p.Proc.NasPath
	}
	return lf
}

// GetPictures returns the finished pictures under rootPath, one per picture
// (not per file), for the Slideshow: the file data of the FITS (or of the
// export when there is no FITS), with ImgPath / HQPath telling which files it
// has.
func (a *App) GetPictures(rootPath string) ([]LibraryFrame, error) {
	pics, err := a.finalPictures(rootPath)
	if err != nil {
		slog.Error("pictures: get", "err", err)
		return nil, fmt.Errorf("reading library: %w", err)
	}
	out := make([]LibraryFrame, 0, len(pics))
	for _, p := range pics {
		out = append(out, pictureFrame(p))
	}
	return out, nil
}

// annotateLinks fills ImgPath / HQPath of the final files in lfs (the Library
// rows), so the UI can show which file each one is linked to.
func (a *App) annotateLinks(root string, lfs []LibraryFrame) {
	if !slices.ContainsFunc(lfs, func(f LibraryFrame) bool {
		return f.FrameType == store.FrameTypeProcessed || f.FrameType == store.FrameTypeImage
	}) {
		return
	}
	pics, err := a.finalPictures(root)
	if err != nil {
		slog.Warn("pictures: linking library rows", "err", err)
		return
	}
	byFile := map[string]linkedimg.Picture{}
	for _, p := range pics {
		for _, f := range p.Files() {
			byFile[f.NasPath] = p
		}
	}
	for i := range lfs {
		p, ok := byFile[lfs[i].NasPath]
		if !ok {
			continue
		}
		if p.Img != nil {
			lfs[i].ImgPath = p.Img.NasPath
		}
		if p.Proc != nil {
			lfs[i].HQPath = p.Proc.NasPath
		}
	}
}

// LinkImages makes imgPath (a PNG/JPEG/TIFF) the image of the processed FITS
// procPath, replacing whatever either was linked to. It is for exports whose
// name doesn't match their FITS; matching names pair by themselves. A public
// picture stays public with both files.
func (a *App) LinkImages(procPath, imgPath string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	st := a.store()
	if st == nil {
		return nil
	}
	got, err := st.GetFrames([]string{procPath, imgPath})
	if err != nil {
		return err
	}
	proc, okP := got[procPath]
	img, okI := got[imgPath]
	if !okP || !okI || !linkedimg.IsProc(proc) || !linkedimg.IsImg(img) {
		return errors.New("link a processed FITS with a PNG/JPEG/TIFF image")
	}
	if err := st.SetImageLink(imgPath, procPath); err != nil {
		return err
	}
	a.syncPublicPairs()
	a.emitEvent("library:updated", nil)
	return nil
}

// UnlinkImages separates a picture's files: path is either of them. The image
// stops being paired with the FITS, by name too, until it is linked again.
func (a *App) UnlinkImages(path string) error {
	if err := a.requireWritable(); err != nil {
		return err
	}
	st := a.store()
	if st == nil {
		return nil
	}
	root := st.Load().RootFolder
	pics, err := a.finalPictures(root)
	if err != nil {
		return err
	}
	for _, p := range pics {
		if p.Proc == nil || p.Img == nil || (p.Proc.NasPath != path && p.Img.NasPath != path) {
			continue
		}
		if err := st.SetImageLink(p.Img.NasPath, store.NoProc); err != nil {
			return err
		}
		a.emitEvent("library:updated", nil)
		return nil
	}
	return nil
}

// withPartners adds, for each path that is part of a picture, the other file
// of that picture. Public marks follow the picture, not the file.
func (a *App) withPartners(paths []string) []string {
	st := a.store()
	if st == nil {
		return paths
	}
	pics, err := a.finalPictures(st.Load().RootFolder)
	if err != nil {
		slog.Warn("pictures: finding partners", "err", err)
		return paths
	}
	out := slices.Clone(paths)
	for _, p := range paths {
		if partner := linkedimg.PartnerOf(pics, p); partner != "" && !slices.Contains(out, partner) {
			out = append(out, partner)
		}
	}
	return out
}

// syncPublicPairs makes both files of a public picture public, so the server
// snapshot (which only keeps public files) has them both. It covers an export
// made after its FITS was published.
func (a *App) syncPublicPairs() {
	st := a.store()
	if st == nil {
		return
	}
	pics, err := a.finalPictures(st.Load().RootFolder)
	if err != nil {
		slog.Warn("pictures: syncing public marks", "err", err)
		return
	}
	var missing []string
	for _, p := range pics {
		if !p.Public() {
			continue
		}
		for _, f := range p.Files() {
			if !f.Public {
				missing = append(missing, f.NasPath)
			}
		}
	}
	if err := st.SetFramesPublic(missing, true); err != nil {
		slog.Warn("pictures: syncing public marks", "err", err)
	}
}

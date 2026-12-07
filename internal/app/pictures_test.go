package app

import (
	"testing"

	"github.com/hawawa4/eirin/internal/store"
)

// finalsApp indexes a FITS, its export, and an export with a different name.
func finalsApp(t *testing.T) (a *App, fits, export, edit string) {
	t.Helper()
	skipInServer(t)
	a = newTestApp(t)
	must(t, a.store().Set(store.KeyRootFolder, "/nas"))
	fits, export, edit = "/nas/M 31/M31_final.fit", "/nas/M 31/M31_final.png", "/nas/M 31/export.jpg"
	must(t, a.store().UpsertFrame(fits, store.Frame{FrameType: store.FrameTypeProcessed, Object: "M 31"}))
	must(t, a.store().UpsertFrame(export, store.Frame{FrameType: store.FrameTypeImage, Object: "M 31"}))
	must(t, a.store().UpsertFrame(edit, store.Frame{FrameType: store.FrameTypeImage, Object: "M 31"}))
	return a, fits, export, edit
}

func TestGetPicturesPairsFilesByName(t *testing.T) {
	a, fits, export, edit := finalsApp(t)
	pics, err := a.GetPictures("/nas")
	must(t, err)
	if len(pics) != 2 {
		t.Fatalf("pictures = %+v, want the pair and the stray export", pics)
	}
	for _, p := range pics {
		switch p.NasPath {
		case fits:
			if p.HQPath != fits || p.ImgPath != export {
				t.Errorf("pair = %+v", p)
			}
		case edit:
			if p.HQPath != "" || p.ImgPath != edit {
				t.Errorf("stray export = %+v", p)
			}
		default:
			t.Errorf("unexpected picture %s", p.NasPath)
		}
	}
}

func TestPublicFollowsThePicture(t *testing.T) {
	a, fits, export, edit := finalsApp(t)
	must(t, a.SetFilesPublic([]string{export}, true)) // marking the export marks the FITS
	frames, err := a.store().GetFrames([]string{fits, export, edit})
	must(t, err)
	if !frames[fits].Public || !frames[export].Public || frames[edit].Public {
		t.Errorf("public marks = %v %v %v, want true true false", frames[fits].Public, frames[export].Public, frames[edit].Public)
	}
	// An export that shows up later joins the public picture.
	late := "/nas/M 31/M31_final.tif"
	must(t, a.store().UpsertFrame(late, store.Frame{FrameType: store.FrameTypeImage}))
	must(t, a.SetFilesPublic([]string{fits}, true))
	must(t, a.SetFilesPublic([]string{fits}, false)) // and unmarking takes the pair along
	frames, err = a.store().GetFrames([]string{fits, export})
	must(t, err)
	if frames[fits].Public || frames[export].Public {
		t.Error("unmarking the FITS left its export public")
	}
}

func TestLinkAndUnlinkImages(t *testing.T) {
	a, fits, export, edit := finalsApp(t)
	must(t, a.SetFilesPublic([]string{fits}, true))

	if err := a.LinkImages(export, edit); err == nil {
		t.Error("linking two images must be refused")
	}
	must(t, a.LinkImages(fits, edit)) // the hand-picked export replaces the name twin
	pics, err := a.GetPictures("/nas")
	must(t, err)
	if len(pics) != 1 || pics[0].ImgPath != edit || pics[0].HQPath != fits {
		t.Fatalf("pictures after linking = %+v, want one pair with %s", pics, edit)
	}
	if f, _ := a.store().GetFrames([]string{edit}); !f[edit].Public {
		t.Error("a linked export of a public picture must be public")
	}

	must(t, a.UnlinkImages(edit))
	pics, err = a.GetPictures("/nas")
	must(t, err)
	if len(pics) != 2 {
		t.Fatalf("pictures after unlinking = %+v, want the FITS (paired with its name twin) and the stray", pics)
	}
}

func TestLibraryRowsKnowTheirPicture(t *testing.T) {
	a, fits, export, _ := finalsApp(t)
	frames, err := a.GetLibraryFrames("/nas")
	must(t, err)
	for _, f := range frames {
		if f.NasPath == export && (f.HQPath != fits || f.ImgPath != export) {
			t.Errorf("export row = %+v, want it linked to the FITS", f)
		}
	}
}

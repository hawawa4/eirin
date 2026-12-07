package linkedimg

import (
	"testing"

	"github.com/hawawa4/eirin/internal/store"
)

func fits(p string) store.Frame { return store.Frame{NasPath: p, FrameType: store.FrameTypeProcessed} }
func img(p string) store.Frame  { return store.Frame{NasPath: p, FrameType: store.FrameTypeImage} }

func keys(pics []Picture) []string {
	var out []string
	for _, p := range pics {
		s := ""
		if p.Proc != nil {
			s += p.Proc.NasPath
		}
		s += "|"
		if p.Img != nil {
			s += p.Img.NasPath
		}
		out = append(out, s)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestBuildPairsByName(t *testing.T) {
	frames := []store.Frame{
		fits("/r/M31_final.fit"), img("/r/M31_final.png"), // paired
		fits("/r/M42_final.fit"), // no export
		img("/r/M45.jpg"),        // no FITS
		{NasPath: "/r/sub.fit", FrameType: store.FrameTypeLight},
	}
	got := keys(Build(frames, nil))
	want := []string{"/r/M31_final.fit|/r/M31_final.png", "/r/M42_final.fit|", "|/r/M45.jpg"}
	if !equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestBuildManualLinkAndUnlink(t *testing.T) {
	frames := []store.Frame{
		fits("/r/a_final.fit"), img("/r/a_final.png"), img("/r/edit.png"),
		fits("/r/b_final.fit"), img("/r/b_final.png"),
	}
	links := map[string]string{
		"/r/edit.png":    "/r/a_final.fit", // wins over the name twin
		"/r/b_final.png": store.NoProc,     // kept apart on purpose
	}
	got := keys(Build(frames, links))
	want := []string{
		"/r/a_final.fit|/r/edit.png",
		"/r/b_final.fit|",
		"|/r/b_final.png", // the name twin of a_final is a duplicate and is dropped
	}
	// a_final.png is the same picture again, so it's dropped; b_final.png stands alone.
	if !equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestBuildDuplicateExportsAndRejected(t *testing.T) {
	rej := img("/r/x.png")
	rej.Rejected = true
	frames := []store.Frame{fits("/r/x.fit"), rej, img("/r/x.jpg"), img("/r/x.tif")}
	got := keys(Build(frames, nil))
	want := []string{"/r/x.fit|/r/x.jpg"} // the rejected PNG is ignored; JPEG beats TIFF
	if !equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestPictureHelpers(t *testing.T) {
	f, i := fits("/r/a.fit"), img("/r/a.png")
	i.Public = true
	p := Build([]store.Frame{f, i}, nil)
	if len(p) != 1 || !p[0].Public() || p[0].Primary().NasPath != "/r/a.fit" || p[0].Key() != "/r/a.fit" {
		t.Fatalf("unexpected picture %+v", p)
	}
	if PartnerOf(p, "/r/a.png") != "/r/a.fit" || PartnerOf(p, "/r/a.fit") != "/r/a.png" || PartnerOf(p, "/x") != "" {
		t.Error("PartnerOf")
	}
}

package indexer

import (
	"slices"
	"testing"
)

func TestFITSTwins(t *testing.T) {
	got := FITSTwins("/nas/NGC 247/PROCESSED_NGC_247_spcc.png")
	for _, want := range []string{"/nas/NGC 247/PROCESSED_NGC_247_spcc.fit", "/nas/NGC 247/PROCESSED_NGC_247_spcc.fits"} {
		if !slices.Contains(got, want) {
			t.Errorf("FITSTwins: %v lacks %q", got, want)
		}
	}
}

func TestExportedTwins(t *testing.T) {
	got := ExportedTwins([]string{
		"/nas/M 47/PROCESSED_M_47.fit",
		"/nas/M 47/PROCESSED_M_47.png", // export of the FITS above
		"/nas/M 60/M_60_PROCESSED.png", // no FITS: the only copy
		"/nas/M 74/PROCESSEED_M_74.png",
		"/nas/M 74/PROCESSED_M_74.fit", // different name: not a twin
	})
	if len(got) != 1 || !got["/nas/M 47/PROCESSED_M_47.png"] {
		t.Errorf("ExportedTwins = %v, want only the M 47 PNG", got)
	}
}

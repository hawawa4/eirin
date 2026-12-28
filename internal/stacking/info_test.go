package stacking

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFITS writes a minimal FITS file (header only, a 1×1 image) with cards.
func writeFITS(t *testing.T, path string, cards ...string) {
	t.Helper()
	all := append([]string{
		"SIMPLE  =                    T",
		"BITPIX  =                   16",
		"NAXIS   =                    2",
		"NAXIS1  =                    1",
		"NAXIS2  =                    1",
	}, cards...)
	all = append(all, "END")
	var b strings.Builder
	for _, c := range all {
		b.WriteString(fmt.Sprintf("%-80s", c))
	}
	for b.Len()%2880 != 0 {
		b.WriteByte(' ')
	}
	data := make([]byte, 2880)
	if err := os.WriteFile(path, append([]byte(b.String()), data...), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestReadStackInfo(t *testing.T) {
	p := filepath.Join(t.TempDir(), "s.fit")
	writeFITS(t, p,
		"OBJECT  = 'M 100   '",
		"TELESCOP= 'S50_e4256f5d'",
		"FILTER  = 'IRCUT   '",
		"EXPTIME =                  20.",
		"DATE-OBS= '2026-06-06T00:00:01.039090'",
		"STACKCNT=                   28",
		"LIVETIME=                 560.",
		"CREATOR = 'ZWO Seestar S50'",
	)
	info, err := ReadStackInfo(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Object != "M 100" || info.StackCount != 28 || info.Livetime != 560 || info.ExpTime != 20 || info.Creator != "ZWO Seestar S50" || info.Filter != "IRCUT" {
		t.Errorf("info = %+v", info)
	}
}

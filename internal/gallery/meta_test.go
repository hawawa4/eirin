package gallery

import "testing"

func TestParseName(t *testing.T) {
	tests := []struct {
		name string
		want NameMeta
	}{
		{
			"Stacked_30_M 42_10.0s_IRCUT_20240101-221530.jpg",
			NameMeta{Subs: 30, SubExposure: 10, Filter: "IR-cut", Date: "2024-01-01"},
		},
		{"M31 S50 Pro 30x10s 2023_12_24.png", NameMeta{Telescope: "S50 Pro", Subs: 30, SubExposure: 10, Date: "2023-12-24"}},
		{
			"PROCESSED_C_51_845x20sec_2026-10-29_2026-10-31_1130_spcc_bge.fit",
			NameMeta{Subs: 845, SubExposure: 20, Date: "2026-10-29"},
		},
		{"M_90_825x20s_2026-03-29_S30Pro_IRCUT_stack.fit", NameMeta{Telescope: "S30 Pro", Subs: 825, SubExposure: 20, Filter: "IR-cut", Date: "2026-03-29"}},
		{"orion_S30_LP.tif", NameMeta{Telescope: "S30", Filter: "LP"}},
		{"holiday-photo.jpg", NameMeta{}},
		{"S500_stack.png", NameMeta{}}, // not a Seestar model name
	}
	for _, tt := range tests {
		if got := ParseName(tt.name); got != tt.want {
			t.Errorf("ParseName(%q) = %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func TestScopeLabel(t *testing.T) {
	for in, want := range map[string]string{
		"S50 Pro_8dc7900b": "S50 Pro",
		"S30":              "S30",
		"Celestron_EdgeHD": "Celestron_EdgeHD", // "EdgeHD" isn't a hex serial
	} {
		if got := ScopeLabel(in); got != want {
			t.Errorf("ScopeLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDescribe(t *testing.T) {
	// The file name wins; headers fill the gaps.
	d := Describe("Stacked_30_M 42_10.0s_20240101-221530.jpg", Header{Telescope: "S50_8dc7900b", DateObs: "2023-05-05T01:02:03"})
	want := Details{Telescope: "S50", Date: "2024-01-01", Subs: 30, SubExp: 10, Exposure: 300}
	if d != want {
		t.Errorf("Describe = %+v, want %+v", d, want)
	}
	d = Describe("final.fit", Header{Telescope: "S30_1234abcd", Filter: "LP", DateObs: "2023-05-05T01:02:03", ExpTime: 1800})
	want = Details{Telescope: "S30", Filter: "LP", Date: "2023-05-05", Exposure: 1800}
	if d != want {
		t.Errorf("Describe (headers only) = %+v, want %+v", d, want)
	}
	if d := Describe("x.png", Header{}); d != (Details{}) {
		t.Errorf("Describe (nothing known) = %+v", d)
	}
}

func TestDescribeExposure(t *testing.T) {
	tests := []struct {
		name string
		file string
		h    Header
		want Details
	}{
		{"all subs alike", "M_16_585x20sec.fit", Header{ExpTime: 20, Livetime: 11700, StackCount: 585},
			Details{Subs: 585, SubExp: 20, Exposure: 11700}},
		{"10 s and 20 s subs: the header's total, no sub length", "M_96_186x10sec.fit", Header{ExpTime: 10, Livetime: 3590, StackCount: 186},
			Details{Subs: 186, Exposure: 3590}},
		{"nothing in the name", "final.fit", Header{ExpTime: 20, Livetime: 6000, StackCount: 300},
			Details{Subs: 300, SubExp: 20, Exposure: 6000}},
		{"no LIVETIME: the name", "M_48_727x10sec.png", Header{},
			Details{Subs: 727, SubExp: 10, Exposure: 7270}},
	}
	for _, tt := range tests {
		if got := Describe(tt.file, tt.h); got != tt.want {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

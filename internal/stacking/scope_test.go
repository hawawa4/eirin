package stacking

import "testing"

func TestDetectModel(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"S50 Pro_8dc7900b"}, ModelS50Pro},
		{[]string{"S30 Pro_ebe39b47"}, ModelS30Pro},
		{[]string{"S50_e4256f5d"}, ModelS50},
		{[]string{"", "ZWO Seestar S30"}, ModelS30},
		{[]string{"Seestar S50"}, ModelS50},
		{[]string{"", "", "imx585"}, ModelS30Pro},
		{[]string{"Dwarf 3"}, ""},
		{[]string{"MS500"}, ""},
	}
	for _, c := range cases {
		if got := DetectModel(c.in...); got != c.want {
			t.Errorf("DetectModel(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSPCCNames(t *testing.T) {
	if SPCCSensor(ModelS30Pro) != "Sony IMX585" || SPCCSensor(ModelS50Pro) != "ZWO Seestar S50 Pro" || SPCCSensor("") != "" {
		t.Error("sensor mapping")
	}
	cases := []struct{ choice, hdr, want string }{
		{SPCCFilterAuto, "IRCUT", "UV/IR Block"},
		{SPCCFilterAuto, "LP", "ZWO Seestar LP"},
		{SPCCFilterAuto, "", "UV/IR Block"},
		{SPCCFilterLP, "IRCUT", "ZWO Seestar LP"},
		{SPCCFilterBroadband, "LP", "UV/IR Block"},
	}
	for _, c := range cases {
		if got := SPCCFilterName(c.choice, c.hdr); got != c.want {
			t.Errorf("SPCCFilterName(%s, %s) = %s, want %s", c.choice, c.hdr, got, c.want)
		}
	}
}

package nativestack

import (
	"context"
	"testing"
)

const sampleReport = `{"version":"0.1.0","gpu":"Vulkan (AMD Radeon RX 9070 XT (RADV GFX1201))","onnx":["CPU"],"cache_dir":"~/.cache/eirin-stack",` +
	`"checks":[{"name":"gpu","status":"OK","detail":"wgpu Vulkan"},{"name":"bge model","status":"FAIL","detail":"not downloaded"}]}`

func TestParseReport(t *testing.T) {
	out := "[MANGOHUD] [info] hwmon\n" + sampleReport + "\n"
	r, err := ParseReport([]byte(out))
	if err != nil {
		t.Fatal(err)
	}
	if r.Version != "0.1.0" || r.ONNX[0] != "CPU" || len(r.Checks) != 2 || r.Checks[1].Status != "FAIL" {
		t.Fatalf("got %+v", r)
	}
	if _, err := ParseReport([]byte("nothing\n")); err == nil {
		t.Fatal("no report accepted")
	}
}

func TestDoctorRunsTheStacker(t *testing.T) {
	// Exit 1 (a failed check) still gives a report.
	exe := fakeStacker(t, `[ "$1" = doctor ] && [ "$2" = --json ] || exit 9
echo '`+sampleReport+`'
exit 1
`)
	r, err := Doctor(context.Background(), exe, nil)
	if err != nil || r.GPU == "" {
		t.Fatalf("got %+v %v", r, err)
	}
	exe = fakeStacker(t, "exit 3\n")
	if _, err := Doctor(context.Background(), exe, nil); err == nil {
		t.Fatal("no report accepted")
	}
}

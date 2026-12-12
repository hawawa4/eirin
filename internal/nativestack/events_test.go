package nativestack

import "testing"

func TestParseEvent(t *testing.T) {
	ev, ok := ParseEvent([]byte(`{"event":"step","step":"analyze","label":"Measuring frames","done":120,"total":981}` + "\n"))
	if !ok || ev.Event != "step" || ev.Step != "analyze" || ev.Done == nil || *ev.Done != 120 || *ev.Total != 981 {
		t.Fatalf("step: %+v %v", ev, ok)
	}
	ev, ok = ParseEvent([]byte(`{"event":"output","kind":"stack","path":"/p/s.fit","width":1905,"height":3579,"stackcnt":826}`))
	if !ok || ev.Kind != "stack" || ev.Path != "/p/s.fit" || ev.Width != 1905 || ev.StackCnt != 826 {
		t.Fatalf("output: %+v", ev)
	}
	ev, ok = ParseEvent([]byte(`{"event":"frames","total":3,"registered":3,"kept":2,"backend":"wgpu Vulkan (X)","frames":[` +
		`{"file":"a.fit","registered":true,"kept":false,"reasons":["fwhm","background"],"fwhm":5.4,"wfwhm":5.6,"roundness":0.9,"background":0.04,"stars":200,"noise":[0.002,0.001,0.002],"weight":[0,0,0]}]}`))
	if !ok || ev.Kept != 2 || len(ev.Frames) != 1 || ev.Frames[0].Reasons[1] != "background" || ev.Frames[0].Noise[1] != 0.001 {
		t.Fatalf("frames: %+v", ev)
	}
	ev, ok = ParseEvent([]byte(`{"event":"done","ok":true,"seconds":68.7}`))
	if !ok || ev.OK == nil || !*ev.OK || ev.Seconds != 68.7 {
		t.Fatalf("done: %+v", ev)
	}
	for _, s := range []string{
		"",
		"WARNING: radv is not a conformant Vulkan implementation",
		"[2026-12-12 12:52:02.009] [MANGOHUD] [info] hwmon",
		`{"no":"event"}`,
		`{"event":`,
	} {
		if _, ok := ParseEvent([]byte(s)); ok {
			t.Errorf("parsed %q as an event", s)
		}
	}
}

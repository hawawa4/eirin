package nativestack

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestMeasure(t *testing.T) {
	exe := fakeStacker(t, `
[ "$1" = measure ] && [ "$2" = --spec ] && grep -q '"subs":\["a.fit","b.fit"\]' "$3" || exit 9
echo '[MANGOHUD] info'
echo '{"event":"start","version":"0.1.0","subs":2}'
echo '{"event":"frame","file":"b.fit","error":"b.fit: truncated"}'
echo '{"event":"frame","file":"a.fit","fwhm":4.1,"roundness":0.86,"background":0.03,"stars":310,"reg_stars":200}'
echo '{"event":"done","ok":true,"seconds":0.4}'
`)
	got := map[string]Measurement{}
	if err := Measure(context.Background(), exe, []string{"a.fit", "b.fit"}, func(m Measurement) { got[m.File] = m }); err != nil {
		t.Fatal(err)
	}
	want := Measurement{File: "a.fit", FWHM: 4.1, Roundness: 0.86, Background: 0.03, Stars: 310, RegStars: 200}
	if len(got) != 2 || got["a.fit"] != want || got["b.fit"].Error == "" {
		t.Errorf("measurements = %+v", got)
	}
}

func TestMeasureFails(t *testing.T) {
	// An eirin-stack from before the command existed.
	exe := fakeStacker(t, "echo \"error: unrecognized subcommand 'measure'\" >&2\nexit 2\n")
	if err := Measure(context.Background(), exe, []string{"a.fit"}, func(Measurement) {}); err == nil {
		t.Error("an old stacker should be an error")
	}
	exe = fakeStacker(t, "exec sleep 30\n")
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := Measure(ctx, exe, []string{"a.fit"}, func(Measurement) {}); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("cancelled = %v", err)
	}
}

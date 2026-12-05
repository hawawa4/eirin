package stacking

import "testing"

func TestLogLine(t *testing.T) {
	if msg, ok := LogLine("log: Stacking <b>done</b>"); !ok || msg != "Stacking done" {
		t.Errorf("got %q %v", msg, ok)
	}
	for _, raw := range []string{"qt.qpa.plugin: Could not find", "1796487514: running command help", "log: "} {
		if _, ok := LogLine(raw); ok {
			t.Errorf("%q should not be a log line", raw)
		}
	}
	if got := quote(`a "b" c`); got != `"a \"b\" c"` {
		t.Errorf("quote = %s", got)
	}
}

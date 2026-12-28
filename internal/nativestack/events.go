package nativestack

import (
	"bytes"
	"encoding/json"
)

// Event is one line of the stacker's output. Which fields are set depends on
// Event ("start", "framing", "step", "log", "frames", "output", "warning",
// "error", "done").
type Event struct {
	Event string `json:"event"`

	// step / warning / error
	Step  string `json:"step,omitempty"`
	Label string `json:"label,omitempty"`
	Done  *int   `json:"done,omitempty"` // step progress (analyze)
	Total *int   `json:"total,omitempty"`

	// log / warning / error
	Msg string `json:"msg,omitempty"`

	// framing
	Mode   string `json:"mode,omitempty"`
	Detail string `json:"detail,omitempty"`

	// frames
	Registered int     `json:"registered,omitempty"`
	Kept       int     `json:"kept,omitempty"`
	Backend    string  `json:"backend,omitempty"`
	Frames     []Frame `json:"frames,omitempty"`

	// output
	Kind     string `json:"kind,omitempty"` // stack | bge | color
	Path     string `json:"path,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
	StackCnt int    `json:"stackcnt,omitempty"`

	// done
	OK      *bool   `json:"ok,omitempty"`
	Seconds float64 `json:"seconds,omitempty"`
}

// Frame is one sub's measurements and what the stack did with it.
type Frame struct {
	File       string     `json:"file"`
	Registered bool       `json:"registered"`
	Kept       bool       `json:"kept"`
	Reasons    []string   `json:"reasons"` // registration | fwhm | roundness | background | stars
	FWHM       float64    `json:"fwhm"`
	WFWHM      float64    `json:"wfwhm"`
	Roundness  float64    `json:"roundness"`
	Background float64    `json:"background"`
	Stars      int        `json:"stars"`
	Noise      [3]float64 `json:"noise"`
	Weight     [3]float64 `json:"weight"`
}

// ParseEvent reads one output line. ok is false for lines that aren't events
// (the GPU driver or ONNX Runtime may print to stdout too).
func ParseEvent(line []byte) (ev Event, ok bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		return Event{}, false
	}
	if err := json.Unmarshal(line, &ev); err != nil || ev.Event == "" {
		return Event{}, false
	}
	return ev, true
}

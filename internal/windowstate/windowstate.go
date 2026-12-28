// Package windowstate remembers how the desktop window was left. It is kept in
// a small file next to the database, not in it: the window is created before
// the database is open.
package windowstate

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// FileName is the state file's name, in the database's folder.
const FileName = "window.json"

// The size of a window that was never resized: it fits a 1080p screen scaled
// to 125% (1536×864) with its title bar and a taskbar.
const (
	DefaultWidth  = 1280
	DefaultHeight = 760
)

// Anything smaller was not left like that on purpose.
const (
	minWidth  = 400
	minHeight = 300
)

// State is how the window was left.
type State struct {
	Maximised bool `json:"maximised"`
	// Width and Height are the size when not maximised.
	Width  int `json:"width"`
	Height int `json:"height"`
}

// Default is a first start: maximised.
func Default() State {
	return State{Maximised: true, Width: DefaultWidth, Height: DefaultHeight}
}

// Load reads the state from path, or returns Default if there is none.
func Load(path string) State {
	b, err := os.ReadFile(path)
	if err != nil {
		return Default()
	}
	s := Default()
	if json.Unmarshal(b, &s) != nil {
		return Default()
	}
	if s.Width < minWidth || s.Height < minHeight {
		s.Width, s.Height = DefaultWidth, DefaultHeight
	}
	return s
}

// Save records the window as it is now. The size of a maximised window is the
// screen's: the previous one is kept, to go back to when un-maximising.
func Save(path string, now State) error {
	if now.Maximised {
		prev := Load(path)
		now.Width, now.Height = prev.Width, prev.Height
	}
	b, err := json.Marshal(now)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

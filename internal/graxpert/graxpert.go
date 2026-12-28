// Package graxpert finds the GraXpert command line, which Eirin runs for the
// AI background extraction of the stacking pipeline (see internal/stacking).
package graxpert

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Info describes the detected (or user-configured) GraXpert installation.
type Info struct {
	Executable string `json:"executable"`
	Available  bool   `json:"available"`
}

// names GraXpert is installed under: pip's script is lower case, the
// release binary and AppImage are not.
var names = []string{"graxpert", "GraXpert"}

// Executable returns the GraXpert executable: the configured path if there is
// one, otherwise the first of the usual names found on PATH, otherwise
// "graxpert".
func Executable(configured string) string {
	if configured != "" {
		return configured
	}
	for _, n := range names {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return names[0]
}

// Check reports whether exe (a path, or a name to look up on PATH) is an
// executable file. It doesn't run it: GraXpert takes seconds to start.
func Check(exe string) Info {
	info := Info{Executable: exe}
	if strings.ContainsRune(exe, filepath.Separator) {
		st, err := os.Stat(exe)
		info.Available = err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0o111 != 0
		return info
	}
	_, err := exec.LookPath(exe)
	info.Available = err == nil
	return info
}

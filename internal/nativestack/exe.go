// Package nativestack runs eirin-stack, Eirin's GPU stacker (the Rust program
// in stacker/, GPL-3.0-or-later). Eirin only ever runs it as a separate
// program: it writes a JSON job spec, starts the binary, and reads JSON-lines
// events back. Nothing here links to or copies its code.
package nativestack

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// Name is the stacker's executable name (plus .exe on Windows).
const Name = "eirin-stack"

// Info describes the detected (or user-configured) stacker.
type Info struct {
	Executable string `json:"executable"`
	Available  bool   `json:"available"`
}

func exeName() string {
	if runtime.GOOS == "windows" {
		return Name + ".exe"
	}
	return Name
}

// Executable returns the stacker to run: the configured path if there is
// one, else the copy shipped next to Eirin's own executable, else the one on
// PATH, else the bare name.
func Executable(configured string) string {
	if configured != "" {
		return configured
	}
	if self, err := os.Executable(); err == nil {
		p := filepath.Join(filepath.Dir(self), exeName())
		if isExecFile(p) {
			return p
		}
	}
	if p, err := exec.LookPath(Name); err == nil {
		return p
	}
	return Name
}

// Check reports whether exe (a path, or a name to look up on PATH) is an
// executable file, without running it.
func Check(exe string) Info {
	info := Info{Executable: exe}
	if strings.ContainsRune(exe, filepath.Separator) || strings.ContainsRune(exe, '/') {
		info.Available = isExecFile(exe)
		return info
	}
	_, err := exec.LookPath(exe)
	info.Available = err == nil
	return info
}

func isExecFile(p string) bool {
	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	return runtime.GOOS == "windows" || st.Mode().Perm()&0o111 != 0
}

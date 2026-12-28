//go:build !windows

// Package procgroup stops a program together with the programs it started.
package procgroup

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

// Set makes cancelling cmd's context kill the programs it started too. An
// AppImage or a wrapper script runs the real program as a child, which would
// go on, holding the output pipe open, so that reading it never ended. Call it
// before Start.
func Set(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
}

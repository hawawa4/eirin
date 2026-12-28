// Package procgroup stops a program together with the programs it started.
package procgroup

import (
	"os/exec"
	"strconv"
)

// Set makes cancelling cmd's context kill the programs it started too. Call it
// before Start.
func Set(cmd *exec.Cmd) {
	cmd.Cancel = func() error {
		if exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run() == nil {
			return nil
		}
		return cmd.Process.Kill()
	}
}

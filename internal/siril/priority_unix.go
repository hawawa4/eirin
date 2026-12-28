//go:build unix

package siril

import "syscall"

// backgroundNice is the niceness of background Siril runs.
const backgroundNice = 15

// lowerPriority renices a process (best effort). Siril's worker threads are
// started after this, so they inherit it.
func lowerPriority(pid int) {
	_ = syscall.Setpriority(syscall.PRIO_PROCESS, pid, backgroundNice)
}

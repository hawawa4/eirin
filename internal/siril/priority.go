package siril

import (
	"bytes"
	"context"
	"os/exec"
)

type lowPriorityKey struct{}

// WithLowPriority marks ctx so Siril runs started with it (AnalyzeSingleFrame)
// get a lower CPU priority: background work that shouldn't slow down what
// the user is doing.
func WithLowPriority(ctx context.Context) context.Context {
	return context.WithValue(ctx, lowPriorityKey{}, true)
}

func isLowPriority(ctx context.Context) bool {
	v, _ := ctx.Value(lowPriorityKey{}).(bool)
	return v
}

// runCombined runs cmd like CombinedOutput, lowering its priority first if low.
func runCombined(cmd *exec.Cmd, low bool) ([]byte, error) {
	if !low {
		return cmd.CombinedOutput()
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	lowerPriority(cmd.Process.Pid)
	err := cmd.Wait()
	return out.Bytes(), err
}

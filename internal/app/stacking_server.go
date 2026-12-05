//go:build server

package app

// StartProjectStack is unavailable in the headless server build.
func (a *App) StartProjectStack(projectFolder string, opts StackingOptions) error {
	return errReadOnly
}

// StartNightStacks is unavailable in the headless server build.
func (a *App) StartNightStacks(projectFolder string, sessionKeys []string, opts StackingOptions) error {
	return errReadOnly
}

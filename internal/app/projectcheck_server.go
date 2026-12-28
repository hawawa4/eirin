//go:build server

package app

// StartProjectCheck is unavailable in the headless server build (no Siril).
func (a *App) StartProjectCheck(projectFolder string) error {
	return errReadOnly
}

// CancelProjectCheck does nothing in the headless server build.
func (a *App) CancelProjectCheck(projectFolder string) {}

// autoCheckProject does nothing in the headless server build.
func (a *App) autoCheckProject(projectFolder string) {}

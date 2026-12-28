package updater

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// debPackage is the name of Eirin's package.
const debPackage = "eirin"

// installDeb downloads the package and installs it as root via pkexec.
func (c Client) installDeb(ctx context.Context, asset Asset, want string, report func(Progress)) error {
	if why := DebPrerequisites(); why != "" {
		return errors.New(why)
	}
	dir, err := os.MkdirTemp("", "eirin-update-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	// apt's sandbox user needs to read the package; otherwise it only warns.
	_ = os.Chmod(dir, 0o755)
	debPath := filepath.Join(dir, asset.Name)

	if err := c.download(ctx, asset, debPath, want, report); err != nil {
		return err
	}
	tool := debToolFor(ctx, debPath)
	phase := "installing"
	if tool == toolApt {
		phase = "installing-apt"
	}
	report(Progress{Phase: phase})
	return runDebInstall(tool, debPath)
}

// debTool is the program that installs the package.
type debTool string

const (
	// toolDpkg only unpacks the package, in about a second.
	toolDpkg debTool = "dpkg"
	// toolApt also fetches missing dependencies, but runs the system's apt
	// hooks first. Those can copy the whole system before every install
	// (PikaOS's pika-undo, snapshot tools), which takes minutes.
	toolApt debTool = "apt-get"
)

// debToolFor picks dpkg when a dry run of apt (no root, no hooks) says that
// nothing but Eirin would change, and apt in every other case.
func debToolFor(ctx context.Context, debPath string) debTool {
	out, err := simulateDebInstall(ctx, debPath)
	if err == nil && onlyChangesEirin(out) {
		return toolDpkg
	}
	return toolApt
}

// simulateDebInstall is a variable so tests can do without apt.
var simulateDebInstall = func(ctx context.Context, debPath string) (string, error) {
	cmd := exec.CommandContext(ctx, "apt-get", "install", "-s", "-y", debPath)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	return string(out), err
}

// onlyChangesEirin reads the output of a dry run: one "Inst <package> …" or
// "Remv <package> …" line per package that would change.
func onlyChangesEirin(out string) bool {
	found := false
	for line := range strings.Lines(out) {
		f := strings.Fields(line)
		if len(f) < 2 || (f[0] != "Inst" && f[0] != "Remv") {
			continue
		}
		if f[0] != "Inst" || f[1] != debPackage {
			return false
		}
		found = true
	}
	return found
}

// debInstallCmd runs the tool through pkexec: a GUI app has no terminal for
// sudo, while polkit shows the desktop's own password dialog. pkexec clears the
// environment, so the package scripts are told not to ask questions. There is
// no context: once it runs as root it can't be killed from here, and stopping
// it half way would be worse than waiting.
func debInstallCmd(tool debTool, debPath string) *exec.Cmd {
	args := []string{"env", "DEBIAN_FRONTEND=noninteractive", string(tool)}
	if tool == toolDpkg {
		args = append(args, "-i", debPath)
	} else {
		args = append(args, "install", "-y", debPath)
	}
	return exec.Command("pkexec", args...)
}

// DebPrerequisites reports why a .deb update can't be run from here, or "".
func DebPrerequisites() string {
	for _, tool := range []string{"pkexec", "apt-get", "dpkg"} {
		if _, err := exec.LookPath(tool); err != nil {
			return tool + " isn't installed"
		}
	}
	return ""
}

// ErrAuthCancelled is returned when the user dismissed the password dialog.
var ErrAuthCancelled = errors.New("the password prompt was cancelled")

// runDebInstall is a variable so tests can avoid invoking pkexec.
var runDebInstall = func(tool debTool, debPath string) error {
	out, err := runLogged(debInstallCmd(tool, debPath), debPath+".log")
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		switch exitErr.ExitCode() {
		case 126: // pkexec: dialog dismissed
			return ErrAuthCancelled
		case 127: // pkexec: not authorized
			return errors.New("not authorised to install packages")
		}
	}
	if err != nil {
		return fmt.Errorf("%s failed: %w: %s", tool, err, tail(out, 400))
	}
	return nil
}

// runLogged runs cmd with its output going straight to a file and returns that
// output. A pipe would break when Eirin is closed during the install, and the
// installer would die of it half way.
func runLogged(cmd *exec.Cmd, logPath string) (string, error) {
	f, err := os.Create(logPath)
	if err != nil {
		return "", err
	}
	cmd.Stdout, cmd.Stderr = f, f
	err = cmd.Run()
	_ = f.Close()
	out, _ := os.ReadFile(logPath)
	return string(out), err
}

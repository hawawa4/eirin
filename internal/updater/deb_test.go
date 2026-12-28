package updater

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	simEirinOnly = "Reading package lists...\n1 upgraded, 0 newly installed, 0 to remove and 57 not upgraded.\n" +
		"Inst eirin [2.10.0] (99.0 local-deb [amd64])\nConf eirin (99.0 local-deb [amd64])\n"
	simNewDependency = "Inst cowsay (3.03+dfsg2-8 . pika:pika [all])\nInst eirin [2.10.0] (99.0 local-deb [amd64])\n" +
		"Conf cowsay (3.03+dfsg2-8 . pika:pika [all])\nConf eirin (99.0 local-deb [amd64])\n"
	simRemoval = "Remv other [1.0]\nInst eirin [2.10.0] (99.0 local-deb [amd64])\n"
)

func TestInstallDeb(t *testing.T) {
	if DebPrerequisites() != "" {
		t.Skip("pkexec/apt-get/dpkg not available")
	}
	inst := Install{Kind: KindDeb, Path: "/usr/bin/eirin"}
	origRun, origSim := runDebInstall, simulateDebInstall
	t.Cleanup(func() { runDebInstall, simulateDebInstall = origRun, origSim })

	for _, tc := range []struct {
		name, sim string
		simErr    error
		tool      debTool
		phase     string
	}{
		{"only eirin", simEirinOnly, nil, toolDpkg, "installing"},
		{"new dependency", simNewDependency, nil, toolApt, "installing-apt"},
		{"dry run fails", "", errors.New("exit status 100"), toolApt, "installing-apt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, rel := releaseServer(t, map[string][]byte{inst.assetName(): []byte("deb bytes")})
			simulateDebInstall = func(context.Context, string) (string, error) { return tc.sim, tc.simErr }
			var tool debTool
			var installed string
			runDebInstall = func(with debTool, debPath string) error {
				b, err := os.ReadFile(debPath)
				tool, installed = with, string(b)
				return err
			}
			var phase string
			if err := c.Install(t.Context(), rel, inst, func(p Progress) { phase = p.Phase }); err != nil {
				t.Fatal(err)
			}
			if installed != "deb bytes" || tool != tc.tool || phase != tc.phase {
				t.Errorf("%s saw %q in phase %q, want %s in %q", tool, installed, phase, tc.tool, tc.phase)
			}
		})
	}
}

func TestOnlyChangesEirin(t *testing.T) {
	for name, tc := range map[string]struct {
		out  string
		want bool
	}{
		"only eirin":     {simEirinOnly, true},
		"new dependency": {simNewDependency, false},
		"removal":        {simRemoval, false},
		"nothing":        {"0 upgraded, 0 newly installed\n", false},
	} {
		if got := onlyChangesEirin(tc.out); got != tc.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

func TestDebInstallCmd(t *testing.T) {
	const deb = "/tmp/x/eirin.deb"
	for tool, want := range map[debTool][]string{
		toolDpkg: {"pkexec", "env", "DEBIAN_FRONTEND=noninteractive", "dpkg", "-i", deb},
		toolApt:  {"pkexec", "env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", deb},
	} {
		if cmd := debInstallCmd(tool, deb); !slices.Equal(cmd.Args, want) {
			t.Errorf("args = %v", cmd.Args)
		}
	}
}

func TestRunLogged(t *testing.T) {
	out, err := runLogged(exec.Command("sh", "-c", "echo out; echo err >&2; exit 3"), filepath.Join(t.TempDir(), "log"))
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 3 {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(out, "out") || !strings.Contains(out, "err") {
		t.Errorf("out = %q", out)
	}
}

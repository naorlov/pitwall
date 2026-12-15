package main

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// releaseInstall builds pitwall, stamped as version, into a release's layout in a home of its own,
// and gives the binary and the environment to run it in.
func releaseInstall(t *testing.T, version string) (binary string, env []string) {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	home := filepath.Join(root, "home")
	dir := filepath.Join(home, ".local", "share", "pitwall")
	binary = filepath.Join(dir, "build", "pitwall")
	build := exec.Command("go", "build", "-ldflags", "-X main.version="+version, "-o", binary, ".")
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, output)
	}
	for _, path := range []string{"instructions.md", "bin/pitwall-inbox-wait"} {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(path)), 0o755)
		os.WriteFile(filepath.Join(dir, path), []byte("x\n"), 0o755)
	}
	os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o755)
	env = []string{"HOME=" + home, "PATH=" + filepath.Join(home, ".local", "bin") + ":/usr/bin:/bin", "PITWALL_RELEASES_API=http://127.0.0.1:9/latest"}
	return binary, env
}

func runInstalled(t *testing.T, binary string, env []string, args ...string) (string, int) {
	t.Helper()
	command := exec.Command(binary, args...)
	command.Env = env
	command.Stdin = nil
	output, err := command.CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return string(output), exit.ExitCode()
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(output), 0
}

func TestVersionSaysTheStampedVersionAndTheInstallKind(t *testing.T) {
	binary, env := releaseInstall(t, "0.4.27")
	if output, code := runInstalled(t, binary, env, "--version"); code != 0 || output != "0.4.27\n" {
		t.Fatalf("--version: %d %q", code, output)
	}
	output, code := runInstalled(t, binary, env, "version", "--json")
	var info versionInfo
	if code != 0 || json.Unmarshal([]byte(output), &info) != nil {
		t.Fatalf("version --json: %d %q", code, output)
	}
	if info.Version != "0.4.27" || info.Install.Kind != "release" || info.Install.Binary != binary || info.Layout != "0.4.27" {
		t.Errorf("version --json: %+v", info)
	}
}

// With no terminal, a command that would ask says what it would do and exits with code 3.
func TestCommandsThatWouldAskExitWithThreeWithNoTerminal(t *testing.T) {
	binary, env := releaseInstall(t, "0.4.27")
	for _, args := range [][]string{{"uninstall"}, {"uninstall", "--purge", "--json"}, {"doctor", "--fix"}} {
		output, code := runInstalled(t, binary, env, args...)
		if code != exitNeedsConfirmation {
			t.Errorf("%v: exit %d\n%s", args, code, output)
		}
	}
	// Running setup is the user's say-so, so it doesn't ask.
	if output, code := runInstalled(t, binary, env, "setup"); code != 0 || !strings.Contains(output, "settings.json") {
		t.Fatalf("setup: %d\n%s", code, output)
	}
	if output, code := runInstalled(t, binary, env, "doctor", "--json"); code != 0 {
		t.Errorf("doctor after setup: %d\n%s", code, output)
	}
	if output, _ := runInstalled(t, binary, env, "help", "maintenance"); !strings.Contains(output, "pitwall doctor --json") {
		t.Errorf("help maintenance: %q", output)
	}
	if output, code := runInstalled(t, binary, env, "uninstall", "--yes"); code != 0 || !strings.Contains(output, "pitwall-backups") {
		t.Errorf("uninstall --yes: %d\n%s", code, output)
	}
}

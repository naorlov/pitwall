package main

import (
	"fmt"
	"os/exec"
	"runtime"
)

// tools are what the tasks run, each with the package that has it on macOS, from Homebrew, and on
// Fedora, from dnf.
var tools = []struct{ command, brew, dnf, why string }{
	{"go", "go", "golang", "builds and tests pitwall, and runs the release scripts"},
	{"task", "go-task", "go-task && sudo ln -s /usr/bin/go-task /usr/local/bin/task", "runs the Taskfile"},
	{"git", "git", "git", "versions and tags"},
	{"gh", "gh", "gh", "publishes releases and watches CI"},
	{"node", "node", "nodejs", "tests pi's extension"},
	{"python3", "python", "python3", "runs the pytest suites"},
	{"uv", "uv", "uv", "runs pytest with its plugins"},
	{"tmux", "tmux", "tmux", "the terminal the viewer's tests run in"},
}

func doctorCommand(args []string) error {
	missing := 0
	for _, tool := range tools {
		if path, err := exec.LookPath(tool.command); err == nil {
			fmt.Printf("ok       %-8s %s\n", tool.command, path)
			continue
		}
		missing++
		install := "sudo dnf install " + tool.dnf
		if runtime.GOOS == "darwin" {
			install = "brew install " + tool.brew
		}
		fmt.Printf("missing  %-8s %s; install it with: %s\n", tool.command, tool.why, install)
	}
	if _, err := exec.LookPath("podman"); err != nil {
		fmt.Println("optional podman   release:install-check installs in a container with it, and in a temp HOME without")
	}
	if missing > 0 {
		return fmt.Errorf("%d tools missing", missing)
	}
	return nil
}

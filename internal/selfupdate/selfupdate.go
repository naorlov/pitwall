// Package selfupdate keeps pitwall's own clone current: it looks for commits upstream, pulls them
// and builds again, and finds the other panes running from the same clone to restart them.
package selfupdate

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"pitwall/internal/state"
)

// UpstreamStatus is how a clone of pitwall stands against its upstream, as of its last fetch.
type UpstreamStatus struct {
	Head string
	// Behind is how many commits the upstream has that HEAD lacks; Ahead, the other way round.
	Behind, Ahead int
	// Dirty is a clone with changes not committed.
	Dirty bool
}

// CanPull is a clone that install.sh's `git pull --ff-only` takes the new commits into, with
// nothing of the user's in the way.
func (c UpstreamStatus) CanPull() bool { return c.Behind > 0 && c.Ahead == 0 && !c.Dirty }

// Fetch fetches the clone's upstream, giving up after a minute.
func Fetch(clone string) error {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return exec.CommandContext(ctx, "git", "-C", clone, "fetch", "-q").Run()
}

// Check is how the clone stands against what was last fetched of its upstream; ok is false when
// git can't say, as for a clone with no upstream.
func Check(clone string) (c UpstreamStatus, ok bool) {
	head, ok := state.Git(clone, "rev-parse", "HEAD")
	if !ok || head == "" {
		return UpstreamStatus{}, false
	}
	counts, ok := state.Git(clone, "rev-list", "--left-right", "--count", "HEAD...@{u}")
	ahead, behind, _ := strings.Cut(strings.TrimSpace(counts), "\t")
	if c.Ahead, ok = atoi(ahead, ok); !ok {
		return UpstreamStatus{}, false
	}
	if c.Behind, ok = atoi(behind, ok); !ok {
		return UpstreamStatus{}, false
	}
	changes, ok := state.Git(clone, "status", "--porcelain", "--untracked-files=no")
	c.Head, c.Dirty = strings.TrimSpace(head), !ok || strings.TrimSpace(changes) != ""
	return c, true
}

func atoi(text string, ok bool) (int, bool) {
	n, err := strconv.Atoi(text)
	return n, ok && err == nil
}

// Head is the commit the clone has checked out; "" when git can't say.
func Head(clone string) string {
	head, _ := state.Git(clone, "rev-parse", "HEAD")
	return strings.TrimSpace(head)
}

// Install runs install.sh from the clone, which pulls it and builds and installs pitwall again,
// with its output to out.
func Install(clone string, in io.Reader, out, errOut io.Writer) error {
	install := exec.Command("sh", filepath.Join(clone, "install.sh"))
	install.Env = append(os.Environ(), "PITWALL_CLONE_DIR="+clone)
	install.Stdin, install.Stdout, install.Stderr = in, out, errOut
	return install.Run()
}

// Build builds the binary again in the clone, as it is, and gives its output when it fails.
func Build(clone string) ([]byte, error) {
	build := exec.Command("go", "build", "-o", "build/pitwall", "./cmd/pitwall")
	build.Dir = clone
	return build.CombinedOutput()
}

// LastCheck is how a clone stood at the last check any pane made of it, and when that was.
type LastCheck struct {
	At     time.Time      `json:"at"`
	Status UpstreamStatus `json:"status"`
	// OK is false when git couldn't say, as for a clone with no upstream.
	OK bool `json:"ok"`
}

func lastChecksFile() string { return filepath.Join(RuntimeDir(), "update-check.json") }

// RecordCheck keeps what a check of clone found, for every pane to show.
func RecordCheck(clone string, check LastCheck) error {
	checks := readLastChecks()
	checks[clone] = check
	text, err := json.Marshal(checks)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(RuntimeDir(), 0o700); err != nil {
		return err
	}
	file := lastChecksFile()
	if err := os.WriteFile(file+".writing", text, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".writing", file)
}

// ReadLastCheck is the last check any pane made of clone; ok is false when none has since the machine started.
func ReadLastCheck(clone string) (check LastCheck, ok bool) {
	check, ok = readLastChecks()[clone]
	return check, ok
}

func readLastChecks() map[string]LastCheck {
	checks := map[string]LastCheck{}
	if text, err := os.ReadFile(lastChecksFile()); err == nil {
		json.Unmarshal(text, &checks)
	}
	return checks
}

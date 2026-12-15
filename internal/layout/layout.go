// Package layout keeps the state dir's layout version, in its `layout` file, and migrates the state
// dir from one layout to the next. A layout is named by the pitwall release that introduced it.
package layout

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"pitwall/internal/agents"
	"pitwall/internal/install"
	"pitwall/internal/state"
)

// FileName is the file at the state dir's top that names its layout.
const FileName = "layout"

// First is the layout every state dir had before the first release, so a state dir without a
// layout file has it.
const First = "0.4.27"

// Layout is a layout of the state dir and the migration into it from the one before.
type Layout struct {
	Version string
	// Copy copies the state dir's files into this layout, leaving the old ones, and gives those it
	// replaced, which are then moved aside. Run again after it was cut short, it carries on.
	Copy func(stateDir string) (replaced []string, err error)
}

// Known are the layouts this binary knows, oldest first; the last is the one it writes.
var Known = []Layout{{Version: First}}

// Recorded is the layout the state dir is in.
func Recorded(stateDir string) string {
	data, err := os.ReadFile(filepath.Join(stateDir, FileName))
	if err != nil {
		return First
	}
	if version := strings.TrimSpace(string(data)); version != "" {
		return version
	}
	return First
}

// Current is the layout this binary writes.
func Current(known []Layout) string { return known[len(known)-1].Version }

// ForVersion is the layout a pitwall version writes: the latest named at or below it.
func ForVersion(known []Layout, version string) string {
	found := known[0].Version
	for _, layout := range known {
		if install.CompareVersions(layout.Version, version) <= 0 {
			found = layout.Version
		}
	}
	return found
}

// RequiredVersion says, for a state dir a newer pitwall migrated, which version this binary must be updated
// to; "" when this binary knows the state dir's layout. Such a binary writes nothing there.
func RequiredVersion(stateDir string, known []Layout) string {
	if recorded := Recorded(stateDir); install.CompareVersions(recorded, Current(known)) > 0 {
		return recorded
	}
	return ""
}

// ReadOnlyMessage says why this binary leaves the state dir alone; "" when it doesn't.
func ReadOnlyMessage() string {
	needed := RequiredVersion(state.Dir(), Known)
	if needed == "" {
		return ""
	}
	return fmt.Sprintf("pitwall: %s is laid out for pitwall %s or newer, and this is pitwall %s, so it writes nothing there. Update it with: pitwall update", state.Dir(), needed, install.VersionString())
}

// Pending are the migrations from the state dir's layout to this binary's, in order.
func Pending(stateDir string, known []Layout) []Layout {
	recorded := Recorded(stateDir)
	var pending []Layout
	for _, layout := range known {
		if install.CompareVersions(layout.Version, recorded) > 0 {
			pending = append(pending, layout)
		}
	}
	return pending
}

// Migrate runs the pending migrations one step at a time. Each step copies into its layout, writes
// its version to the layout file last, then moves the files it replaced into
// migrated-<from>-to-<to>/, so a chain cut short stops at the last finished step and the next run
// carries on from there. It gives the layouts it migrated to.
func Migrate(stateDir string, known []Layout) ([]string, error) {
	var done []string
	for _, layout := range Pending(stateDir, known) {
		from := Recorded(stateDir)
		replaced, err := layout.Copy(stateDir)
		if err != nil {
			return done, fmt.Errorf("migrating %s from layout %s to %s: %w", stateDir, from, layout.Version, err)
		}
		if err := writeLayout(stateDir, layout.Version); err != nil {
			return done, err
		}
		aside := filepath.Join(stateDir, fmt.Sprintf("migrated-%s-to-%s", from, layout.Version))
		for _, path := range replaced {
			relative, err := filepath.Rel(stateDir, path)
			if err != nil || !filepath.IsLocal(relative) {
				continue
			}
			os.MkdirAll(filepath.Dir(filepath.Join(aside, relative)), 0o755)
			os.Rename(path, filepath.Join(aside, relative))
		}
		done = append(done, layout.Version)
	}
	return done, nil
}

func writeLayout(stateDir, version string) error {
	path := filepath.Join(stateDir, FileName)
	if err := os.WriteFile(path+".writing", []byte(version+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(path+".writing", path)
}

// MigrateWhenSafe migrates the state dir when it is behind and nothing that may write the old layout
// runs, which running lists; then it tells the sessions still running where their files are now.
func MigrateWhenSafe(stateDir string, known []Layout, running func() []string) ([]string, error) {
	if len(Pending(stateDir, known)) == 0 || len(running()) > 0 {
		return nil, nil
	}
	done, err := Migrate(stateDir, known)
	if len(done) > 0 {
		TellSessions(stateDir, Recorded(stateDir))
	}
	return done, err
}

// TellSessions queues a request for the agent of each session that still runs, giving its status
// file's path in the new layout and asking it to read its instructions again, since rules that name
// paths change with the layout.
func TellSessions(stateDir, version string) []string {
	statusFiles, _ := filepath.Glob(filepath.Join(stateDir, "*", "*", state.StatusFileName))
	var told []string
	for _, statusFile := range statusFiles {
		sessionDir := filepath.Dir(statusFile)
		if !agents.SessionRunning(filepath.Base(sessionDir)) {
			continue
		}
		request := fmt.Sprintf("pitwall moved its state dir to layout %s: this session's status file is now %s, and its project's plans, artifacts and Later list are in %s. Read instructions.md again, since its rules name these paths, and use the new paths from now on.",
			version, statusFile, filepath.Dir(sessionDir))
		inbox, err := os.OpenFile(state.SessionFile(statusFile, "inbox"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			continue
		}
		inbox.WriteString(request + "\n")
		inbox.Close()
		told = append(told, sessionDir)
	}
	return told
}

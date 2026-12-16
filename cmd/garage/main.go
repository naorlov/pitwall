// garage browses a disk as ncdu does, and sends comments on its entries to an agent session as
// requests, as if typed in its pitwall pane.
package main

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"pitwall/internal/agents"
	"pitwall/internal/garage"
	"pitwall/internal/state"
	"pitwall/internal/ui"
)

const usage = `usage: garage [--session <session id>] [<folder>]

Shows what takes the space in the folder, the home folder by default, biggest first, counting the
blocks in use on its disk alone, and each hard link once. The scan is kept in
~/.local/state/garage, so the folder opens at once next time; r scans the folder shown again.

  j/k, ↑↓       move               Space   mark an entry
  l, →, Enter   open a folder      c       comment on the entries marked, or the one chosen
  h, ←          back out           d, Delete  delete them, for good, after a y/n
  Tab           sort by size, name or age        s  pick the session comments go to
  T             thin Time Machine's local snapshots, macOS only            q  quit

A comment reaches the session as a request: @disk and the comment, then a line for each entry,
with its path, size, kind and last change. With no --session, comments go to the agent in another
pane of the Rex tab or tmux window, else to the session whose status was written last. Deletions
are logged in ~/.local/state/garage/deleted.log.`

func main() {
	flags := flag.NewFlagSet("garage", flag.ContinueOnError)
	sessionID := flags.String("session", "", "")
	flags.SetOutput(io.Discard)
	if flags.Parse(os.Args[1:]) != nil || flags.NArg() > 1 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	home, _ := os.UserHomeDir()
	root, err := filepath.Abs(cmp.Or(flags.Arg(0), home))
	if err == nil {
		root, err = filepath.EvalSymlinks(root)
	}
	if info, statErr := os.Stat(root); err == nil && (statErr != nil || !info.IsDir()) {
		err = cmp.Or(statErr, errors.New("not a folder"))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "garage:", err)
		os.Exit(1)
	}
	statusFile, err := sessionStatusFile(*sessionID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "garage:", err)
		os.Exit(1)
	}
	program := tea.NewProgram(garage.New(root, statusFile), tea.WithOutput(ui.LineFeedAsIndWriter{File: os.Stdout}))
	if _, err := program.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "garage:", err)
		os.Exit(1)
	}
}

// sessionStatusFile is the status file of the session comments go to: the one named, else the one
// pitwall would follow here; "" when there is none.
func sessionStatusFile(sessionID string) (string, error) {
	if sessionID != "" {
		if statusFile := state.StatusFile(sessionID); state.Exists(statusFile) {
			return statusFile, nil
		}
		return "", fmt.Errorf("no session %s in %s", sessionID, state.Dir())
	}
	statusFile, err := agents.StatusFileToShow(cmp.Or(agents.RexAgentSessionID(), agents.TmuxAgentSessionID()))
	if err != nil {
		return "", nil
	}
	return statusFile, nil
}

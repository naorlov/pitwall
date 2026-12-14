package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"pitwall/internal/state"
	"pitwall/internal/ui"
)

// screenCommand prints the session's pane as it would draw it, after the keys given, without a terminal.
// It runs on a copy of the session's project folder, so nothing it does reaches the real one.
func screenCommand(args []string) int {
	flags := flag.NewFlagSet("screen", flag.ContinueOnError)
	sessionID := flags.String("session", "", "")
	size := flags.String("size", "100x30", "")
	keys := flags.String("keys", "", "")
	tab := flags.String("tab", "", "")
	withColours := flags.Bool("ansi", false, "")
	flags.SetOutput(io.Discard)
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	width, height, err := parseSize(*size)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pitwall screen:", err)
		return 2
	}
	var pressed []string
	if *keys != "" {
		pressed = append(pressed, strings.Split(*keys, ",")...)
	}
	statusFile, err := sessionStatusFile(*sessionID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pitwall screen:", err)
		return 1
	}
	copied, cleanup, err := copyOfSession(statusFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pitwall screen:", err)
		return 1
	}
	defer cleanup()
	pane := ui.NewHeadless(copied, width, height)
	const settleTimeout = 2 * time.Second
	if *tab != "" && !pane.ShowTab(*tab) {
		fmt.Fprintf(os.Stderr, "pitwall screen: no tab %q\n", *tab)
		return 2
	}
	pane.Settle(settleTimeout)
	if err := pane.Press(pressed, settleTimeout); err != nil {
		fmt.Fprintln(os.Stderr, "pitwall screen:", err)
		return 2
	}
	if *withColours {
		fmt.Println(pane.ANSI())
	} else {
		fmt.Println(pane.Text())
	}
	return 0
}

func parseSize(size string) (int, int, error) {
	columns, rows, ok := strings.Cut(size, "x")
	width, widthErr := strconv.Atoi(columns)
	height, heightErr := strconv.Atoi(rows)
	if !ok || widthErr != nil || heightErr != nil || width < 20 || height < 5 {
		return 0, 0, fmt.Errorf("size %q is not <columns>x<rows>, at least 20x5", size)
	}
	return width, height, nil
}

// copyOfSession copies the state dir's settings and the project folder that holds statusFile into a
// temporary state dir, points XDG_STATE_HOME there until cleanup, and gives the status file's copy.
func copyOfSession(statusFile string) (string, func(), error) {
	stateDir := state.Dir()
	projectDir := filepath.Dir(filepath.Dir(statusFile))
	if !state.InSessionFolder(statusFile) {
		projectDir = stateDir
	}
	relative, err := filepath.Rel(stateDir, projectDir)
	if err != nil || strings.HasPrefix(relative, "..") {
		return "", nil, errors.New("the session's status file is not in the state dir")
	}
	base, err := os.MkdirTemp("", "pitwall-screen")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.RemoveAll(base) }
	copiedStateDir := filepath.Join(base, "pitwall")
	if err := copyTree(projectDir, filepath.Join(copiedStateDir, relative)); err != nil {
		cleanup()
		return "", nil, err
	}
	entries, _ := os.ReadDir(stateDir)
	for _, entry := range entries {
		if entry.Type().IsRegular() {
			if err := copyFile(filepath.Join(stateDir, entry.Name()), filepath.Join(copiedStateDir, entry.Name())); err != nil {
				cleanup()
				return "", nil, err
			}
		}
	}
	previous, wasSet := os.LookupEnv("XDG_STATE_HOME")
	os.Setenv("XDG_STATE_HOME", base)
	cleanup = func() {
		if wasSet {
			os.Setenv("XDG_STATE_HOME", previous)
		} else {
			os.Unsetenv("XDG_STATE_HOME")
		}
		os.RemoveAll(base)
	}
	inStateDir, _ := filepath.Rel(stateDir, statusFile)
	return filepath.Join(copiedStateDir, inStateDir), cleanup, nil
}

// copyTree copies the directory from to to, its files and the files its links name copied, not linked,
// and its .git left out.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		relative, _ := filepath.Rel(from, path)
		target := filepath.Join(to, relative)
		switch {
		case entry.IsDir() && entry.Name() == ".git":
			return filepath.SkipDir
		case entry.IsDir():
			return os.MkdirAll(target, 0o755)
		case entry.Type()&os.ModeSymlink != 0:
			// The file linked to, copied, so that a write to the copy can't reach it.
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return copyFile(path, target)
			}
		case entry.Type().IsRegular():
			return copyFile(path, target)
		}
		return nil
	})
}

func copyFile(from, to string) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.WriteFile(to, data, info.Mode().Perm())
}

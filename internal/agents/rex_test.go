package agents

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"pitwall/internal/state"
)

// fakeRex answers each rex command line with its canned output, and nothing for any other; it
// gives the command lines run.
func fakeRex(t *testing.T, outputs map[string]string) *[]string {
	original := runRex
	t.Cleanup(func() { runRex = original })
	var commands []string
	runRex = func(args ...string) []byte {
		command := strings.Join(args, " ")
		commands = append(commands, command)
		return []byte(outputs[command])
	}
	return &commands
}

func setModified(t *testing.T, path string, modified time.Time) {
	t.Helper()
	if err := os.Chtimes(path, modified, modified); err != nil {
		t.Fatal(err)
	}
}

const whoamiOutput = `{"block_id": "block:pane", "window_id": "window:1", "session_id": "session:1"}`

func TestRexAgentSessionIDFindsTheClaudeInTheSameTab(t *testing.T) {
	home := testHome(t)
	t.Setenv("REX_BLOCK", "block:pane")
	fakeRex(t, map[string]string{
		"whoami --json": whoamiOutput,
		"block ls --window window:1 --json --short=false": `{"blocks": [{"block_id": "block:pane"}, {"block_id": "block:shell"}, {"block_id": "block:claude"}]}`,
		"block call --block block:shell process":          `{"foreground": {"pid": 1, "argv0": "-zsh"}}`,
		"block call --block block:claude process":         `{"foreground": {"pid": 4242, "argv0": "claude"}}`,
		"block call --block block:pane process":           `{"foreground": {"pid": 4343, "argv0": "claude"}}`,
	})
	writeFile(t, filepath.Join(home, ".claude", "sessions", "4242.json"), `{"sessionId": "same-tab", "pid": 4242}`)
	writeFile(t, filepath.Join(home, ".claude", "sessions", "4343.json"), `{"sessionId": "this-pane", "pid": 4343}`)
	writeFile(t, statusFileIn(home, "same-tab"), "# Goal\nThe session in the same tab\n")
	writeFile(t, statusFileIn(home, "elsewhere"), "# Goal\nA newer session elsewhere\n")
	writeFile(t, statusFileIn(home, "this-pane"), "# Goal\nThe pane's own block, which is never its agent\n")
	setModified(t, statusFileIn(home, "same-tab"), time.Now().Add(-time.Hour))
	if got := RexAgentSessionID(); got != "same-tab" {
		t.Fatalf("RexAgentSessionID() = %q", got)
	}
	if got, err := StatusFileToShow(""); err != nil || got != statusFileIn(home, "same-tab") {
		t.Fatalf("StatusFileToShow() = %q, %v", got, err)
	}
}

func TestRexAgentSessionIDOfSeveralTakesTheStatusWrittenLast(t *testing.T) {
	home := testHome(t)
	t.Setenv("REX_BLOCK", "block:pane")
	kimiSessionID := "session_55555555-5555-5555-5555-555555555555"
	fakeRex(t, map[string]string{
		"whoami --json": whoamiOutput,
		"block ls --window window:1 --json --short=false": `{"blocks": [{"block_id": "block:pane"}, {"block_id": "block:claude"}, {"block_id": "block:kimi"}, {"block_id": "block:gone"}]}`,
		"block call --block block:claude process":         `{"foreground": {"pid": 4242, "argv0": "claude"}}`,
		"block call --block block:kimi process":           fmt.Sprintf(`{"foreground": {"pid": %d, "argv0": "kimi-code"}}`, os.Getpid()),
		"block call --block block:gone process":           `{"foreground": {"pid": 4444, "argv0": "claude"}}`,
	})
	writeFile(t, filepath.Join(home, ".claude", "sessions", "4242.json"), `{"sessionId": "claude-session"}`)
	writeKimiSession(t, home, kimiSessionID, "Kimi's", os.Getpid())
	writeFile(t, statusFileIn(home, "claude-session"), "")
	writeFile(t, statusFileIn(home, kimiSessionID), "")
	setModified(t, statusFileIn(home, "claude-session"), time.Now().Add(-time.Hour))
	if got := RexAgentSessionID(); got != kimiSessionID {
		t.Fatalf("RexAgentSessionID() = %q", got)
	}
	setModified(t, statusFileIn(home, kimiSessionID), time.Now().Add(-2*time.Hour))
	if got := RexAgentSessionID(); got != "claude-session" {
		t.Fatalf("RexAgentSessionID() = %q", got)
	}
}

func TestRexAgentSessionIDIgnoresAClaudeInAnotherTab(t *testing.T) {
	home := testHome(t)
	t.Setenv("REX_BLOCK", "block:pane")
	fakeRex(t, map[string]string{
		"whoami --json": whoamiOutput,
		"block ls --window window:1 --json --short=false":   `{"blocks": [{"block_id": "block:pane"}]}`,
		"block ls --session session:1 --json --short=false": `{"blocks": [{"block_id": "block:pane"}, {"block_id": "block:other-tab"}]}`,
		"block call --block block:other-tab process":        `{"foreground": {"pid": 4242, "argv0": "claude"}}`,
	})
	writeFile(t, filepath.Join(home, ".claude", "sessions", "4242.json"), `{"sessionId": "other-tab"}`)
	if got := RexAgentSessionID(); got != "" {
		t.Fatalf("RexAgentSessionID() = %q", got)
	}
}

func TestRexAgentSessionIDOutsideRexRunsNoRex(t *testing.T) {
	testHome(t)
	commands := fakeRex(t, map[string]string{"whoami --json": whoamiOutput})
	if got := RexAgentSessionID(); got != "" || len(*commands) > 0 {
		t.Fatalf("RexAgentSessionID() = %q after running %v", got, *commands)
	}
	t.Setenv("REX_BLOCK", "block:pane")
	if got := RexAgentSessionID(); got != "" {
		t.Fatalf("RexAgentSessionID() with no agent in Rex = %q", got)
	}
}

func TestStatusFileToShow(t *testing.T) {
	home := testHome(t)
	fakeRex(t, nil)
	cwd, _ := os.Getwd()
	noFolderYet := func(stateHome string) string {
		return filepath.Join(stateHome, "pitwall", state.ProjectName(cwd), "abc", "status.md")
	}
	if got, err := StatusFileToShow("abc"); err != nil || got != noFolderYet(filepath.Join(home, ".local", "state")) {
		t.Fatalf("StatusFileToShow(\"abc\") = %q, %v", got, err)
	}
	if got, err := StatusFileToShow(""); err == nil {
		t.Fatalf("StatusFileToShow(\"\") with no status file = %q", got)
	}
	writeFile(t, statusFileIn(home, "older"), "")
	writeFile(t, statusFileIn(home, "newer"), "")
	writeFile(t, filepath.Join(home, ".local", "state", "pitwall", "project", "plans", "newest.md"), "")
	setModified(t, statusFileIn(home, "older"), time.Now().Add(-time.Hour))
	if got, err := StatusFileToShow(""); err != nil || got != statusFileIn(home, "newer") {
		t.Fatalf("StatusFileToShow(\"\") = %q, %v", got, err)
	}
	stateHome := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateHome)
	if got, _ := StatusFileToShow("abc"); got != noFolderYet(stateHome) {
		t.Fatalf("StatusFileToShow(\"abc\") under XDG_STATE_HOME = %q", got)
	}
}

func TestLabelRexPaneAndTabNamesTheBlockAndItsWindow(t *testing.T) {
	t.Setenv("REX_BLOCK", "block:pane")
	commands := fakeRex(t, map[string]string{"whoami --json": whoamiOutput})
	LabelRexPaneAndTab("-fix the build")
	want := []string{"whoami --json", "block rename -- block:pane -fix the build",
		`api call session.set_window_label {"label":"-fix the build","session_id":"session:1","window_id":"window:1"}`}
	if !slices.Equal(*commands, want) {
		t.Fatalf("ran %q, want %q", *commands, want)
	}
	*commands = nil
	LabelRexPaneAndTab(strings.Repeat("é", 130))
	if want := "block rename -- block:pane " + strings.Repeat("é", 128); len(*commands) != 3 || (*commands)[1] != want {
		t.Fatalf("a long name ran %q", *commands)
	}
}

func TestLabelRexPaneAndTabLabelsNothingOutsideALiveRexBlock(t *testing.T) {
	t.Setenv("REX_BLOCK", "")
	commands := fakeRex(t, map[string]string{"whoami --json": whoamiOutput})
	if LabelRexPaneAndTab("fix the build"); len(*commands) > 0 {
		t.Fatalf("outside Rex ran %q", *commands)
	}
	t.Setenv("REX_BLOCK", "block:gone")
	commands = fakeRex(t, nil)
	if LabelRexPaneAndTab("fix the build"); !slices.Equal(*commands, []string{"whoami --json"}) {
		t.Fatalf("for a block that is gone ran %q", *commands)
	}
}

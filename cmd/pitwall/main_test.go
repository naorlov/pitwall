package main

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"

	"pitwall/internal/agents"
	"pitwall/internal/sessionlist"
	"pitwall/internal/ui"
)

// fakeClaude is a program that writes the directory it runs in, its arguments and its environment
// to a file, as `claude` would be started.
func fakeClaude(t *testing.T) (program, record string) {
	t.Helper()
	dir := t.TempDir()
	program, record = filepath.Join(dir, "claude"), filepath.Join(dir, "record")
	script := "#!/bin/sh\n{ pwd; printf '%s\\n' \"$@\"; env; } > " + record + ".part && mv " + record + ".part " + record + "\nsleep 30\n"
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return program, record
}

func readRecord(t *testing.T, record string) string {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if text, err := os.ReadFile(record); err == nil {
			return string(text)
		}
	}
	t.Fatal("the program never started")
	return ""
}

func testHome(t *testing.T) string {
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("REX_BLOCK", "block:beside")
	t.Setenv("TMUX", "/tmp/tmux-socket,1,0")
	return home
}

func TestANewClaudeGetsASessionIDOfItsOwnAndToldThePanePastesRequests(t *testing.T) {
	home := testHome(t)
	program, record := fakeClaude(t)
	child, sessionID, err := startAgent("claude", program, home, "")
	if err != nil {
		t.Fatal(err)
	}
	defer child.End()
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(sessionID) {
		t.Fatalf("session id %q is no UUID", sessionID)
	}
	text := readRecord(t, record)
	if !strings.HasPrefix(text, home+"\n--session-id\n"+sessionID+"\n--append-system-prompt\n") {
		t.Fatalf("started as:\n%s", text)
	}
	if !strings.Contains(text, "\nPITWALL_PANE_PASTES_REQUESTS=1\n") {
		t.Fatalf("not told the pane types requests:\n%s", text)
	}
	if strings.Contains(text, "REX_BLOCK=") || strings.Contains(text, "TMUX=") {
		t.Fatalf("told it runs in a pane of Rex or tmux:\n%s", text)
	}
}

func TestResumingStartsClaudeOnTheDirectorysLastSession(t *testing.T) {
	home := testHome(t)
	transcript := filepath.Join(home, ".claude", "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(home, "-"), "earlier-session.jsonl")
	os.MkdirAll(filepath.Dir(transcript), 0o755)
	os.WriteFile(transcript, []byte("{}\n"), 0o644)
	program, record := fakeClaude(t)
	child, sessionID, err := startAgent("claude", program, home, ui.ResumeLastSession)
	if err != nil {
		t.Fatal(err)
	}
	defer child.End()
	if sessionID != "earlier-session" {
		t.Fatalf("session id = %q", sessionID)
	}
	if text := readRecord(t, record); !strings.HasPrefix(text, home+"\n--resume\nearlier-session\n") {
		t.Fatalf("started as:\n%s", text)
	}
}

func TestResumingWithNoSessionInTheDirectoryFails(t *testing.T) {
	home := testHome(t)
	program, _ := fakeClaude(t)
	if _, _, err := startAgent("claude", program, home, ui.ResumeLastSession); err == nil || !strings.Contains(err.Error(), "no Claude Code session") {
		t.Fatalf("err = %v", err)
	}
}

func TestANewKimiStartsWithNoArgumentsAndIsToldThePanePastesRequests(t *testing.T) {
	home := testHome(t)
	program, record := fakeClaude(t)
	child, sessionID, err := startAgent("kimi", program, home, "")
	if err != nil {
		t.Fatal(err)
	}
	defer child.End()
	if sessionID != agents.KimiPendingSessionID {
		t.Fatalf("session id = %q", sessionID)
	}
	text := readRecord(t, record)
	if args, _, _ := strings.Cut(strings.TrimPrefix(text, home+"\n"), "\n"); strings.HasPrefix(args, "-") {
		t.Fatalf("started with arguments:\n%s", text)
	}
	if !strings.Contains(text, "\nPITWALL_PANE_PASTES_REQUESTS=1\n") {
		t.Fatalf("not told the pane types requests:\n%s", text)
	}
}

func TestResumingKimiContinuesTheDirectorysLastSession(t *testing.T) {
	home := testHome(t)
	program, record := fakeClaude(t)
	child, _, err := startAgent("kimi", program, home, ui.ResumeLastSession)
	if err != nil {
		t.Fatal(err)
	}
	defer child.End()
	if text := readRecord(t, record); !strings.HasPrefix(text, home+"\n--continue\n") {
		t.Fatalf("started as:\n%s", text)
	}
}

func TestResumingASessionByIDStartsItsAgentOnIt(t *testing.T) {
	home := testHome(t)
	for agent, want := range map[string]string{"claude": "--resume\nzz-test-session\n", "kimi": "--session\nzz-test-session\n"} {
		program, record := fakeClaude(t)
		child, sessionID, err := startAgent(agent, program, home, "zz-test-session")
		if err != nil {
			t.Fatal(err)
		}
		defer child.End()
		if sessionID != "zz-test-session" {
			t.Fatalf("%s: session id = %q", agent, sessionID)
		}
		if text := readRecord(t, record); !strings.HasPrefix(text, home+"\n"+want) {
			t.Fatalf("%s started as:\n%s", agent, text)
		}
	}
}

func TestSessionsPrintTabSeparatedForScriptsAndAlignedOnATerminal(t *testing.T) {
	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	sessions := []sessionlist.Session{
		{ID: "zz-test-a", Agent: "claude", Title: "Its\ttitle", LastActive: now.Add(-3 * time.Hour), Live: true, Resumable: true, Goal: "Ship it", StepsDone: 1, StepCount: 2, QuestionCount: 1},
		{ID: "session_zz-test-b", Agent: "kimi", LastActive: now.Add(-50 * time.Hour)},
	}
	var forScripts strings.Builder
	writeSessions(&forScripts, sessions, false, now)
	if want := "zz-test-a\tclaude\t2026-12-11T09:00:00Z\t1/2\t1\tlive\tIts title\tShip it\n" +
		"session_zz-test-b\tkimi\t2026-12-09T10:00:00Z\t0/0\t0\tnot here\t\t\n"; forScripts.String() != want {
		t.Fatalf("for scripts:\n%q\nwant\n%q", forScripts.String(), want)
	}
	var aligned strings.Builder
	writeSessions(&aligned, sessions, true, now)
	lines := strings.Split(aligned.String(), "\n")
	if !strings.HasPrefix(lines[0], "SESSION") || !strings.Contains(lines[1], "  3h  ") || !strings.Contains(lines[2], "  2d  ") ||
		strings.Index(lines[1], "claude") != strings.Index(lines[2], "kimi") {
		t.Fatalf("aligned:\n%s", aligned.String())
	}
}

func TestStatusLineKeepsTheRateLimitsAndPrintsWhatTheWrappedCommandPrints(t *testing.T) {
	stateDir := t.TempDir()
	t.Setenv("XDG_STATE_HOME", stateDir)
	folder := filepath.Join(stateDir, "pitwall", "some-project", "zz-test-session")
	os.MkdirAll(folder, 0o755)
	input := `{"session_id":"zz-test-session","rate_limits":{"five_hour":{"used_percentage":34,"resets_at":1796993400}}}`
	var stdout, stderr strings.Builder
	if code := statusLine([]string{"wc -c | tr -d ' '; printf 'it ran'"}, strings.NewReader(input), &stdout, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	if want := strconv.Itoa(len(input)) + "\nit ran"; stdout.String() != want {
		t.Errorf("printed %q, want %q", stdout.String(), want)
	}
	if _, err := os.Stat(filepath.Join(folder, "ratelimits.json")); err != nil {
		t.Error("the rate limits weren't kept")
	}
	stdout.Reset()
	if code := statusLine(nil, strings.NewReader(input), &stdout, &stderr); code != 0 || stdout.String() != "" {
		t.Errorf("unwrapped: exit %d, printed %q", code, stdout.String())
	}
}

func TestTheViewersLineFeedsKeepTheColumnInATerminalInNewlineMode(t *testing.T) {
	terminal := cvt.NewEmulator(20, 4)
	terminal.WriteString(ansi.SetMode(ansi.ModeLineFeedNewLine))
	pipeRead, pipeWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipeRead.Close()
	if _, err := (lineFeedAsIndWriter{pipeWrite}).Write([]byte(ansi.CursorPosition(5, 1) + "ab\nc")); err != nil {
		t.Fatal(err)
	}
	pipeWrite.Close()
	written, _ := io.ReadAll(pipeRead)
	terminal.Write(written)
	if cell := terminal.CellAt(6, 1); cell == nil || cell.Content != "c" {
		t.Fatalf("the cell after the line feed isn't below where it left off:\n%s", terminal.String())
	}
}

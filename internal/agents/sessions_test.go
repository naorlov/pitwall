package agents

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// testHome makes an empty $HOME for the test, with nothing set that moves the dirs read from it.
func testHome(t *testing.T) string {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("KIMI_CODE_HOME", "")
	t.Setenv("REX_BLOCK", "")
	return home
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func appendFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	file.WriteString(text)
}

func jsonLine(t *testing.T, value map[string]any) string {
	t.Helper()
	line, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(line) + "\n"
}

func statusFileIn(home, sessionID string) string {
	return filepath.Join(home, ".local", "state", "pitwall", "project", sessionID, "status.md")
}

// writeKimiSession makes a Kimi Code session as ~/.kimi-code keeps it, open in the process pid: its index
// line, state.json and presence file. It gives the session's directory.
func writeKimiSession(t *testing.T, home, sessionID, title string, pid int) string {
	kimi := filepath.Join(home, ".kimi-code")
	sessionDir := filepath.Join(kimi, "sessions", "wd_repo_0", sessionID)
	appendFile(t, filepath.Join(kimi, "session_index.jsonl"), jsonLine(t, map[string]any{"sessionId": sessionID, "sessionDir": sessionDir, "workDir": home}))
	writeFile(t, filepath.Join(sessionDir, "state.json"), jsonLine(t, map[string]any{"id": sessionID, "title": title, "cwd": home, "createdAt": 1796700000000}))
	writeFile(t, filepath.Join(sessionDir, "presence", fmt.Sprintf("%d-%s.json", pid, strings.TrimPrefix(sessionID, "session_"))), `{"version": 1}`)
	if err := os.MkdirAll(filepath.Join(sessionDir, "agents", "main"), 0o755); err != nil {
		t.Fatal(err)
	}
	return sessionDir
}

func TestSessionTitleTakesTheGeneratedTitleAndARenameOverridesIt(t *testing.T) {
	home := testHome(t)
	title := &SessionTranscriptReader{SessionID: "test"}
	if got := title.Read(); got != "" {
		t.Fatalf("title before the transcript exists = %q", got)
	}
	transcript := filepath.Join(home, ".claude", "projects", "-some-project", "test.jsonl")
	writeFile(t, transcript, `{"type":"user","message":{"content":"hello"}}`+"\n"+`{"type":"ai-title","aiTitle":"Generated title","sessionId":"test"}`+"\n")
	if got := title.Read(); got != "Generated title" || title.TranscriptPath != transcript {
		t.Fatalf("title = %q from %q", got, title.TranscriptPath)
	}
	appendFile(t, transcript, `{"type":"custom-title","customTitle":"Renamed","sessionId":"test"}`)
	if got := title.Read(); got != "Generated title" {
		t.Fatalf("a line still being written was read: title = %q", got)
	}
	appendFile(t, transcript, "\n"+`{"type":"ai-title","aiTitle":"Newer generated title","sessionId":"test"}`+"\n")
	if got := title.Read(); got != "Renamed" {
		t.Fatalf("title after a rename = %q", got)
	}
	appendFile(t, transcript, `{"type":"custom-title","customTitle":"Tab\there\u001b[31m","sessionId":"test"}`+"\n")
	if got := title.Read(); got != "Tabhere[31m" {
		t.Fatalf("title with control characters = %q", got)
	}
}

func TestSessionTitleFollowsTheTranscriptWhenCdMovesIt(t *testing.T) {
	home := testHome(t)
	projects := filepath.Join(home, ".claude", "projects")
	transcript := filepath.Join(projects, "-some-project", "test.jsonl")
	writeFile(t, transcript, `{"type":"custom-title","customTitle":"Before cd","sessionId":"test"}`+"\n")
	title := &SessionTranscriptReader{SessionID: "test"}
	if got := title.Read(); got != "Before cd" {
		t.Fatalf("title = %q", got)
	}
	moved := filepath.Join(projects, "-other-project", "test.jsonl")
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(transcript, moved); err != nil {
		t.Fatal(err)
	}
	appendFile(t, moved, `{"type":"custom-title","customTitle":"After cd","sessionId":"test"}`+"\n")
	if got := title.Read(); got != "Before cd" {
		t.Fatalf("title on the read that finds the transcript gone = %q", got)
	}
	if got := title.Read(); got != "After cd" || title.TranscriptPath != moved {
		t.Fatalf("title = %q from %q", got, title.TranscriptPath)
	}
}

func TestLatestCwdIgnoresADirectoryInsideTheStateDir(t *testing.T) {
	home := testHome(t)
	work := filepath.Join(home, "work")
	plans := filepath.Join(home, ".local", "state", "pitwall", "home", "plans")
	transcript := filepath.Join(home, ".claude", "projects", "-work", "test.jsonl")
	writeFile(t, transcript, `{"type":"user","cwd":"`+work+`"}`+"\n"+`{"type":"user","cwd":"`+plans+`"}`+"\n")
	reader := &SessionTranscriptReader{SessionID: "test"}
	reader.Read()
	if reader.LatestCwd != work {
		t.Fatalf("latest cwd = %q", reader.LatestCwd)
	}
	if got := SessionCwd("test"); got != work {
		t.Fatalf("SessionCwd = %q", got)
	}
}

func TestSessionTitleOfAKimiSessionComesFromStateJSON(t *testing.T) {
	home := testHome(t)
	sessionID := "session_11111111-1111-1111-1111-111111111111"
	sessionDir := writeKimiSession(t, home, sessionID, "Log parser", os.Getpid())
	title := &SessionTranscriptReader{SessionID: sessionID, IsKimi: true}
	if got := title.Read(); got != "Log parser" {
		t.Fatalf("title = %q", got)
	}
	writeFile(t, filepath.Join(sessionDir, "state.json"), `{"title": "Renamed\n"}`)
	if got := title.Read(); got != "Renamed" {
		t.Fatalf("title after a rename = %q", got)
	}
}

func TestKimiDirIsKimiCodeHomeWhenSet(t *testing.T) {
	home := testHome(t)
	if got := KimiDir(); got != filepath.Join(home, ".kimi-code") {
		t.Fatalf("KimiDir() = %q", got)
	}
	elsewhere := t.TempDir()
	t.Setenv("KIMI_CODE_HOME", elsewhere)
	sessionID := "session_22222222-2222-2222-2222-222222222222"
	sessionDir := filepath.Join(elsewhere, "sessions", "wd_repo_0", sessionID)
	writeFile(t, filepath.Join(elsewhere, "session_index.jsonl"), jsonLine(t, map[string]any{"sessionId": sessionID, "sessionDir": sessionDir}))
	writeFile(t, filepath.Join(sessionDir, "state.json"), `{"title": "Elsewhere"}`)
	if got := (&SessionTranscriptReader{SessionID: sessionID, IsKimi: true}).Read(); got != "Elsewhere" {
		t.Fatalf("title = %q", got)
	}
}

func TestKimiSessionIsFoundByIndexAndPresenceFiles(t *testing.T) {
	home := testHome(t)
	index := filepath.Join(home, ".kimi-code", "session_index.jsonl")
	writeFile(t, index, "not json\n"+`{"sessionId": "plain-id"}`+"\n")
	sessionID := "session_33333333-3333-3333-3333-333333333333"
	sessionDir := writeKimiSession(t, home, sessionID, "Report", os.Getpid())
	writeKimiSession(t, home, "plain-id", "Indexed without the prefix", 1)
	writeFile(t, filepath.Join(sessionDir, "presence", "99999999-other.json"), "{}")
	writeFile(t, filepath.Join(sessionDir, "presence", "lock-file.json"), "{}")
	writeFile(t, filepath.Join(sessionDir, "presence", "42.json"), "{}")

	if got := KimiSessionDir(sessionID); got != sessionDir {
		t.Fatalf("KimiSessionDir() = %q", got)
	}
	if got := KimiSessionDir("unknown"); got != "" {
		t.Fatalf("KimiSessionDir() of an unknown session = %q", got)
	}
	if got := ReadKimiSessionState(sessionID); got != (KimiSessionState{Title: "Report", Cwd: home, CreatedAt: 1796700000000}) {
		t.Fatalf("ReadKimiSessionState() = %+v", got)
	}
	if got := KimiPIDsWithSessionOpen(sessionDir); !slices.Equal(got, []int{os.Getpid(), 99999999}) {
		t.Fatalf("KimiPIDsWithSessionOpen() = %v", got)
	}
	if got := KimiSessionOfPID(os.Getpid()); got != sessionID {
		t.Fatalf("KimiSessionOfPID() = %q", got)
	}
	for _, pid := range []int{0, 7} {
		if got := KimiSessionOfPID(pid); got != "" {
			t.Fatalf("KimiSessionOfPID(%d) = %q", pid, got)
		}
	}
	for id, want := range map[string]bool{sessionID: true, "plain-id": true, "session_not-indexed-yet": true, "0b7c4a9e-claude-session": false} {
		if got := IsKimiSession(id); got != want {
			t.Errorf("IsKimiSession(%q) = %v", id, got)
		}
	}
}

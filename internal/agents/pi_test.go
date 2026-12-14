package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"pitwall/internal/state"
)

func piSessionLines(cwd string) []string {
	return []string{
		`{"type":"session","version":3,"id":"zz-test-pi","timestamp":"2026-12-15T10:00:00.000Z","cwd":"` + cwd + `"}`,
		`{"type":"message","id":"a1","parentId":null,"timestamp":"2026-12-15T10:00:01.000Z","message":{"role":"user","content":"earlier","timestamp":1}}`,
		`{"type":"message","id":"a2","parentId":"a1","timestamp":"2026-12-15T10:00:02.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"c0","name":"bash","arguments":{"command":"make"}}]}}`,
		`{"type":"message","id":"a3","parentId":"a2","timestamp":"2026-12-15T10:00:03.000Z","message":{"role":"user","content":"fix it","timestamp":3}}`,
		`{"type":"message","id":"a4","parentId":"a3","timestamp":"2026-12-15T10:00:04.000Z","message":{"role":"assistant","content":[{"type":"text","text":"On it."},{"type":"toolCall","id":"c1","name":"read","arguments":{"path":"main.go"}},{"type":"toolCall","id":"c2","name":"write","arguments":{"path":"/abs/out.go","content":"x"}}]}}`,
		`{"type":"message","id":"a5","parentId":"a4","timestamp":"2026-12-15T10:00:05.000Z","message":{"role":"toolResult","toolCallId":"c1","toolName":"read","content":[{"type":"text","text":"package main"}],"isError":false}}`,
		`{"type":"custom_message","id":"a6","parentId":"a5","timestamp":"2026-12-15T10:00:06.000Z","customType":"pitwall-gate","content":"rewrite the status","display":false}`,
		`{"type":"message","id":"a7","parentId":"a6","timestamp":"2026-12-15T10:00:07.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"c3","name":"edit","arguments":{"path":"sub/../status.md"}}]}}`,
	}
}

func writePiSession(t *testing.T, lines []string) string {
	path := filepath.Join(t.TempDir(), "session.jsonl")
	os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	return path
}

func TestPiTurnToolCallsAreTheCallsSinceTheUsersLastPromptWithPathsMadeAbsolute(t *testing.T) {
	transcript := writePiSession(t, piSessionLines("/work/app"))
	calls, ok := Pi{}.TurnToolCalls(HookInput{TranscriptPath: transcript})
	want := []ToolCall{{4, "read", "/work/app/main.go", ""}, {4, "write", "/abs/out.go", ""}, {7, "edit", "/work/app/status.md", ""}}
	if !ok || !slices.Equal(calls, want) {
		t.Errorf("TurnToolCalls = %v, %v; want %v", calls, ok, want)
	}
}

func TestPiTurnStartsAtTheRequestsTheExtensionWokeItWith(t *testing.T) {
	lines := piSessionLines("/work/app")
	lines = append(lines,
		`{"type":"custom_message","id":"b1","parentId":"a7","timestamp":"2026-12-15T10:01:00.000Z","customType":"`+PiRequestsMessageType+`","content":"The user queued these requests","display":true}`,
		`{"type":"message","id":"b2","parentId":"b1","timestamp":"2026-12-15T10:01:01.000Z","message":{"role":"assistant","content":[{"type":"toolCall","id":"d1","name":"bash","arguments":{"command":"go test ./..."}}]}}`)
	calls, ok := Pi{}.TurnToolCalls(HookInput{TranscriptPath: writePiSession(t, lines)})
	if want := []ToolCall{{9, "bash", "", "go test ./..."}}; !ok || !slices.Equal(calls, want) {
		t.Errorf("TurnToolCalls = %v, %v; want %v", calls, ok, want)
	}
}

func TestPiTurnToolCallsFailWithoutATranscript(t *testing.T) {
	if _, ok := (Pi{}).TurnToolCalls(HookInput{TranscriptPath: filepath.Join(t.TempDir(), "gone.jsonl")}); ok {
		t.Error("a missing transcript reads as ok")
	}
}

func TestAPiSessionIsKnownByItsFoldersAgentRecord(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	statusFile, err := state.CreateSessionFolder("zz-test-pi-agent", t.TempDir(), "# Goal\n")
	if err != nil {
		t.Fatal(err)
	}
	if IsPiSession("zz-test-pi-agent") {
		t.Error("a session with no agent record is pi's")
	}
	os.WriteFile(state.SessionFile(statusFile, AgentFileName), []byte("pi\n"), 0o644)
	if !IsPiSession("zz-test-pi-agent") {
		t.Error("a session recorded as pi's isn't")
	}
	if _, isPi := NewProcess("zz-test-pi-agent").(*PiProcess); !isPi {
		t.Error("NewProcess doesn't follow a pi session as pi")
	}
}

func writePiRecord(t *testing.T, pid int, record PiProcessRecord) {
	os.MkdirAll(PiProcessRecordsDir(), 0o755)
	data, _ := json.Marshal(record)
	os.WriteFile(filepath.Join(PiProcessRecordsDir(), strconv.Itoa(pid)+".json"), data, 0o644)
}

func TestPiProcessFollowsItsRecordToANewSession(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	pid := os.Getpid()
	writePiRecord(t, pid, PiProcessRecord{SessionID: "zz-test-pi-one", State: StateBusy, Cwd: "/work/app"})
	process := PiProcessOf("zz-test-pi-one", pid)
	process.Read()
	if process.SessionID() != "zz-test-pi-one" || process.State() != StateBusy {
		t.Errorf("read %q, %q", process.SessionID(), process.State())
	}
	writePiRecord(t, pid, PiProcessRecord{SessionID: "zz-test-pi-two", State: StateIdle})
	process.Read()
	if process.SessionID() != "zz-test-pi-two" || process.State() != StateIdle {
		t.Errorf("after /new read %q, %q", process.SessionID(), process.State())
	}
	if _, running := PiProcessRecordOf("zz-test-pi-one", 0); running {
		t.Error("the session pi left still counts as running")
	}
	os.Remove(filepath.Join(PiProcessRecordsDir(), strconv.Itoa(pid)+".json"))
	process.Read()
	if process.State() != "" {
		t.Errorf("a pi whose record is gone is %q", process.State())
	}
}

func TestTheLastPiSessionInADirectoryIsItsNewestFile(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	dir := piSessionsDir("/work/app")
	if want := filepath.Join(PiAgentDir(), "sessions", "--work-app--"); dir != want {
		t.Errorf("sessions of /work/app are in %s, want %s", dir, want)
	}
	os.MkdirAll(dir, 0o755)
	older := filepath.Join(dir, "2026-12-14T10-00-00-000Z_zz-test-old.jsonl")
	newer := filepath.Join(dir, "2026-12-15T10-00-00-000Z_zz-test-new.jsonl")
	os.WriteFile(older, []byte(`{"type":"session","cwd":"/work/app"}`+"\n"), 0o644)
	os.WriteFile(newer, []byte(`{"type":"session","cwd":"/work/app"}`+"\n"), 0o644)
	yesterday := time.Now().Add(-24 * time.Hour)
	os.Chtimes(older, yesterday, yesterday)
	if got := LastPiSessionIn("/work/app"); got != "zz-test-new" {
		t.Errorf("LastPiSessionIn = %q", got)
	}
	if got := PiSessionCwd("zz-test-old"); got != "/work/app" {
		t.Errorf("PiSessionCwd = %q", got)
	}
}

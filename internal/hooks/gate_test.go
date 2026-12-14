package hooks

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pitwall/internal/agents"
	"pitwall/internal/artifacts"
	"pitwall/internal/plans"
	"pitwall/internal/state"
)

func TestASessionOwnsThePlansAndArtifactsItWritesUnlessASessionStillRunningDoes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	statusFile, err := state.CreateSessionFolder("zz-test-writer", t.TempDir(), "# Goal\n")
	if err != nil {
		t.Fatal(err)
	}
	plan := filepath.Join(plans.PlansDir(statusFile), "cache.md")
	artifact := filepath.Join(artifacts.Dir(statusFile), "merge.md")
	ended := filepath.Join(artifacts.Dir(statusFile), "ended.md")
	for _, file := range []string{plan, artifact, ended} {
		os.MkdirAll(filepath.Dir(file), 0o755)
		os.WriteFile(file, []byte("# Doc\n"), 0o644)
	}
	state.SetOwner(artifacts.OwnerFile(ended), "zz-test-ended")
	claimWrittenPlansAndArtifacts("zz-test-writer", statusFile, []string{plan, artifact, ended, "/elsewhere/notes.md"})
	for _, ownerFile := range []string{plans.OwnerFile(plan), artifacts.OwnerFile(artifact), artifacts.OwnerFile(ended)} {
		if owner := state.Owner(ownerFile); owner != "zz-test-writer" {
			t.Errorf("%s names %q", ownerFile, owner)
		}
	}
}

func TestTheGateNamesTheHookEventWhenItDeniesAToolCall(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	statusFile, err := state.CreateSessionFolder("zz-test-paused", t.TempDir(), "# Goal\n")
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(state.SessionFile(statusFile, "pause"), nil, 0o644)
	var stdout bytes.Buffer
	input := `{"session_id": "zz-test-paused", "hook_event_name": "PreToolUse", "tool_name": "Bash", "tool_input": {"command": "ls"}}`
	Gate(agents.Claude{}, strings.NewReader(input), &stdout, io.Discard)
	var output struct {
		HookSpecificOutput map[string]string `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &output); err != nil {
		t.Fatalf("%v: %q", err, stdout.String())
	}
	if got := output.HookSpecificOutput; got["hookEventName"] != "PreToolUse" || got["permissionDecision"] != "deny" {
		t.Errorf("hookSpecificOutput is %v", got)
	}
}

func TestTheStartHookRecordsAPiSessionAndPointsItAtPisInstructions(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "")
	var stdout bytes.Buffer
	input := `{"session_id": "zz-test-pi-start", "source": "startup", "cwd": "` + t.TempDir() + `"}`
	if code := Start("pi", strings.NewReader(input), &stdout); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if !agents.IsPiSession("zz-test-pi-start") {
		t.Error("the session isn't recorded as pi's")
	}
	if !strings.Contains(stdout.String(), "~/.pi/agent/AGENTS.md") {
		t.Errorf("the start hook says %q", stdout.String())
	}
}

func TestTheGateHoldsAPiTurnWhoseWorkCameAfterTheLastStatusWrite(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("PITWALL_PANE_PASTES_REQUESTS", "")
	statusFile, err := state.CreateSessionFolder("zz-test-pi-gate", t.TempDir(), "# Goal\nShip it\n")
	if err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(t.TempDir(), "session.jsonl")
	lines := []string{
		`{"type":"session","version":3,"id":"zz-test-pi-gate","cwd":"/work/app"}`,
		`{"type":"message","id":"a1","parentId":null,"message":{"role":"user","content":"go"}}`,
		`{"type":"message","id":"a2","parentId":"a1","message":{"role":"assistant","content":[{"type":"toolCall","id":"c1","name":"write","arguments":{"path":"` + statusFile + `","content":"x"}}]}}`,
		`{"type":"message","id":"a3","parentId":"a2","message":{"role":"assistant","content":[{"type":"toolCall","id":"c2","name":"bash","arguments":{"command":"make"}}]}}`,
	}
	os.WriteFile(transcript, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	var stdout bytes.Buffer
	input := `{"session_id": "zz-test-pi-gate", "hook_event_name": "Stop", "transcript_path": "` + transcript + `", "cwd": "/work/app"}`
	if code := Gate(agents.Pi{}, strings.NewReader(input), &stdout, io.Discard); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	var output struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &output); err != nil {
		t.Fatalf("%v: %q", err, stdout.String())
	}
	if output.Decision != "block" || !strings.Contains(output.Reason, "is behind this turn's work") {
		t.Errorf("the gate answered %+v", output)
	}
}

func TestASubagentIsHeldToItsStepsFileAlone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	stepsFile := filepath.Join(t.TempDir(), "agents", "poc.md")
	os.MkdirAll(filepath.Dir(stepsFile), 0o755)
	t.Setenv(SubagentFileVariable, stepsFile)
	transcript := filepath.Join(t.TempDir(), "session.jsonl")
	writeTurn := func(calls ...string) {
		lines := []string{
			`{"type":"session","version":3,"id":"zz-test-pi-subagent","cwd":"/work/app"}`,
			`{"type":"message","id":"a1","parentId":null,"message":{"role":"user","content":"go"}}`,
		}
		for i, call := range calls {
			lines = append(lines, `{"type":"message","id":"b`+string(rune('0'+i))+`","message":{"role":"assistant","content":[{"type":"toolCall","id":"c","name":`+call+`}]}}`)
		}
		os.WriteFile(transcript, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	}
	runGate := func(event string) (string, string) {
		var stdout bytes.Buffer
		input := `{"session_id": "zz-test-pi-subagent", "hook_event_name": "` + event + `", "transcript_path": "` + transcript +
			`", "cwd": "/work/app", "tool_name": "write", "tool_input": {"path": "` + stepsFile + `"}}`
		if code := Gate(agents.Pi{}, strings.NewReader(input), &stdout, io.Discard); code != 0 {
			t.Fatalf("exit code %d", code)
		}
		var output struct {
			Decision           string            `json:"decision"`
			Reason             string            `json:"reason"`
			HookSpecificOutput map[string]string `json:"hookSpecificOutput"`
		}
		json.Unmarshal(stdout.Bytes(), &output)
		if event == "PostToolUse" {
			return "", output.HookSpecificOutput["additionalContext"]
		}
		return output.Decision, output.Reason
	}
	stepsWriteCall := `"write","arguments":{"path":"` + stepsFile + `","content":"x"}`
	workCall := `"bash","arguments":{"command":"make"}`

	writeTurn(workCall)
	if decision, reason := runGate("Stop"); decision != "block" || !strings.Contains(reason, "doesn't exist") {
		t.Errorf("with no steps file the gate answered %q %q", decision, reason)
	}
	os.WriteFile(stepsFile, []byte("# Steps\n- [x] Build it\n- [>] Test it\n"), 0o644)
	writeTurn(stepsWriteCall, workCall)
	if decision, reason := runGate("Stop"); decision != "block" || !strings.Contains(reason, "behind your work") || !strings.Contains(reason, "`Test it` is still [>]") {
		t.Errorf("with work after the last write and a step left [>] the gate answered %q %q", decision, reason)
	}
	os.WriteFile(stepsFile, []byte("# Steps\n- [>] Build it\n  - [x] a\n- [>] Test it\n"), 0o644)
	if _, context := runGate("PostToolUse"); !strings.Contains(context, "contradict themselves") {
		t.Errorf("after a write that contradicts itself the gate added %q", context)
	}
	os.WriteFile(stepsFile, []byte("# Steps\n- [x] Build it\n- [x] Test it\n"), 0o644)
	writeTurn(workCall, stepsWriteCall)
	if decision, reason := runGate("Stop"); decision != "" {
		t.Errorf("with the file kept the gate answered %q %q", decision, reason)
	}
	if entries, _ := os.ReadDir(filepath.Join(os.Getenv("XDG_STATE_HOME"), "pitwall")); len(entries) != 0 {
		t.Errorf("the subagent got state of its own: %v", entries)
	}
}

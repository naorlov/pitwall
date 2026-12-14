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

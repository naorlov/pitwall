package hooks

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/resume"
	"pitwall/internal/state"
)

func TestGateSchedulesResumeWhenATurnStopsOnItsUsageLimit(t *testing.T) {
	for name, test := range map[string]struct {
		input, transcript string
		want              bool
	}{
		"StopFailure on rate_limit": {`"hook_event_name": "StopFailure", "error": "rate_limit"`, "", true},
		"StopFailure on another error": {`"hook_event_name": "StopFailure", "error": "server_error"`, "", false},
		"StopFailure with the session limit's message": {`"hook_event_name": "StopFailure", "error": "unknown", "last_assistant_message": "You've hit your session limit · resets 3:45pm"`, "", true},
		"Stop after the limit error": {`"hook_event_name": "Stop"`,
			`{"type":"assistant","isApiErrorMessage":true,"message":{"content":[{"type":"text","text":"You've hit your limit · resets 6:30am"}]}}`, true},
		"Stop after a reply that talks of limits": {`"hook_event_name": "Stop", "last_assistant_message": "The weekly limit resets 22:00, and the session resumes after it."`,
			`{"type":"assistant","message":{"content":[{"type":"text","text":"The weekly limit resets 22:00."}]}}`, false},
		"Stop after an ordinary turn": {`"hook_event_name": "Stop"`,
			`{"type":"assistant","message":{"content":[{"type":"text","text":"Done."}]}}`, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("XDG_STATE_HOME", t.TempDir())
			bin := t.TempDir()
			for _, command := range []string{"systemd-run", "systemctl", "launchctl"} {
				os.WriteFile(filepath.Join(bin, command), []byte("#!/bin/sh\n"), 0o755)
			}
			t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
			statusFile, err := state.CreateSessionFolder("zz-test-limited", t.TempDir(), "# Goal\nWork\n\n# Steps\n- [>] Build\n")
			if err != nil {
				t.Fatal(err)
			}
			resets := time.Now().Add(time.Hour)
			os.WriteFile(state.SessionFile(statusFile, "ratelimits.json"), fmt.Appendf(nil,
				`{"rate_limits": {"five_hour": {"used_percentage": 96, "resets_at": %d}}}`, resets.Unix()), 0o644)
			transcript := filepath.Join(t.TempDir(), "transcript.jsonl")
			os.WriteFile(transcript, []byte(test.transcript+"\n"), 0o644)
			input := `{"session_id": "zz-test-limited", "transcript_path": ` + fmt.Sprintf("%q", transcript) + `, ` + test.input + `}`
			Gate(agents.Claude{}, strings.NewReader(input), io.Discard, io.Discard)
			wait, ok := resume.Read(statusFile)
			if ok != test.want || ok && wait.ResetsAt.Unix() != resets.Unix() {
				t.Errorf("the wait is %+v, %v", wait, ok)
			}
		})
	}
}

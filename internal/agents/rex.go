package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"pitwall/internal/state"
)

// runRex runs the rex CLI and gives what it prints; tests swap it for canned output.
var runRex = func(args ...string) []byte {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, _ := exec.CommandContext(ctx, "rex", args...).Output()
	return output
}

// runRexJSON decodes what rex prints for args into value, which stays as it was when rex fails.
func runRexJSON(value any, args ...string) {
	json.Unmarshal(runRex(args...), value)
}

// LabelRexPaneAndTab names this pane's Rex block, and its window, which is its tab, after name,
// replacing any label they had; nothing outside Rex. Rex takes labels of up to 128 characters.
func LabelRexPaneAndTab(name string) {
	if os.Getenv("REX_BLOCK") == "" || name == "" {
		return
	}
	if runes := []rune(name); len(runes) > 128 {
		name = string(runes[:128])
	}
	// The window is named by its ID: given none, and a REX_BLOCK that is gone, rex would relabel
	// whichever window is active.
	var pane struct {
		BlockID   string `json:"block_id"`
		WindowID  string `json:"window_id"`
		SessionID string `json:"session_id"`
	}
	runRexJSON(&pane, "whoami", "--json")
	if pane.BlockID == "" || pane.WindowID == "" || pane.SessionID == "" {
		return
	}
	runRex("block", "rename", "--", pane.BlockID, name)
	window, _ := json.Marshal(map[string]string{"session_id": pane.SessionID, "window_id": pane.WindowID, "label": name})
	runRex("api", "call", "session.set_window_label", string(window))
}

// RexAgentSessionID is the session of the Claude Code, Kimi Code or pi running in another pane of this
// pane's Rex tab; "" outside Rex or when there is none. Of several, the one whose status was written
// last. Kimi Code and pi are found by their pid alone, not by name: the npm install's process names
// itself kimi-code, and pi runs as node.
func RexAgentSessionID() string {
	if os.Getenv("REX_BLOCK") == "" {
		return ""
	}
	var thisPane struct {
		BlockID  string `json:"block_id"`
		WindowID string `json:"window_id"`
	}
	runRexJSON(&thisPane, "whoami", "--json")
	var listed struct {
		Blocks []struct {
			BlockID string `json:"block_id"`
		} `json:"blocks"`
	}
	runRexJSON(&listed, "block", "ls", "--window", thisPane.WindowID, "--json", "--short=false")
	var statusFiles []string
	for _, block := range listed.Blocks {
		if block.BlockID == thisPane.BlockID {
			continue
		}
		if sessionID := agentSessionInRexBlock(block.BlockID); sessionID != "" {
			statusFiles = append(statusFiles, state.StatusFile(sessionID))
		}
	}
	if len(statusFiles) == 0 {
		return ""
	}
	return state.SessionIDOf(lastWritten(statusFiles))
}

func agentSessionInRexBlock(blockID string) string {
	var process struct {
		Foreground struct {
			PID   int    `json:"pid"`
			Argv0 string `json:"argv0"`
		} `json:"foreground"`
	}
	runRexJSON(&process, "block", "call", "--block", blockID, "process")
	pid := process.Foreground.PID
	if pid <= 0 {
		return ""
	}
	if process.Foreground.Argv0 == "claude" {
		var record claudeProcessRecord
		readJSON(filepath.Join(ClaudeSessionsDir(), fmt.Sprintf("%d.json", pid)), &record)
		if record.SessionID != "" {
			return record.SessionID
		}
	}
	if record, ok := PiProcessRecordOf("", pid); ok {
		return record.SessionID
	}
	return KimiSessionOfPID(pid)
}

// lastWritten is the file modified last, the first of several modified at once; one missing counts as oldest.
func lastWritten(paths []string) string {
	latest, latestTime := "", time.Time{}
	for i, path := range paths {
		var modified time.Time
		if info, err := os.Stat(path); err == nil {
			modified = info.ModTime()
		}
		if i == 0 || modified.After(latestTime) {
			latest, latestTime = path, modified
		}
	}
	return latest
}

// StatusFileToShow is the status file the viewer shows: the given session's, else inside Rex that of the
// agent in another pane of its Rex tab, else the status written last.
func StatusFileToShow(sessionID string) (string, error) {
	if sessionID != "" {
		return state.StatusFile(sessionID), nil
	}
	if sessionID := RexAgentSessionID(); sessionID != "" {
		return state.StatusFile(sessionID), nil
	}
	if latest := lastWritten(state.SessionStatusFiles()); latest != "" {
		return latest, nil
	}
	return "", fmt.Errorf("no status file in %s yet", state.Dir())
}

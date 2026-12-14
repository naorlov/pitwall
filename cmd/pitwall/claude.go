package main

import (
	"cmp"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"pitwall/internal/agents"
	"pitwall/internal/childterm"
	"pitwall/internal/hooks"
	"pitwall/internal/state"
	"pitwall/internal/ui"
)

// startedClaudePrompt tells a Claude Code pitwall started that the pane is already there, and that its
// requests are typed into the session's input rather than queued for pitwall inbox-wait.
const startedClaudePrompt = hooks.PaneIsTherePrompt + " " +
	"Keep the status file updated as the Live session status section of ~/.claude/CLAUDE.md describes, starting with your first reply. " +
	hooks.PaneTypesRequestsPrompt

// startAgent starts program, Claude Code, Kimi Code or pi as agent names it, in dir in a
// pseudo-terminal: on a new session with resume "", else on the session resume names,
// ui.ResumeLastSession for the directory's last. It returns the session it was started on; for a new
// Kimi, which can't be given an id beforehand, agents.KimiPendingSessionID until its session appears.
func startAgent(agent, program, dir, resumeSessionID string) (*childterm.Child, string, error) {
	sessionID := agents.KimiPendingSessionID
	var args []string
	switch {
	case agent == "pi":
		var err error
		if sessionID, args, err = piArgs(dir, resumeSessionID); err != nil {
			return nil, "", err
		}
	case agent == "kimi" && resumeSessionID == ui.ResumeLastSession:
		args = []string{"--continue"}
	case agent == "kimi" && resumeSessionID != "":
		sessionID, args = resumeSessionID, []string{"--session", resumeSessionID}
	case agent == "kimi":
	case resumeSessionID != "":
		sessionID = resumeSessionID
		if resumeSessionID == ui.ResumeLastSession {
			if sessionID = agents.LastClaudeSessionIn(dir); sessionID == "" {
				return nil, "", fmt.Errorf("no Claude Code session to resume in %s", dir)
			}
		}
		args = []string{"--resume", sessionID, "--append-system-prompt", startedClaudePrompt}
	default:
		sessionID = newSessionID()
		args = []string{"--session-id", sessionID, "--append-system-prompt", startedClaudePrompt}
	}
	cmd := exec.Command(program, args...)
	cmd.Dir = dir
	// The agent runs in no pane of Rex or tmux, so it mustn't open one beside itself there.
	for _, variable := range os.Environ() {
		name, _, _ := strings.Cut(variable, "=")
		if name != "REX_BLOCK" && name != "TMUX" && name != "TMUX_PANE" && name != "TERM" {
			cmd.Env = append(cmd.Env, variable)
		}
	}
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	// pi's extension takes the requests from the inbox itself, and wakes pi with them.
	if agent != "pi" {
		cmd.Env = append(cmd.Env, state.PanePastesRequestsVariable+"=1")
	}
	child, err := childterm.Start(cmd, 80, 24)
	if err != nil {
		return nil, "", err
	}
	return child, sessionID, nil
}

// piArgs are pi's arguments for the session resume names, as startAgent takes it. pi resumes a
// session in the directory it was started in, so one resumed in another directory, as /cd asks, is
// forked there under the same id, which keeps its status.
func piArgs(dir, resumeSessionID string) (string, []string, error) {
	prompt := []string{"--append-system-prompt", hooks.PaneIsTherePrompt}
	switch resumeSessionID {
	case "":
		sessionID := newSessionID()
		return sessionID, append([]string{"--session-id", sessionID}, prompt...), nil
	case ui.ResumeLastSession:
		if resumeSessionID = agents.LastPiSessionIn(dir); resumeSessionID == "" {
			return "", nil, fmt.Errorf("no pi session to resume in %s", dir)
		}
	}
	file := cmp.Or(agents.PiSessionFile(resumeSessionID), resumeSessionID)
	if cwd := agents.PiSessionCwd(resumeSessionID); cwd != "" && cwd != dir {
		return resumeSessionID, append([]string{"--fork", file, "--session-id", resumeSessionID}, prompt...), nil
	}
	return resumeSessionID, append([]string{"--session", file}, prompt...), nil
}

func newSessionID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// adoptedAgent is the agent the pane started before it restarted on new code, the status file it
// followed and the agent's name, handed over in the environment; nil when there is none.
func adoptedAgent() (*childterm.Child, string, string, error) {
	handedOver := os.Getenv(ui.HandedOverAgentVariable)
	if handedOver == "" {
		return nil, "", "", nil
	}
	os.Unsetenv(ui.HandedOverAgentVariable)
	var fd uintptr
	var pid int
	var path string
	// A pane before Kimi could be started named no agent after the path: it was Claude.
	agent := "claude"
	if n, err := fmt.Sscanf(handedOver, "%d %d %s %s", &fd, &pid, &path, &agent); n < 3 {
		return nil, "", "", fmt.Errorf("the agent handed over in %s=%q: %w", ui.HandedOverAgentVariable, handedOver, err)
	}
	child, err := childterm.Adopt(fd, pid, 80, 24)
	return child, path, agent, err
}

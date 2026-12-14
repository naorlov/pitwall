package hooks

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"pitwall/internal/agents"
	"pitwall/internal/state"
)

// StarterGoal is the goal of a session whose agent hasn't set one yet.
const StarterGoal = "No goal yet: the agent sets it on its first reply."

const starterStatus = "# Goal\n" + StarterGoal + "\n"

// What an agent the pane started itself is told: the pane is there already, and types the requests in.
const (
	PaneIsTherePrompt       = "The user watches this session's live status in the pitwall pane that started it; do not open another."
	PaneTypesRequestsPrompt = "The pane types the user's requests into this session's input, so pitwall inbox-wait isn't needed."
)

// Start is the SessionStart hook: it gives every new interactive session its folder, under the
// project of the directory it starts in, with a status file, so the pane accepts requests from the
// first moment, and tells the agent to keep it and where its plans and artifacts go. Kimi Code takes
// the text as JSON and fires the hook at a session's first prompt. A pi session's folder records its
// agent, as its id doesn't tell.
func Start(agent string, stdin io.Reader, stdout io.Writer) int {
	if agent == "claude" && os.Getenv("CLAUDE_CODE_ENTRYPOINT") != "cli" {
		return 0
	}
	var input struct {
		SessionID string `json:"session_id"`
		Source    string `json:"source"`
		Cwd       string `json:"cwd"`
	}
	if json.NewDecoder(stdin).Decode(&input) != nil || input.Source == "resume" || input.SessionID == "" {
		return 0
	}
	if input.Cwd == "" {
		input.Cwd, _ = os.Getwd()
	}
	path, err := state.CreateSessionFolder(input.SessionID, input.Cwd, starterStatus)
	if err != nil {
		return 0
	}
	state.NoteOriginChange(path)
	if agent == "pi" {
		os.WriteFile(state.SessionFile(path, agents.AgentFileName), []byte("pi\n"), 0o644)
	}
	where := fmt.Sprintf("Its files are in its session folder, %s, and its plans, artifacts and Later list in its project's, %s; `pitwall paths` prints them again.",
		filepath.Dir(path), state.ProjectDirOf(path))
	if agent == "kimi" {
		context := fmt.Sprintf("This session, %s, has a live status file, %s, which the user can watch and type requests into with `pitwall %s`. %s "+
			"Keep it updated as the Live session status section of ~/.kimi-code/AGENTS.md describes, starting with your first reply: Read the file once, then write to that path.",
			input.SessionID, path, input.SessionID, where)
		// Kimi Code has no --append-system-prompt for the pane that starts it to say so.
		if state.PanePastesRequests() {
			context += " " + PaneIsTherePrompt + " " + PaneTypesRequestsPrompt
		}
		agents.WriteJSON(stdout, map[string]any{"hookSpecificOutput": map[string]string{"additionalContext": context}})
		return 0
	}
	instructions := "~/.claude/CLAUDE.md"
	if agent == "pi" {
		instructions = "~/.pi/agent/AGENTS.md"
	}
	fmt.Fprintf(stdout, "This session has a live status file, %s, which the user can watch and type requests into with `pitwall %s`. %s "+
		"Keep it updated as the Live session status section of %s describes, starting with your first reply.\n", path, input.SessionID, where, instructions)
	return 0
}

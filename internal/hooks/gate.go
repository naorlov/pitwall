// Package hooks answers the agents' hooks: the gate, which holds a turn until the status file is
// kept, and the session start, which gives every new session a status file.
package hooks

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"pitwall/internal/agents"
	"pitwall/internal/artifacts"
	"pitwall/internal/handover"
	"pitwall/internal/plans"
	"pitwall/internal/state"
	"pitwall/internal/status"
)

// InboxHeader comes before the requests handed to the agent; how to handle them is in instructions.md,
// which every session loads.
const InboxHeader = "The user queued these requests in the pitwall pane:"

// Gate is the Stop hook: in a session with a live status file, a turn that did work beyond reading
// may not end until that file has been rewritten after the turn's last non-reading tool call, or
// without the inbox waiter or the pitwall-inbox plugin running to deliver what the user queues. It
// also hands over the requests already queued and empties the inbox. Sessions without the file are
// not gated, nor is a turn the user paused from the pane. Each turn's end, and each status write in
// Kimi, first hands the agent the next comment on a plan or an artifact once it has answered the last.
//
// Kimi Code, having no plugin, also runs it before and after tool calls, as PreToolUse and
// PostToolUse: to deny every call while a pause waits, and to hand over the inbox with the result
// of a status write.
func Gate(agent agents.Agent, stdin io.Reader, stdout, stderr io.Writer) int {
	var input agents.HookInput
	if err := json.NewDecoder(stdin).Decode(&input); err != nil {
		fmt.Fprintln(stderr, "pitwall gate: the hook's input isn't JSON:", err)
		return 1
	}
	path := state.StatusFile(input.SessionID)
	if input.SessionID == "" || !state.Exists(path) {
		return 0
	}
	switch {
	case input.HookEventName == "PreToolUse":
		if !denyWhilePaused(path, stdout) {
			denyBuiltinTaskTrackingTools(agent, input, path, stdout)
		}
	case input.HookEventName == "PostToolUse":
		claimWrittenPlansAndArtifacts(input.SessionID, path, []string{editedFile(input)})
		handover.Comments(path, time.Now())
		deliverInboxWithStatusWrite(input, path, stdout)
	case input.StopHookActive || state.Exists(state.SessionFile(path, "pause")):
		// Queued for the plugin or the waiter to deliver once the turn is over.
		handover.Comments(path, time.Now())
	default:
		calls, ok := agent.TurnToolCalls(input)
		if !ok {
			handover.Comments(path, time.Now())
			return 0
		}
		written := make([]string, len(calls))
		for i, call := range calls {
			written[i] = call.FilePath
		}
		claimWrittenPlansAndArtifacts(input.SessionID, path, written)
		handover.Comments(path, time.Now())
		if reasons := blockReasons(agent, input, path, calls); len(reasons) > 0 {
			return agent.Block(reasons, stdout, stderr)
		}
	}
	return 0
}

// claimWrittenPlansAndArtifacts makes the session the owner of each plan and artifact of its project
// among written that no session that still runs owns, so that comments on it reach its agent.
func claimWrittenPlansAndArtifacts(sessionID, path string, written []string) {
	if !state.InSessionFolder(path) {
		return
	}
	for _, file := range written {
		if filepath.Ext(file) != ".md" {
			continue
		}
		switch filepath.Dir(file) {
		case plans.PlansDir(path):
			agents.ClaimOwnership(plans.OwnerFile(file), sessionID)
		case artifacts.Dir(path), artifacts.ArchiveDir(path):
			agents.ClaimOwnership(artifacts.OwnerFile(file), sessionID)
		}
	}
}

func isStatusUpkeep(call agents.ToolCall) bool {
	return strings.HasPrefix(call.FilePath, state.Dir()) ||
		strings.Contains(call.Command, "pitwall-inbox-wait") || strings.Contains(call.Command, "pitwall inbox-wait")
}

func blockReasons(agent agents.Agent, input agents.HookInput, path string, calls []agents.ToolCall) []string {
	lastWork, lastStatus := -1, -1
	for _, call := range calls {
		if isStatusUpkeep(call) {
			lastStatus = call.Index
		} else if !agent.ReadingTools()[call.Name] {
			lastWork = call.Index
		}
	}
	var reasons []string
	if lastWork > lastStatus {
		reasons = append(reasons, fmt.Sprintf("The live status file %s is behind this turn's work. Rewrite it with Write or "+
			"Edit so its steps and Waiting on you match where things stand.", path))
	}
	text, _ := os.ReadFile(path)
	s := status.Parse(string(text))
	if contradictions := s.Contradictions(); len(contradictions) > 0 {
		reasons = append(reasons, fmt.Sprintf("The steps in the live status file %s contradict themselves:\n- %s\n"+
			"Read the file and rewrite it whole with Write, so each step agrees with its "+
			"substeps and at most one top-level step is [>] or [~].", path, strings.Join(contradictions, "\n- ")))
	}
	if current := s.CurrentSteps(); len(current) > 0 && len(s.WaitingOnYou) == 0 {
		reasons = append(reasons, fmt.Sprintf("The live status file %s has a current step, `%s`, and no question "+
			"under Waiting on you, so nothing explains why the turn is ending. Carry on with the step. "+
			"If you need something from the user, ask it under Waiting on you, as a question with its "+
			"options; if the step waits on background work, say so in its substep and finish. Never "+
			"write under Waiting on you that nothing is needed.", path, current[0].Text))
	}
	for _, misnamed := range misnamedPlans(path) {
		reasons = append(reasons, fmt.Sprintf("The plan %s has a name the pane doesn't show. A plan for review always goes in "+
			"%s/<name>.md, even after other plans were decided: the pane numbers a plan "+
			"itself once it is decided. Move it there with Bash mv, under a name no plan under review has.",
			misnamed, plans.PlansDir(path)))
	}
	if len(s.NothingWaitsLines) > 0 {
		reasons = append(reasons, fmt.Sprintf("The live status file %s says under Waiting on you that nothing waits "+
			"(`%s`). Leave the section empty when nothing is needed: "+
			"the pane counts each item there as a question for the user.", path, s.NothingWaitsLines[0]))
	}
	// Taken here even with a waiter running: the plugin delivers only between Claude's own turns,
	// which a run of back-to-back turns can put off for long. The chat draws a Stop hook's reason
	// as a hook message with the inbox header, not as typed, which is the price of not waiting.
	if state.PanePastesRequests() {
		return reasons
	}
	waiterRunning := state.WaiterRunning(path)
	if queued := state.TakeInbox(path); queued != "" {
		reasons = append(reasons, InboxHeader+"\n"+queued)
	}
	if !waiterRunning {
		if reason := agent.WaiterReason(input.SessionID); reason != "" {
			reasons = append(reasons, reason)
		}
	}
	return reasons
}

// misnamedPlans are plans named as the pane names decided ones, <id>.plan.<n>, which it never shows for review.
func misnamedPlans(path string) []string {
	prefix := state.SessionFile(path, "plan.")
	numbered := regexp.MustCompile(`^\d+$`)
	matches, _ := filepath.Glob(prefix + "*")
	var found []string
	for _, file := range matches {
		if numbered.MatchString(strings.TrimPrefix(file, prefix)) {
			found = append(found, file)
		}
	}
	return found
}

func denyWhilePaused(path string, stdout io.Writer) bool {
	if !state.Exists(state.SessionFile(path, "pause")) {
		return false
	}
	agents.WriteJSON(stdout, map[string]any{"hookSpecificOutput": map[string]string{
		"permissionDecision":       "deny",
		"permissionDecisionReason": "The user paused this session from the pitwall pane. Make no more tool calls, and end your turn now.",
	}})
	return true
}

func denyBuiltinTaskTrackingTools(agent agents.Agent, input agents.HookInput, path string, stdout io.Writer) {
	if !agent.BuiltinTaskTrackingTools()[input.ToolName] {
		return
	}
	agents.WriteJSON(stdout, map[string]any{"hookSpecificOutput": map[string]string{
		"permissionDecision": "deny",
		"permissionDecisionReason": fmt.Sprintf("Track the work in the live status file %s instead. For a new task, write a plan for "+
			"review to %s/<name>.md and wait for its approval before changing code.", path, plans.PlansDir(path)),
	}})
}

// deliverInboxWithStatusWrite appends the queued requests to the result of a write to the status file.
func deliverInboxWithStatusWrite(input agents.HookInput, path string, stdout io.Writer) {
	edited := editedFile(input)
	if state.PanePastesRequests() {
		return
	}
	var output string
	// The hook is given only the first 2000 characters of a result, so a longer one would come back cut.
	if edited != path || json.Unmarshal(input.ToolOutput, &output) != nil || utf8.RuneCountInString(output) >= 2000 {
		return
	}
	if queued := state.TakeInbox(path); queued != "" {
		agents.WriteJSON(stdout, map[string]any{"hookSpecificOutput": map[string]string{
			"updatedToolOutput": output + "\n\n" + InboxHeader + "\n" + queued,
		}})
	}
}

// editedFile is the file a Kimi Code tool call wrote, made absolute against the session's directory.
func editedFile(input agents.HookInput) string {
	var toolInput struct {
		Path string `json:"path"`
	}
	json.Unmarshal(input.ToolInput, &toolInput)
	edited := toolInput.Path
	if !filepath.IsAbs(edited) {
		cwd := input.Cwd
		if cwd == "" {
			cwd = "/"
		}
		edited = filepath.Join(cwd, edited)
	}
	return filepath.Clean(edited)
}

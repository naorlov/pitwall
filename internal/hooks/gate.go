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
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"pitwall/internal/agents"
	"pitwall/internal/artifacts"
	"pitwall/internal/handover"
	"pitwall/internal/plans"
	"pitwall/internal/resume"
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
// Both agents also run it before tool calls, as PreToolUse: to deny every call but a read or a status write while requests
// delivered since the last status write wait to be taken into the status file. Kimi Code, having no
// plugin, also runs it there to deny every call while a pause waits. After a write, as PostToolUse, it
// tells the agent how the status file or a subagent's file just written contradicts itself, and in
// Kimi hands over the inbox with the result of a status write.
func Gate(agent agents.Agent, stdin io.Reader, stdout, stderr io.Writer) int {
	var input agents.HookInput
	if err := json.NewDecoder(stdin).Decode(&input); err != nil {
		fmt.Fprintln(stderr, "pitwall gate: the hook's input isn't JSON:", err)
		return 1
	}
	if file := os.Getenv(SubagentFileVariable); file != "" {
		return subagentGate(agent, input, filepath.Clean(file), stdout, stderr)
	}
	path := state.StatusFile(input.SessionID)
	if input.SessionID == "" || !state.Exists(path) {
		return 0
	}
	if input.HookEventName == "Stop" || input.HookEventName == "StopFailure" {
		armResumeOnLimit(input, path, time.Now())
	}
	if input.HookEventName == "StopFailure" {
		return 0
	}
	switch {
	case input.HookEventName == "PreToolUse":
		if !denyWhilePaused(path, stdout) && !denyToolCallsBeforeStatusRewrite(agent, input, path, stdout) {
			denyBuiltinTaskTrackingTools(agent, input, path, stdout)
		}
	case input.HookEventName == "PostToolUse":
		problems := statusWriteProblemsMessage(toolCallFromHookInput(input).FilePath, path)
		if _, isKimi := agent.(agents.Kimi); !isKimi {
			if problems != "" {
				agents.WriteJSON(stdout, map[string]any{"hookSpecificOutput": map[string]string{
					"hookEventName": "PostToolUse", "additionalContext": problems,
				}})
			}
			return 0
		}
		claimWrittenPlansAndArtifacts(input.SessionID, path, []string{editedFile(input)})
		handover.Comments(path, time.Now())
		deliverInboxWithStatusWrite(input, path, problems, stdout)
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

// armResumeOnLimit has the session resume once the usage limit it stopped on resets: Claude Code ends
// the turn on a rate_limit error or the limit's message, its transcript's last entry is that error, or a window is used up.
// Only StopFailure's last message is an error: Stop's is the agent's own reply, which may well talk of limits.
func armResumeOnLimit(input agents.HookInput, path string, now time.Time) {
	failedOnLimitMessage := input.HookEventName == "StopFailure" && resume.IsLimitMessage(input.LastAssistantMessage)
	stoppedOnLimit := input.Error == "rate_limit" || failedOnLimitMessage || resume.StoppedOnLimit(input.TranscriptPath)
	if input.HookEventName == "StopFailure" && !stoppedOnLimit {
		return
	}
	if window, ok := resume.ExhaustedWindow(path, stoppedOnLimit, now); ok {
		resume.Arm(path, window)
	}
}

// SubagentFileVariable names, in the environment of an agent started as a subagent, the steps file
// under a session's agents/ that it keeps; such an agent has no session of its own.
const SubagentFileVariable = "PITWALL_SUBAGENT_FILE"

// subagentGate holds a subagent to its steps file alone, as Claude Code's subagents are held to
// theirs: after a write to it, it hears how the file contradicts itself, and it may not end while the
// file is missing, behind its last call that did more than read, contradicts itself or has a step
// left [>].
func subagentGate(agent agents.Agent, input agents.HookInput, file string, stdout, stderr io.Writer) int {
	switch {
	case input.HookEventName == "PreToolUse":
	case input.HookEventName == "PostToolUse":
		if problems := statusWriteProblemsMessage(toolCallFromHookInput(input).FilePath, file); problems != "" {
			agents.WriteJSON(stdout, map[string]any{"hookSpecificOutput": map[string]string{
				"hookEventName": "PostToolUse", "additionalContext": problems,
			}})
		}
	case !input.StopHookActive:
		calls, ok := agent.TurnToolCalls(input)
		if !ok {
			return 0
		}
		if reasons := subagentStopReasons(agent, file, calls); len(reasons) > 0 {
			return agent.Block(reasons, stdout, stderr)
		}
	}
	return 0
}

func subagentStopReasons(agent agents.Agent, file string, calls []agents.ToolCall) []string {
	text, err := os.ReadFile(file)
	if err != nil {
		return []string{fmt.Sprintf("%s doesn't exist: write your steps there, in the status file's format.", file)}
	}
	lastWork, lastFileWrite := -1, -1
	for _, call := range calls {
		if call.FilePath == file {
			lastFileWrite = call.Index
		} else if !agent.ReadingTools()[call.Name] {
			lastWork = call.Index
		}
	}
	var reasons []string
	if lastWork > lastFileWrite {
		reasons = append(reasons, fmt.Sprintf("%s is behind your work: rewrite it with Write or Edit so its steps match where things stand.", file))
	}
	return append(reasons, status.Parse(string(text)).SubagentStopReasons()...)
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

// pausedWithPausedSubstep is whether step is paused with a paused substep, which says what it waits on.
func pausedWithPausedSubstep(step status.Step) bool {
	return step.State == "~" && slices.ContainsFunc(step.Substeps, func(sub status.Step) bool { return sub.State == "~" })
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
	if formatErrors := s.WaitingOnYouFormatErrors(); len(formatErrors) > 0 {
		reasons = append(reasons, waitingOnYouFormatMessage(path, formatErrors))
	}
	if current := s.CurrentSteps(); len(current) > 0 && len(s.WaitingOnYou) == 0 && !slices.ContainsFunc(current, pausedWithPausedSubstep) {
		reasons = append(reasons, fmt.Sprintf("The live status file %s has a current step, `%s`, and no question "+
			"under Waiting on you, so nothing explains why the turn is ending. Carry on with the step. "+
			"If you need something from the user, ask it under Waiting on you, as a question with its "+
			"options; if the step waits on background work, mark it and that substep [~], the substep saying so, and finish. Never "+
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
	denyToolCall(stdout, "The user paused this session from the pitwall pane. Make no more tool calls, and end your turn now.")
	return true
}

// denyToolCall names the hook event because Claude Code rejects a hookSpecificOutput without one, and
// then runs the call it was told to deny.
func denyToolCall(stdout io.Writer, reason string) {
	agents.WriteJSON(stdout, map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName": "PreToolUse", "permissionDecision": "deny", "permissionDecisionReason": reason,
	}})
}

// denyToolCallsBeforeStatusRewrite denies every tool call but a read or a status write, once requests were delivered after
// the status file was last written, so the pane shows what the agent made of them before it acts on
// them. A subagent can't write the status file, so its calls go through.
func denyToolCallsBeforeStatusRewrite(agent agents.Agent, input agents.HookInput, path string, stdout io.Writer) bool {
	if input.AgentID != "" || agent.ReadingTools()[input.ToolName] || isStatusUpkeep(toolCallFromHookInput(input)) {
		return false
	}
	delivered, err := os.Stat(state.SessionFile(path, "delivered"))
	if err != nil {
		return false
	}
	if written, err := os.Stat(path); err != nil || !delivered.ModTime().After(written.ModTime()) {
		return false
	}
	denyToolCall(stdout, fmt.Sprintf("Requests from the pane reached you after your last write to the live status file %s. "+
		"Rewrite it first: take the answered questions out of Waiting on you, and add, change or tick the steps "+
		"the requests settle; put the reply to a request that only asks for information in replies.md. Then carry on.", path))
	return true
}

// toolCallFromHookInput is the call a PreToolUse hook asks about; Claude Code names its file file_path, and
// Kimi Code path, often relative.
func toolCallFromHookInput(input agents.HookInput) agents.ToolCall {
	var toolInput struct {
		FilePath string `json:"file_path"`
		Path     string `json:"path"`
		Command  string `json:"command"`
	}
	json.Unmarshal(input.ToolInput, &toolInput)
	call := agents.ToolCall{Name: input.ToolName, FilePath: toolInput.FilePath, Command: toolInput.Command}
	if toolInput.Path != "" {
		call.FilePath = editedFile(input)
	}
	return call
}

func denyBuiltinTaskTrackingTools(agent agents.Agent, input agents.HookInput, path string, stdout io.Writer) {
	if !agent.BuiltinTaskTrackingTools()[input.ToolName] {
		return
	}
	denyToolCall(stdout, fmt.Sprintf("Track the work in the live status file %s instead. For a new task, write a plan for "+
		"review to %s/<name>.md and wait for its approval before changing code.", path, plans.PlansDir(path)))
}

// deliverInboxWithStatusWrite appends the queued requests to the result of a write to the status file.
func deliverInboxWithStatusWrite(input agents.HookInput, path, problems string, stdout io.Writer) {
	edited := editedFile(input)
	var output string
	// The hook is given only the first 2000 characters of a result, so a longer one would come back cut.
	if edited != path || json.Unmarshal(input.ToolOutput, &output) != nil || utf8.RuneCountInString(output) >= 2000 {
		return
	}
	if problems != "" {
		output += "\n\n" + problems
	}
	queued := ""
	if !state.PanePastesRequests() {
		queued = state.TakeInbox(path)
	}
	if queued != "" {
		output += "\n\n" + InboxHeader + "\n" + queued
	}
	if problems != "" || queued != "" {
		agents.WriteJSON(stdout, map[string]any{"hookSpecificOutput": map[string]string{"updatedToolOutput": output}})
	}
}

// statusWriteProblemsMessage says how the file just written contradicts itself, or holds a question the pane can't show, when it is the session's
// status file or a subagent's file beside it, so the agent fixes it in its next write rather than
// leaving a ! in the pane until its turn ends.
func statusWriteProblemsMessage(written, path string) string {
	if written == "" || written != path && filepath.Dir(written) != state.SessionFile(path, "agents") {
		return ""
	}
	text, err := os.ReadFile(written)
	if err != nil {
		return ""
	}
	s := status.Parse(string(text))
	var messages []string
	if contradictions := s.Contradictions(); len(contradictions) > 0 {
		messages = append(messages, fmt.Sprintf("The steps in %s, just written, contradict themselves:\n- %s\nFix it in your next write.",
			written, strings.Join(contradictions, "\n- ")))
	}
	if formatErrors := s.WaitingOnYouFormatErrors(); len(formatErrors) > 0 {
		messages = append(messages, waitingOnYouFormatMessage(written, formatErrors))
	}
	return strings.Join(messages, "\n")
}

func waitingOnYouFormatMessage(path string, formatErrors []string) string {
	return fmt.Sprintf("Waiting on you in %s has %s. Write each question as a `- ` item, in full, "+
		"with its options indented under it as `- ` items.", path, strings.Join(formatErrors, ", and "))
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

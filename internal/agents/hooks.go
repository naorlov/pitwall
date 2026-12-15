// Package agents holds what differs between the agents pitwall runs beside: how each records a
// session, and how its hooks are asked and answered.
package agents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type ToolCall struct {
	// Calls made together share an index, as they count as made at once.
	Index    int
	Name     string
	FilePath string
	Command  string
}

type HookInput struct {
	SessionID      string          `json:"session_id"`
	HookEventName  string          `json:"hook_event_name"`
	TranscriptPath string          `json:"transcript_path"`
	StopHookActive bool            `json:"stop_hook_active"`
	ToolName       string          `json:"tool_name"`
	ToolInput      json.RawMessage `json:"tool_input"`
	ToolOutput     json.RawMessage `json:"tool_output"`
	Cwd            string          `json:"cwd"`
	// The error type a StopFailure hook ends the turn with, such as rate_limit.
	Error string `json:"error"`
	// The text a StopFailure turn ended with, such as Claude Code's usage-limit message.
	LastAssistantMessage string `json:"last_assistant_message"`
	// Set when a Claude Code subagent made the tool call.
	AgentID string `json:"agent_id"`
}

type Agent interface {
	ReadingTools() map[string]bool
	// Tools that track the work in the agent's own way, which the status file replaces.
	BuiltinTaskTrackingTools() map[string]bool
	// TurnToolCalls are the tool calls since the user's last prompt; false when the transcript can't be read.
	TurnToolCalls(input HookInput) ([]ToolCall, bool)
	// WaiterReason asks for the inbox waiter to be started, or is empty where nothing could wake the session.
	WaiterReason(sessionID string) string
	// Block ends the hook refusing the turn's end, and gives the exit code.
	Block(reasons []string, stdout, stderr io.Writer) int
}

func ByName(name string) (Agent, bool) {
	switch name {
	case "claude":
		return Claude{}, true
	case "kimi":
		return Kimi{}, true
	case "pi":
		return Pi{}, true
	}
	return nil, false
}

// WriteJSON writes a hook's answer as one line, its text unescaped.
func WriteJSON(w io.Writer, value any) {
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	encoder.Encode(value)
}

func nonBlankLines(data []byte) [][]byte {
	var lines [][]byte
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) > 0 {
			lines = append(lines, line)
		}
	}
	return lines
}

func stringField(object map[string]any, key string) string {
	value, _ := object[key].(string)
	return value
}

func objectField(object map[string]any, key string) map[string]any {
	value, _ := object[key].(map[string]any)
	return value
}

// Claude is Claude Code: the turn's tool calls from its transcript, and a block as JSON on stdout.
type Claude struct{}

func (Claude) ReadingTools() map[string]bool {
	return map[string]bool{"Read": true, "Grep": true, "Glob": true}
}

func (Claude) BuiltinTaskTrackingTools() map[string]bool { return nil }

func typedByUser(entry map[string]any) bool {
	if stringField(entry, "type") != "user" || entry["isMeta"] == true {
		return false
	}
	switch content := objectField(entry, "message")["content"].(type) {
	case string:
		return true
	case []any:
		for _, block := range content {
			if block, ok := block.(map[string]any); ok && stringField(block, "type") == "tool_result" {
				return false
			}
		}
		return true
	}
	return false
}

// TurnToolCalls reads back from the transcript's end to the user's last prompt, decoding only the
// lines that can matter, as a long session's transcript runs to tens of megabytes.
func (Claude) TurnToolCalls(input HookInput) ([]ToolCall, bool) {
	data, err := os.ReadFile(input.TranscriptPath)
	if input.TranscriptPath == "" || err != nil {
		return nil, false
	}
	lines := nonBlankLines(data)
	lastPrompt := 0
	for i := len(lines) - 1; i >= 0; i-- {
		if !bytes.Contains(lines[i], []byte(`"user"`)) {
			continue
		}
		var entry map[string]any
		if json.Unmarshal(lines[i], &entry) != nil {
			return nil, false
		}
		if typedByUser(entry) {
			lastPrompt = i
			break
		}
	}
	var calls []ToolCall
	for i := lastPrompt; i < len(lines); i++ {
		if !bytes.Contains(lines[i], []byte(`"tool_use"`)) {
			continue
		}
		var entry map[string]any
		if json.Unmarshal(lines[i], &entry) != nil {
			return nil, false
		}
		if stringField(entry, "type") != "assistant" {
			continue
		}
		content, _ := objectField(entry, "message")["content"].([]any)
		for _, block := range content {
			block, ok := block.(map[string]any)
			if !ok || stringField(block, "type") != "tool_use" {
				continue
			}
			toolInput := objectField(block, "input")
			calls = append(calls, ToolCall{i, stringField(block, "name"), stringField(toolInput, "file_path"), stringField(toolInput, "command")})
		}
	}
	return calls, true
}

func (Claude) WaiterReason(sessionID string) string {
	return fmt.Sprintf("Nothing will wake this session when the user queues a request. Run "+
		"`~/.claude/bin/pitwall inbox-wait %s` with Bash and "+
		"run_in_background, then finish. (Not needed once the pitwall-inbox plugin runs in this session.)", sessionID)
}

func (Claude) Block(reasons []string, stdout, stderr io.Writer) int {
	WriteJSON(stdout, map[string]string{"decision": "block", "reason": strings.Join(reasons, "\n\n")})
	return 0
}

// Kimi is Kimi Code: the turn's tool calls from its wire.jsonl, and a block as the reasons on stderr with exit code 2.
type Kimi struct{}

func (Kimi) ReadingTools() map[string]bool {
	return map[string]bool{"Read": true, "Grep": true, "Glob": true, "ReadMediaFile": true}
}

// CreateGoal switches Kimi to auto mode, where it keeps its own todo list, stops updating the status
// file and skips the plan for review.
func (Kimi) BuiltinTaskTrackingTools() map[string]bool {
	return map[string]bool{"CreateGoal": true, "TodoList": true}
}

// TurnToolCalls indexes the calls by their step; a Stop hook's continuation is a turn of its own in
// wire.jsonl, but no new prompt. Kimi Code also runs Stop hooks for subagents, whose transcripts
// aren't read.
func (Kimi) TurnToolCalls(input HookInput) ([]ToolCall, bool) {
	if filepath.Base(filepath.Dir(input.TranscriptPath)) != "main" {
		return nil, false
	}
	data, err := os.ReadFile(input.TranscriptPath)
	if err != nil {
		return nil, false
	}
	var records []map[string]any
	for _, line := range nonBlankLines(data) {
		var record map[string]any
		if json.Unmarshal(line, &record) != nil {
			return nil, false
		}
		records = append(records, record)
	}
	lastPrompt := 0
	for i, record := range records {
		if stringField(record, "type") == "turn.prompt" && stringField(objectField(record, "origin"), "kind") == "user" {
			lastPrompt = i
		}
	}
	steps := map[string]int{}
	var calls []ToolCall
	for _, record := range records[lastPrompt:] {
		event := objectField(record, "event")
		if stringField(record, "type") != "context.append_loop_event" || stringField(event, "type") != "tool.call" {
			continue
		}
		step := fmt.Sprint(event["turnId"], "\x00", event["step"])
		index, seen := steps[step]
		if !seen {
			index = len(steps)
			steps[step] = index
		}
		// display holds the path resolved; args.path is as the model passed it, often relative.
		calls = append(calls, ToolCall{index, stringField(event, "name"), stringField(objectField(event, "display"), "path"), stringField(objectField(event, "args"), "command")})
	}
	return calls, true
}

// WaiterReason is empty: nothing wakes an idle Kimi Code session yet, so requests wait for its next turn.
func (Kimi) WaiterReason(string) string { return "" }

func (Kimi) Block(reasons []string, stdout, stderr io.Writer) int {
	io.WriteString(stderr, strings.Join(reasons, "\n\n"))
	return 2
}

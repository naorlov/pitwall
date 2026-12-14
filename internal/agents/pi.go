package agents

import (
	"bytes"
	"cmp"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"pitwall/internal/selfupdate"
	"pitwall/internal/state"
)

// Pi is pi (pi.dev): its extension in pi/pitwall.ts asks the hooks as Claude Code would, with the
// session file as the transcript, and turns a block, given as Claude's JSON, into a continuation.
type Pi struct{}

func (Pi) ReadingTools() map[string]bool {
	return map[string]bool{"read": true, "grep": true, "find": true, "ls": true}
}

func (Pi) EditingTools() map[string]bool { return map[string]bool{"write": true, "edit": true} }

func (Pi) BuiltinTaskTrackingTools() map[string]bool { return nil }

// TurnToolCalls reads the session file back to the last message the user typed, or that the
// extension started an idle pi with; calls in one assistant message share an index. Paths are made
// absolute against the session's directory, from the file's header.
func (Pi) TurnToolCalls(input HookInput) ([]ToolCall, bool) {
	data, err := os.ReadFile(input.TranscriptPath)
	if input.TranscriptPath == "" || err != nil {
		return nil, false
	}
	type entry struct {
		Type       string `json:"type"`
		Cwd        string `json:"cwd"`
		CustomType string `json:"customType"`
		Message    struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	lines := nonBlankLines(data)
	entries := make([]entry, len(lines))
	for i, line := range lines {
		if json.Unmarshal(line, &entries[i]) != nil {
			return nil, false
		}
	}
	cwd := cmp.Or(input.Cwd, "/")
	lastPrompt := 0
	for i, e := range entries {
		switch {
		case e.Type == "session" && e.Cwd != "":
			cwd = e.Cwd
		case e.Type == "message" && e.Message.Role == "user", e.Type == "custom_message" && e.CustomType == PiRequestsMessageType:
			lastPrompt = i
		}
	}
	var calls []ToolCall
	for i := lastPrompt; i < len(entries); i++ {
		e := entries[i]
		if e.Type != "message" || e.Message.Role != "assistant" {
			continue
		}
		var blocks []struct {
			Type      string `json:"type"`
			Name      string `json:"name"`
			Arguments struct {
				Path    string `json:"path"`
				Command string `json:"command"`
			} `json:"arguments"`
		}
		json.Unmarshal(e.Message.Content, &blocks)
		for _, block := range blocks {
			if block.Type != "toolCall" {
				continue
			}
			path := block.Arguments.Path
			if path != "" && !filepath.IsAbs(path) {
				path = filepath.Join(cwd, path)
			}
			if path != "" {
				path = filepath.Clean(path)
			}
			calls = append(calls, ToolCall{i, block.Name, path, block.Arguments.Command})
		}
	}
	return calls, true
}

// WaiterReason is empty: the extension runs the waiter itself, and wakes pi with what it brings.
func (Pi) WaiterReason(string) string { return "" }

func (Pi) Block(reasons []string, stdout, stderr io.Writer) int {
	return Claude{}.Block(reasons, stdout, stderr)
}

// PiRequestsMessageType is the customType of the message the extension gives pi the user's
// requests in; one that starts a run counts as the user's prompt.
const PiRequestsMessageType = "pitwall-requests"

// PiAgentDir is pi's own directory, which holds its settings, sign-ins and sessions.
func PiAgentDir() string {
	if dir := os.Getenv("PI_CODING_AGENT_DIR"); dir != "" {
		return dir
	}
	return filepath.Join(homeDir(), ".pi", "agent")
}

// AgentFileName is the session folder's record of its agent, which the start hook writes for pi:
// a pi session's id is a UUID, as Claude Code's is.
const AgentFileName = "agent"

func IsPiSession(sessionID string) bool {
	text, _ := os.ReadFile(state.SessionFile(state.StatusFile(sessionID), AgentFileName))
	return strings.TrimSpace(string(text)) == "pi"
}

// SessionAgent is the agent the session is of: claude, kimi or pi.
func SessionAgent(sessionID string) string {
	switch {
	case IsPiSession(sessionID):
		return "pi"
	case IsKimiSession(sessionID):
		return "kimi"
	}
	return "claude"
}

// PiProcessRecordsDir holds the extension's record of each running pi, <pid>.json, which it removes as pi
// ends.
func PiProcessRecordsDir() string { return filepath.Join(selfupdate.RuntimeDir(), "pi") }

// PiProcessRecord is what the extension keeps current about its pi.
type PiProcessRecord struct {
	SessionID   string `json:"sessionId"`
	SessionFile string `json:"sessionFile"`
	Cwd         string `json:"cwd"`
	Name        string `json:"name"`
	Provider    string `json:"provider"`
	State       string `json:"state"`
}

func piProcessRecordRunning(path string) bool {
	pid, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(path), ".json"))
	return err == nil && pid > 0 && syscall.Kill(pid, 0) == nil
}

// PiProcessRecordOf is the record of the running pi with the session open, or of process pid when it is
// above 0; false for none.
func PiProcessRecordOf(sessionID string, pid int) (PiProcessRecord, bool) {
	paths := globIn(PiProcessRecordsDir(), "*.json")
	if pid > 0 {
		paths = []string{filepath.Join(PiProcessRecordsDir(), strconv.Itoa(pid)+".json")}
	}
	for _, path := range paths {
		var record PiProcessRecord
		readJSON(path, &record)
		if record.SessionID != "" && (pid > 0 || record.SessionID == sessionID) && piProcessRecordRunning(path) {
			return record, true
		}
	}
	return PiProcessRecord{}, false
}

// PiProcess follows a pi by the extension's record: the session it is on, which /new and /resume
// change, and whether it is working, asking something, or idle.
type PiProcess struct {
	sessionID string
	pid       int
	state     string
	Record    PiProcessRecord
}

func PiProcessOf(sessionID string, pid int) *PiProcess {
	return &PiProcess{sessionID: sessionID, pid: pid}
}

func (p *PiProcess) Read() {
	record, ok := PiProcessRecordOf(p.sessionID, p.pid)
	if !ok {
		p.state = ""
		return
	}
	p.Record, p.sessionID, p.state = record, record.SessionID, record.State
}

func (p *PiProcess) SessionID() string { return p.sessionID }
func (p *PiProcess) State() string     { return p.state }
func (p *PiProcess) AgentName() string { return "pi" }

// piSessionsDir is where pi keeps a directory's sessions: its path with / made -, between --.
func piSessionsDir(dir string) string {
	return filepath.Join(PiAgentDir(), "sessions", "--"+strings.NewReplacer("/", "-", `\`, "-", ":", "-").Replace(strings.TrimPrefix(dir, "/"))+"--")
}

// PiSessionFile is the file pi keeps the session in, the one written last of several; "" for none.
func PiSessionFile(sessionID string) string {
	return lastWritten(globIn(filepath.Join(PiAgentDir(), "sessions"), filepath.Join("*", "*_"+sessionID+".jsonl")))
}

// PiSessionFilesIn are the files of the pi sessions whose working directory is dir.
func PiSessionFilesIn(dir string) []string { return globIn(piSessionsDir(dir), "*.jsonl") }

// PiSessionIDOf is the id of the session kept in file, named <time>_<id>.jsonl.
func PiSessionIDOf(file string) string {
	_, id, _ := strings.Cut(strings.TrimSuffix(filepath.Base(file), ".jsonl"), "_")
	return id
}

// PiSessionName is the name the session in file was last given, with /name or otherwise.
func PiSessionName(file string) string {
	data, _ := os.ReadFile(file)
	name := ""
	for _, line := range bytes.Split(data, []byte("\n")) {
		if !bytes.Contains(line, []byte(`"session_info"`)) {
			continue
		}
		var info struct {
			Type string `json:"type"`
			Name string `json:"name"`
		}
		if json.Unmarshal(line, &info) == nil && info.Type == "session_info" {
			name = info.Name
		}
	}
	return withoutControlCharacters(name)
}

// LastPiSessionIn is the pi session last written to in dir, which `pi --continue` would resume.
func LastPiSessionIn(dir string) string {
	if latest := lastWritten(PiSessionFilesIn(dir)); latest != "" {
		return PiSessionIDOf(latest)
	}
	return ""
}

// PiSessionCwd is the directory the session file's header names.
func PiSessionCwd(sessionID string) string {
	file, err := os.Open(PiSessionFile(sessionID))
	if err != nil {
		return ""
	}
	defer file.Close()
	head := make([]byte, 64*1024)
	n, _ := io.ReadFull(file, head)
	line, _, _ := bytes.Cut(head[:n], []byte("\n"))
	var header struct {
		Cwd string `json:"cwd"`
	}
	json.Unmarshal(line, &header)
	return header.Cwd
}

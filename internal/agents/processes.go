package agents

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"pitwall/internal/state"
)

// The states of an agent's process; Claude Code's record may hold others, which have no StateWords.
const (
	StateBusy    = "busy"
	StateWaiting = "waiting"
	StateIdle    = "idle"
)

// StateWords say a state in the pane's footer, after the agent's name: "Claude is working".
var StateWords = map[string]string{StateBusy: "working", StateWaiting: "waiting for your answer", StateIdle: "idle"}

// Process follows the agent process a session runs in, read again on each poll.
type Process interface {
	Read()
	// SessionID is the session the process is in now: /clear, /resume or Kimi Code's /new move it to another.
	SessionID() string
	// State is StateBusy, StateWaiting or StateIdle, or "" while no running process is known to have the session.
	State() string
	// AgentName is how the pane's text names the agent.
	AgentName() string
}

func NewProcess(sessionID string) Process {
	if IsPiSession(sessionID) {
		return PiProcessOf(sessionID, 0)
	}
	if IsKimiSession(sessionID) {
		return &KimiProcess{sessionID: sessionID}
	}
	return &ClaudeProcess{sessionID: sessionID}
}

// ClaudeProcess tracks which session a Claude Code process is on, which /clear and /resume switch,
// and whether it is busy, waiting on a dialog, or idle. Claude Code keeps each running process's
// record in ~/.claude/sessions/<pid>.json (undocumented) and deletes the file on exit.
type ClaudeProcess struct {
	sessionID  string
	recordPath string
	state      string
	// The process to follow, when known, as for a Claude Code pitwall started itself.
	pid int
}

// ClaudeProcessOf follows the Claude Code process pid, whichever session it turns out to be in.
func ClaudeProcessOf(sessionID string, pid int) *ClaudeProcess {
	return &ClaudeProcess{sessionID: sessionID, pid: pid}
}

type claudeProcessRecord struct {
	SessionID string `json:"sessionId"`
	Status    string `json:"status"`
	// A session moved to the background continues as a job in a process of its own, under a new
	// session id: the process it left names the job as ParkedJobID, the job's own record as JobID.
	ParkedJobID string `json:"parkedJobId"`
	JobID       string `json:"jobId"`
}

func findClaudeProcessRecordPath(matches func(claudeProcessRecord) bool) string {
	for _, path := range globIn(ClaudeSessionsDir(), "*.json") {
		var record claudeProcessRecord
		readJSON(path, &record)
		if matches(record) && claudeProcessRunning(path) {
			return path
		}
	}
	return ""
}

// claudeProcessRunning is whether the process a record is named after, <pid>.json, still runs: one
// that crashed leaves its record behind.
func claudeProcessRunning(recordPath string) bool {
	pid, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(recordPath), ".json"))
	return err == nil && pid > 0 && syscall.Kill(pid, 0) == nil
}

func (p *ClaudeProcess) Read() {
	switch {
	case p.recordPath == "" && p.pid > 0:
		if path := filepath.Join(ClaudeSessionsDir(), strconv.Itoa(p.pid)+".json"); state.Exists(path) {
			p.recordPath = path
		}
	case p.recordPath == "":
		p.recordPath = findClaudeProcessRecordPath(func(record claudeProcessRecord) bool { return record.SessionID == p.sessionID })
	case !state.Exists(p.recordPath) || !claudeProcessRunning(p.recordPath):
		p.recordPath, p.state = "", ""
	default:
		// A file caught mid-write reads as empty.
		var record claudeProcessRecord
		readJSON(p.recordPath, &record)
		if parkedJobID := record.ParkedJobID; parkedJobID != "" {
			if jobRecordPath := findClaudeProcessRecordPath(func(record claudeProcessRecord) bool { return record.JobID == parkedJobID }); jobRecordPath != "" {
				p.recordPath, record = jobRecordPath, claudeProcessRecord{}
				readJSON(jobRecordPath, &record)
			}
		}
		if record.SessionID != "" {
			p.sessionID = record.SessionID
		}
		switch record.Status {
		case "":
		// Claude Code records "shell" while a background shell runs; it accepts typed requests then, as when busy.
		case "shell":
			p.state = StateBusy
		default:
			p.state = record.Status
		}
	}
}

func (p *ClaudeProcess) SessionID() string { return p.sessionID }
func (p *ClaudeProcess) State() string     { return p.state }
func (p *ClaudeProcess) AgentName() string { return "Claude" }

// KimiProcess tracks which session a Kimi Code process is on, which /new and resuming switch, and
// whether it is busy, waiting on a dialog, or idle: the process by its presence file, the rest from
// the session's transcript, wire.jsonl.
type KimiProcess struct {
	sessionID        string
	pid              int
	sessionDir       string
	transcriptOffset int64
	turnOpen         bool
	// The dialogs asked and not yet answered, by their id as wire.jsonl writes it.
	openDialogs map[string]bool
	state       string
}

// KimiPendingSessionID stands for the session of a Kimi Code the pane started, until Kimi opens one
// on its first prompt: Kimi can't be given an id beforehand.
const KimiPendingSessionID = "kimi-pending"

// KimiProcessOf follows the Kimi Code process pid, whichever session it opens or moves to.
func KimiProcessOf(sessionID string, pid int) *KimiProcess {
	if sessionID == KimiPendingSessionID {
		sessionID = ""
	}
	return &KimiProcess{sessionID: sessionID, pid: pid}
}

func (p *KimiProcess) Read() {
	if p.sessionID == "" {
		if p.sessionID = KimiSessionOfPID(p.pid); p.sessionID == "" {
			return
		}
	}
	if p.sessionDir == "" {
		p.sessionDir = KimiSessionDir(p.sessionID)
		if p.sessionDir == "" {
			return
		}
	}
	pids := KimiPIDsWithSessionOpen(p.sessionDir)
	if !slices.Contains(pids, p.pid) {
		if movedTo := KimiSessionOfPID(p.pid); movedTo != "" {
			*p = KimiProcess{sessionID: movedTo, pid: p.pid, state: p.state}
			return
		}
		p.pid = 0
		if len(pids) > 0 {
			p.pid = pids[0]
		}
	}
	if p.pid == 0 {
		p.state = ""
		return
	}
	type wireRecord struct {
		Type string          `json:"type"`
		ID   json.RawMessage `json:"id"`
	}
	var records []wireRecord
	records, p.transcriptOffset = readNewRecords[wireRecord](filepath.Join(p.sessionDir, "agents", "main", "wire.jsonl"), p.transcriptOffset)
	for _, record := range records {
		switch record.Type {
		case "turn.prompt":
			p.turnOpen = true
		case "turn.ended":
			p.turnOpen = false
		case "interaction.request":
			if p.openDialogs == nil {
				p.openDialogs = map[string]bool{}
			}
			p.openDialogs[string(record.ID)] = true
		case "interaction.resolved":
			delete(p.openDialogs, string(record.ID))
		}
	}
	switch {
	case len(p.openDialogs) > 0:
		p.state = StateWaiting
	case p.turnOpen:
		p.state = StateBusy
	default:
		p.state = StateIdle
	}
}

func (p *KimiProcess) SessionID() string { return p.sessionID }
func (p *KimiProcess) State() string     { return p.state }
func (p *KimiProcess) AgentName() string { return "Kimi" }

// SessionRunning is whether an agent process has the session open now.
func SessionRunning(sessionID string) bool {
	if IsPiSession(sessionID) {
		_, running := PiProcessRecordOf(sessionID, 0)
		return running
	}
	if IsKimiSession(sessionID) {
		dir := KimiSessionDir(sessionID)
		return dir != "" && len(KimiPIDsWithSessionOpen(dir)) > 0
	}
	return findClaudeProcessRecordPath(func(record claudeProcessRecord) bool { return record.SessionID == sessionID }) != ""
}

// ClaimOwnership makes the session the owner, in ownerFile, of the plan or artifact beside it, unless
// another session that still runs is: comments on it then go to the session's agent.
func ClaimOwnership(ownerFile, sessionID string) {
	if owner := state.Owner(ownerFile); owner != sessionID && (owner == "" || !SessionRunning(owner)) {
		state.SetOwner(ownerFile, sessionID)
	}
}

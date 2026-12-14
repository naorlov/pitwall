package agents

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"pitwall/internal/state"
)

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}

// ClaudeProjectsDir holds Claude Code's transcripts, a directory for each working directory.
func ClaudeProjectsDir() string { return filepath.Join(homeDir(), ".claude", "projects") }

// ClaudeSessionsDir holds Claude Code's record of each running process, <pid>.json.
func ClaudeSessionsDir() string { return filepath.Join(homeDir(), ".claude", "sessions") }

func KimiDir() string {
	if dir := os.Getenv("KIMI_CODE_HOME"); dir != "" {
		return dir
	}
	return filepath.Join(homeDir(), ".kimi-code")
}

// EditingTools are the tools that change the file at the path they are given.
func (Claude) EditingTools() map[string]bool {
	return map[string]bool{"Write": true, "Edit": true, "MultiEdit": true, "NotebookEdit": true}
}

func (Kimi) EditingTools() map[string]bool {
	return map[string]bool{"Write": true, "Edit": true}
}

var globEscaper = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`)

// globIn gives the paths under dir that pattern matches, sorted; dir's own name is taken literally.
func globIn(dir, pattern string) []string {
	found, _ := filepath.Glob(filepath.Join(globEscaper.Replace(dir), pattern))
	return found
}

func firstGlobIn(dir, pattern string) string {
	if found := globIn(dir, pattern); len(found) > 0 {
		return found[0]
	}
	return ""
}

// readJSON decodes the file into value as far as it can; a file missing or caught mid-write leaves value as it was.
func readJSON(path string, value any) {
	if data, err := os.ReadFile(path); err == nil {
		json.Unmarshal(data, value)
	}
}

// readCompleteLines reads the file from offset up to its last newline: a line still being written
// waits for the next read.
func readCompleteLines(path string, offset int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return nil, err
	}
	chunk, err := io.ReadAll(file)
	if err != nil {
		return nil, err
	}
	return chunk[:bytes.LastIndexByte(chunk, '\n')+1], nil
}

// readNewRecords decodes the JSON lines written to the file after offset, and gives where they end.
func readNewRecords[Record any](path string, offset int64) ([]Record, int64) {
	complete, err := readCompleteLines(path, offset)
	if err != nil {
		return nil, offset
	}
	var records []Record
	for line := range bytes.Lines(complete) {
		var record Record
		if json.Unmarshal(line, &record) == nil {
			records = append(records, record)
		}
	}
	return records, offset + int64(len(complete))
}

func withoutControlCharacters(text string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, text)
}

// SessionTranscriptReader follows a session's title and working directory: Claude Code's from its
// transcript, where a /rename overrides the title it generates; Kimi Code's title from the session's
// state.json; pi's both from its extension's record.
type SessionTranscriptReader struct {
	SessionID string
	IsKimi    bool
	IsPi      bool
	// LatestCwd is the working directory the Claude Code session's transcript last records outside the
	// state dir, "" before any: an agent that cd's in there to edit its files still works where it was.
	LatestCwd string
	// TranscriptPath is the Claude Code session's transcript, "" until it is found.
	TranscriptPath   string
	transcriptOffset int64
	generatedTitle   string
	customTitle      string
}

// Read reads what the transcript added since the last read, updating LatestCwd, and returns the title.
func (t *SessionTranscriptReader) Read() string {
	if t.IsKimi {
		return withoutControlCharacters(ReadKimiSessionState(t.SessionID).Title)
	}
	if t.IsPi {
		record, _ := PiProcessRecordOf(t.SessionID, 0)
		if record.Cwd != "" && !state.Within(record.Cwd, state.Dir()) {
			t.LatestCwd = record.Cwd
		}
		return withoutControlCharacters(record.Name)
	}
	if t.TranscriptPath == "" {
		t.TranscriptPath = firstGlobIn(ClaudeProjectsDir(), filepath.Join("*", t.SessionID+".jsonl"))
		if t.TranscriptPath == "" {
			return ""
		}
	}
	complete, err := readCompleteLines(t.TranscriptPath, t.transcriptOffset)
	if err != nil {
		// /cd moves the transcript into the projects directory of the new working directory.
		t.TranscriptPath, t.transcriptOffset = "", 0
	}
	t.transcriptOffset += int64(len(complete))
	for line := range bytes.Lines(complete) {
		if !bytes.Contains(line, []byte(`-title"`)) && !bytes.Contains(line, []byte(`"cwd"`)) {
			continue
		}
		var record struct {
			Type        string `json:"type"`
			AITitle     string `json:"aiTitle"`
			CustomTitle string `json:"customTitle"`
			Cwd         string `json:"cwd"`
		}
		if json.Unmarshal(line, &record) != nil {
			continue
		}
		if record.Cwd != "" && !state.Within(record.Cwd, state.Dir()) {
			t.LatestCwd = record.Cwd
		}
		switch {
		case record.Type == "ai-title" && record.AITitle != "":
			t.generatedTitle = record.AITitle
		case record.Type == "custom-title" && record.CustomTitle != "":
			t.customTitle = record.CustomTitle
		}
	}
	if t.customTitle != "" {
		return withoutControlCharacters(t.customTitle)
	}
	return withoutControlCharacters(t.generatedTitle)
}

// kimiSessionIndex is Kimi Code's session_index.jsonl: each session's directory and the working
// directory it was started in.
func kimiSessionIndex() []kimiIndexEntry {
	index, err := os.ReadFile(filepath.Join(KimiDir(), "session_index.jsonl"))
	if err != nil {
		return nil
	}
	var entries []kimiIndexEntry
	for line := range bytes.Lines(index) {
		var entry kimiIndexEntry
		if json.Unmarshal(line, &entry) == nil && entry.SessionID != "" && entry.SessionDir != "" {
			entries = append(entries, entry)
		}
	}
	return entries
}

type kimiIndexEntry struct {
	SessionID  string `json:"sessionId"`
	SessionDir string `json:"sessionDir"`
	WorkDir    string `json:"workDir"`
}

// KimiSessionDir is where Kimi Code keeps a session, as its session_index.jsonl lists it; "" for a
// session not Kimi's.
func KimiSessionDir(sessionID string) string {
	for _, entry := range kimiSessionIndex() {
		if entry.SessionID == sessionID {
			return entry.SessionDir
		}
	}
	return ""
}

// KimiSessionsIn are the Kimi Code sessions whose working directory is dir.
func KimiSessionsIn(dir string) []string {
	var found []string
	for _, entry := range kimiSessionIndex() {
		if entry.WorkDir == dir {
			found = append(found, entry.SessionID)
		}
	}
	return found
}

// KimiSessionState is what a Kimi Code session's state.json holds that pitwall reads.
type KimiSessionState struct {
	Title string `json:"title"`
	Cwd   string `json:"cwd"`
	// CreatedAt and UpdatedAt are in milliseconds since the epoch, as Kimi Code keeps its times.
	CreatedAt int64 `json:"createdAt"`
	UpdatedAt int64 `json:"updatedAt"`
	Archived  bool  `json:"archived"`
}

func ReadKimiSessionState(sessionID string) KimiSessionState {
	var sessionState KimiSessionState
	if dir := KimiSessionDir(sessionID); dir != "" {
		readJSON(filepath.Join(dir, "state.json"), &sessionState)
	}
	return sessionState
}

// KimiPIDsWithSessionOpen are the Kimi Code processes that have the session open, lowest first:
// each keeps presence/<pid>-<uuid>.json in its directory until it exits. (Its lock file is there
// only while a turn runs.)
func KimiPIDsWithSessionOpen(sessionDir string) []int {
	var pids []int
	for _, presence := range globIn(filepath.Join(sessionDir, "presence"), "*-*.json") {
		digits, _, _ := strings.Cut(filepath.Base(presence), "-")
		if pid, err := strconv.ParseUint(digits, 10, 0); err == nil {
			pids = append(pids, int(pid))
		}
	}
	slices.Sort(pids)
	return slices.Compact(pids)
}

// KimiSessionOfPID is the session a Kimi Code process has open, by its presence file; "" for none.
func KimiSessionOfPID(pid int) string {
	if pid <= 0 {
		return ""
	}
	presence := firstGlobIn(KimiDir(), fmt.Sprintf("sessions/*/*/presence/%d-*.json", pid))
	if presence == "" {
		return ""
	}
	return filepath.Base(filepath.Dir(filepath.Dir(presence)))
}

func IsKimiSession(sessionID string) bool {
	return strings.HasPrefix(sessionID, "session_") || KimiSessionDir(sessionID) != ""
}

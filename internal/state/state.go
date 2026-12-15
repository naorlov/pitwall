// Package state is where each session's files live: its status, plans, drafts and inbox, under the
// state dir, shared by every agent.
package state

import (
	"cmp"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

func Dir() string { return filepath.Join(StateHome(), "pitwall") }

// StateHome is where programs keep their state: $XDG_STATE_HOME, else ~/.local/state.
func StateHome() string {
	if base := os.Getenv("XDG_STATE_HOME"); base != "" {
		return base
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state")
}

// StatusFile is a session's status file, status.md in its folder. A session with no folder yet gets
// the one it would have under the project of the current directory; one from before session
// folders, whose files sit side by side as <id>.<suffix>, keeps <id>.md until it is migrated.
func StatusFile(sessionID string) string {
	if dir := SessionDir(sessionID); dir != "" {
		return filepath.Join(dir, StatusFileName)
	}
	if flat := filepath.Join(Dir(), sessionID+".md"); Exists(flat) {
		return flat
	}
	cwd, _ := os.Getwd()
	return filepath.Join(ProjectDir(cmp.Or(ProjectName(cwd), UnsortedProject)), sessionID, StatusFileName)
}

// SessionFile is the session's file named name: in the session's folder, or <id>.<name> beside a
// status file from before session folders.
func SessionFile(statusFile, name string) string {
	if InSessionFolder(statusFile) {
		return filepath.Join(filepath.Dir(statusFile), name)
	}
	return strings.TrimSuffix(statusFile, ".md") + "." + name
}

// StatusFileOf is the status file whose SessionFile named name is sessionFile.
func StatusFileOf(sessionFile, name string) string {
	if filepath.Base(sessionFile) == name {
		return filepath.Join(filepath.Dir(sessionFile), StatusFileName)
	}
	return strings.TrimSuffix(sessionFile, "."+name) + ".md"
}

// InSessionFolder is whether statusFile is status.md in a session's folder, rather than <id>.md
// beside other sessions' files.
func InSessionFolder(statusFile string) bool { return filepath.Base(statusFile) == StatusFileName }

// SessionIDOf is the id of the session whose status file statusFile is.
func SessionIDOf(statusFile string) string {
	if InSessionFolder(statusFile) {
		return filepath.Base(filepath.Dir(statusFile))
	}
	return strings.TrimSuffix(filepath.Base(statusFile), ".md")
}

// ProjectDirOf is the directory of the project whose session statusFile is, after any moves: a
// session left in a project another machine moved finds its plans and artifacts where they went.
// "" for a status file from before session folders.
func ProjectDirOf(statusFile string) string {
	if InSessionFolder(statusFile) {
		project := filepath.Dir(filepath.Dir(statusFile))
		return ProjectDirIn(filepath.Dir(project), filepath.Base(project))
	}
	return ""
}

// TakeInbox takes the requests queued in the pane, records them as delivered and empties the inbox.
func TakeInbox(statusFile string) string {
	inbox := SessionFile(statusFile, "inbox")
	taken := inbox + ".taken"
	if err := os.Rename(inbox, taken); err != nil {
		return ""
	}
	queued, _ := os.ReadFile(taken)
	if delivered, err := os.OpenFile(SessionFile(statusFile, "delivered"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		delivered.Write(queued)
		delivered.Close()
	}
	os.Remove(taken)
	return strings.TrimSpace(string(queued))
}

// The inbox and the history hold a request a line; a request's later lines follow it indented by
// RequestLineIndent, which no request starts with, since requests are trimmed.
const RequestLineIndent = "  "

func IndentRequestLines(request string) string {
	return strings.ReplaceAll(request, "\n", "\n"+RequestLineIndent)
}

// AppendRequest adds the request to the inbox or the history at path.
func AppendRequest(path, request string) {
	// A Kimi the pane started has no session folder until its first prompt opens its session.
	os.MkdirAll(filepath.Dir(path), 0o755)
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	file.WriteString(IndentRequestLines(request) + "\n")
	file.Close()
}

// PanePastesRequestsVariable, set to 1, tells a Claude Code pitwall started itself, and its hooks, that
// the pane types the user's requests into its input: nothing else is to take them from the inbox.
const PanePastesRequestsVariable = "PITWALL_PANE_PASTES_REQUESTS"

func PanePastesRequests() bool { return os.Getenv(PanePastesRequestsVariable) == "1" }

// WaiterRunning is whether pitwall-inbox-wait runs for the session, to wake it with a request.
func WaiterRunning(statusFile string) bool {
	text, err := os.ReadFile(SessionFile(statusFile, "waiter.pid"))
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(text)))
	return err == nil && pid > 0 && syscall.Kill(pid, 0) == nil
}

func Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

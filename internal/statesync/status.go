package statesync

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LastSync is how the last sync went, which the Later tab shows.
type LastSync struct {
	SyncedAt time.Time `json:"synced_at,omitzero"`
	FailedAt time.Time `json:"failed_at,omitzero"`
	Error    string    `json:"error,omitempty"`
}

// LastSyncFile is where a sync records how it went.
func LastSyncFile(stateDir string) string {
	return filepath.Join(stateDir, ".git", "pitwall-last-sync.json")
}

// ReadLastSync is how the last sync of the state dir went; zero when it never ran.
func ReadLastSync(stateDir string) LastSync {
	var last LastSync
	if text, err := os.ReadFile(LastSyncFile(stateDir)); err == nil {
		json.Unmarshal(text, &last)
	}
	return last
}

func recordLastSync(stateDir string, syncErr error, now time.Time) {
	last := ReadLastSync(stateDir)
	if syncErr == nil {
		last = LastSync{SyncedAt: now}
	} else {
		last.FailedAt, last.Error = now, syncErr.Error()
	}
	if text, err := json.Marshal(last); err == nil {
		os.WriteFile(LastSyncFile(stateDir)+".writing", text, 0o644)
		os.Rename(LastSyncFile(stateDir)+".writing", LastSyncFile(stateDir))
	}
}

// Status is how syncing stands on this machine, read from files alone, so a pane can show it as often as
// it draws without running git.
type Status struct {
	IsRepo bool
	// Remote is origin's URL.
	Remote         string
	TimerOn        bool
	SettingsShared bool
	Last           LastSync
}

// ReadStatus is how syncing the state dir stands, with home where the timer's files would be.
func ReadStatus(stateDir, home string) Status {
	status := Status{IsRepo: IsRepo(stateDir), SettingsShared: true, Last: ReadLastSync(stateDir)}
	if !status.IsRepo {
		return status
	}
	config := readGitConfig(filepath.Join(stateDir, ".git", "config"))
	status.Remote = config[`remote "origin".url`]
	switch strings.ToLower(config["pitwall.syncsettings"]) {
	case "false", "no", "off", "0":
		status.SettingsShared = false
	}
	status.TimerOn = TimerInstalled(home)
	return status
}

// readGitConfig is a git config file's values, by section and key as `section.key` or
// `section "subsection".key`, section and key in lower case as git compares them.
func readGitConfig(file string) map[string]string {
	text, _ := os.ReadFile(file)
	values := map[string]string{}
	section := ""
	for line := range strings.Lines(string(text)) {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[':
			header := strings.TrimSuffix(strings.TrimPrefix(line, "["), "]")
			name, subsection, found := strings.Cut(header, " ")
			section = strings.ToLower(name)
			if found {
				section += " " + strings.TrimSpace(subsection)
			}
		default:
			key, value, _ := strings.Cut(line, "=")
			values[section+"."+strings.ToLower(strings.TrimSpace(key))] = strings.Trim(strings.TrimSpace(value), `"`)
		}
	}
	return values
}

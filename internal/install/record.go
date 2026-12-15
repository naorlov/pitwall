package install

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
)

// SetupParts are what setup sets up. A release whose setup adds one asks before setting it up.
var SetupParts = []string{"links", "claude-hooks", "claude-status-line", "claude-md", "claude-plugins", "kimi", "pi"}

// Record is what the last setup did: which version ran it, the install it pointed things at, and
// what an uninstall needs to put each file back as it was.
type Record struct {
	Version string     `json:"version"`
	Install Install    `json:"install"`
	Parts   []string   `json:"parts"`
	Undo    UndoRecord `json:"undo"`
	// HooksDeclined is a user who took the hooks out and said not to put them back.
	HooksDeclined bool `json:"hooks_declined,omitempty"`
}

// UndoRecord is what setup changed from scratch, kept from the first setup that changed it, for uninstall.
type UndoRecord struct {
	// Created are the files setup made.
	Created []string `json:"created,omitempty"`
	// Links are the links setup replaced, by path, with the target each had.
	Links map[string]string `json:"links,omitempty"`
	// OriginalEndings are how each file ended before setup: the text setup took off its end, or "\n" when it added a line break before its own.
	OriginalEndings map[string]string `json:"tails,omitempty"`
	// Keys are the keys setup added to a JSON file, each as its path from the top.
	Keys map[string][][]string `json:"keys,omitempty"`
}

func (u *UndoRecord) created(path string) {
	if !slices.Contains(u.Created, path) {
		u.Created = append(u.Created, path)
	}
}

func (u *UndoRecord) wasCreated(path string) bool { return slices.Contains(u.Created, path) }

func (u *UndoRecord) link(path, target string) {
	if u.Links == nil {
		u.Links = map[string]string{}
	}
	if _, ok := u.Links[path]; !ok {
		u.Links[path] = target
	}
}

func (u *UndoRecord) recordEnding(path, ending string) {
	if u.OriginalEndings == nil {
		u.OriginalEndings = map[string]string{}
	}
	u.OriginalEndings[path] = ending
}

func (u *UndoRecord) key(path string, key ...string) {
	if u.Keys == nil {
		u.Keys = map[string][][]string{}
	}
	if !slices.ContainsFunc(u.Keys[path], func(k []string) bool { return slices.Equal(k, key) }) {
		u.Keys[path] = append(u.Keys[path], key)
	}
}

func (u *UndoRecord) addedKey(path string, key ...string) bool {
	return slices.ContainsFunc(u.Keys[path], func(k []string) bool { return slices.Equal(k, key) })
}

// RecordPath is the setup record. It sits outside the install folder, which an update swaps out and
// which may be a clone, where it would show as a change of its own.
func RecordPath() string { return filepath.Join(DataDir(), "pitwall-setup.json") }

// ReadRecord is the last setup's record; nil when setup never ran, or ran from install.sh before
// there was one.
func ReadRecord() *Record {
	data, err := os.ReadFile(RecordPath())
	if err != nil {
		return nil
	}
	var record Record
	if json.Unmarshal(data, &record) != nil {
		return nil
	}
	return &record
}

func writeRecord(record *Record) error {
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(RecordPath()), 0o755); err != nil {
		return err
	}
	return os.WriteFile(RecordPath(), append(data, '\n'), 0o644)
}

// DeclineHooks notes that the user wants the hooks they took out left out, so pitwall stops asking.
func DeclineHooks() {
	if record := ReadRecord(); record != nil {
		record.HooksDeclined = true
		writeRecord(record)
	}
}

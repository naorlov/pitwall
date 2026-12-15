package statesync

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestReadStatusReadsTheRemoteTheTimerAndTheSettingsFromFiles(t *testing.T) {
	stateDir, home := t.TempDir(), t.TempDir()
	if status := ReadStatus(stateDir, home); status.IsRepo || !status.SettingsShared {
		t.Fatalf("a state dir that isn't a repo: %+v", status)
	}
	os.MkdirAll(filepath.Join(stateDir, ".git"), 0o755)
	os.WriteFile(filepath.Join(stateDir, ".git", "config"), []byte(`[core]
	bare = false
[remote "origin"]
	url = git@example.com:someone/pitwall-state.git
	fetch = +refs/heads/*:refs/remotes/origin/*
[pitwall]
	syncSettings = false
`), 0o644)
	failed := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	recordLastSync(stateDir, os.ErrDeadlineExceeded, failed)
	status := ReadStatus(stateDir, home)
	if !status.IsRepo || status.Remote != "git@example.com:someone/pitwall-state.git" || status.SettingsShared || status.TimerOn {
		t.Fatalf("status %+v", status)
	}
	if !status.Last.FailedAt.Equal(failed) || status.Last.Error == "" {
		t.Fatalf("last sync %+v", status.Last)
	}
	for path := range TimerFiles(runtime.GOOS, home, "", nil) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, nil, 0o644)
	}
	if !ReadStatus(stateDir, home).TimerOn {
		t.Fatal("the timer's files are there, but the timer reads as off")
	}
}

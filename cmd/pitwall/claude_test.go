package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"pitwall/internal/ui"
)

func TestPiIsStartedOnANewSessionResumedInItsDirectoryAndForkedIntoAnother(t *testing.T) {
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	sessions := filepath.Join(os.Getenv("PI_CODING_AGENT_DIR"), "sessions", "--work-app--")
	os.MkdirAll(sessions, 0o755)
	file := filepath.Join(sessions, "2026-12-15T10-00-00-000Z_zz-test-pi.jsonl")
	os.WriteFile(file, []byte(`{"type":"session","id":"zz-test-pi","cwd":"/work/app"}`+"\n"), 0o644)

	id, args, _ := piArgs("/work/app", "")
	if i := slices.Index(args, "--session-id"); i < 0 || args[i+1] != id {
		t.Errorf("a new session is started with %v, as %s", args, id)
	}
	for _, c := range []struct {
		dir, resume string
		want        []string
	}{
		{"/work/app", ui.ResumeLastSession, []string{"--session", file}},
		{"/work/app", "zz-test-pi", []string{"--session", file}},
		{"/work/lib", "zz-test-pi", []string{"--fork", file, "--session-id", "zz-test-pi"}},
	} {
		id, args, err := piArgs(c.dir, c.resume)
		if err != nil || id != "zz-test-pi" || !slices.Equal(args[:len(c.want)], c.want) {
			t.Errorf("piArgs(%s, %s) = %s, %v, %v; want %v", c.dir, c.resume, id, args, err, c.want)
		}
	}
	if _, _, err := piArgs("/work/none", ui.ResumeLastSession); err == nil {
		t.Error("a directory without pi sessions has one to resume")
	}
}

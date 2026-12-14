package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pitwall/internal/plans"
	"pitwall/internal/state"
)

// stateDigest is every file under the state dir, its path, mode and contents.
func stateDigest(t *testing.T) string {
	t.Helper()
	var digest strings.Builder
	filepath.WalkDir(state.Dir(), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			t.Fatal(err)
		}
		info, _ := entry.Info()
		data, _ := os.ReadFile(path)
		fmt.Fprintf(&digest, "%s %v %x\n", path, info.Mode(), sha256.Sum256(data))
		return nil
	})
	return digest.String()
}

func TestScreenShowsThePaneAfterTheKeysAndLeavesTheStateDirAsItWas(t *testing.T) {
	statusFile, _ := sessionInRepo(t, "zz-test-screen")
	writeTestFile(t, filepath.Join(plans.PlansDir(statusFile), "cache.md"), "# Cache\n\nKeep it in memory.\n")
	before := stateDigest(t)
	code, printed := runPitwall(t, "", "screen", "--session", "zz-test-screen", "--size", "80x16", "--tab", "plan",
		"--keys", "ctrl+b,a request,enter,/agent,Enter")
	if code != 0 || !strings.Contains(printed, "Cache") || len(strings.Split(strings.TrimRight(printed, "\n"), "\n")) != 16 {
		t.Fatalf("pitwall screen exited %d:\n%s", code, printed)
	}
	if after := stateDigest(t); after != before {
		t.Errorf("the state dir changed:\n%s\nwas\n%s", after, before)
	}
	if inbox(statusFile) != "" {
		t.Errorf("a request was queued: %q", inbox(statusFile))
	}
}

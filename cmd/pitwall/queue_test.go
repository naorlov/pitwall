package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pitwall/internal/state"
)

func TestQueueTakesTheCommentOnStdinForTheLinesNamed(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	repo := t.TempDir()
	statusFile, err := state.CreateSessionFolder("zz-test-queue", repo, "# Goal\nTest\n")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--session", "zz-test-queue", "--old", "--range", "main..working-copy", "--line-text", "gone", filepath.Join(repo, "a.go") + ":3-4"}
	if code := queue(args, strings.NewReader("why?\nand this\n")); code != 0 {
		t.Fatalf("queue exited %d", code)
	}
	inbox, _ := os.ReadFile(state.SessionFile(statusFile, "inbox"))
	if want := "@file a.go:3 (old)-4 (old) (main..working-copy) (\"gone\") why?\n  and this\n"; string(inbox) != want {
		t.Fatalf("the inbox holds %q, not %q", inbox, want)
	}
	if code := queue([]string{"--session", "zz-test-queue", "a.go"}, strings.NewReader("why?")); code != 2 {
		t.Fatalf("lines not named: queue exited %d", code)
	}
	if code := queue([]string{"--session", "zz-test-none", "a.go:1"}, strings.NewReader("why?")); code != 1 {
		t.Fatalf("no such session: queue exited %d", code)
	}
}

func TestLinesAreNamedAsFileColonLineOrARange(t *testing.T) {
	for _, c := range []struct {
		lines       string
		first, last int
		ok          bool
	}{
		{"/a/b.go:3", 3, 3, true},
		{"/a/b.go:3-5", 3, 5, true},
		{"/a/b:c.go:2", 2, 2, true},
		{"/a/b.go", 0, 0, false},
		{"/a/b.go:0", 0, 0, false},
		{"/a/b.go:5-3", 0, 0, false},
		{":3", 0, 0, false},
	} {
		comment, err := lineComment(c.lines)
		if (err == nil) != c.ok || c.ok && (comment.First != c.first || comment.Last != c.last) {
			t.Errorf("%s: got %+v, %v", c.lines, comment, err)
		}
	}
}

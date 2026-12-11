package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pitwall/internal/state"
)

func TestACommentQueuedFromAnEditorShowsUnderItsLineInTheChangesTab(t *testing.T) {
	p := paneWithChanges(t)
	repo := filepath.Join(p.scratchDir, "repo")
	p.Write(state.SessionFile(p.StatusFile(), state.StartDirFile), repo+"\n")
	if err := QueueComment(p.session, LineComment{File: filepath.Join(repo, "parser.py"), First: 3, Last: 3, Comment: "why three?"}); err != nil {
		t.Fatal(err)
	}
	p.inboxIs(`@file parser.py:3 ("three") why three?` + "\n")
	checkCommentUnder(t, strings.Split(p.WaitFor(contains("▶ why three?")), "\n"), "▶ why three?", "+three")
}

func TestACommentFromAnEditorNamesItsLinesAsTheChangesTabDoes(t *testing.T) {
	home, _ := os.UserHomeDir()
	repo := filepath.Join(home, "repo")
	long := strings.Repeat("x", 90)
	for _, c := range []struct {
		comment LineComment
		want    string
	}{
		{LineComment{File: repo + "/a.go", First: 2, Last: 2, FirstLineText: `	say("hi")  `}, `@file a.go:2 ("say('hi')") ok`},
		{LineComment{File: repo + "/a.go", First: 2, Last: 4, FirstLineText: "first"}, `@file a.go:2-4 ("first") ok`},
		{LineComment{File: repo + "/a.go", First: 7, Last: 7, Old: true, FirstLineText: "gone"}, `@file a.go:7 (old) ("gone") ok`},
		{LineComment{File: repo + "/a.go", First: 7, Last: 8, Old: true, RangeName: "main..feature", FirstLineText: "gone"}, `@file a.go:7 (old)-8 (old) (main..feature) ("gone") ok`},
		{LineComment{File: repo + "/a.go", First: 1, Last: 1, RangeName: "main..working-copy", FirstLineText: long}, `@file a.go:1 (main..working-copy) ("` + long[:80] + `") ok`},
		{LineComment{File: home + "/other/b.go", First: 1, Last: 1, FirstLineText: "b"}, `@file ~/other/b.go:1 ("b") ok`},
	} {
		c.comment.Comment = "ok"
		if got := fileCommentRequest(repo, c.comment); got != c.want {
			t.Errorf("got %s, want %s", got, c.want)
		}
	}
}

func TestACommentFromAnEditorQuotesTheLineOnDiskWhenNotGivenIt(t *testing.T) {
	dir := resolvedTempDir(t)
	os.WriteFile(filepath.Join(dir, "a.py"), []byte("one\ntwo\n"), 0o644)
	if got := fileCommentRequest(dir, LineComment{File: filepath.Join(dir, "a.py"), First: 2, Last: 2, Comment: "ok"}); got != `@file a.py:2 ("two") ok` {
		t.Fatalf("got %s", got)
	}
}

func TestAQueuedCommentNeedsASessionThatExistsAndSomeText(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	file := filepath.Join(p.scratchDir, "a.py")
	if err := QueueComment("zz-test-no-such-session", LineComment{File: file, First: 1, Last: 1, Comment: "ok"}); err == nil || !strings.Contains(err.Error(), "no session zz-test-no-such-session") {
		t.Fatalf("a comment for no session gave %v", err)
	}
	if err := QueueComment(p.session, LineComment{File: file, First: 1, Last: 1, Comment: " \n"}); err == nil {
		t.Fatal("an empty comment was queued")
	}
	if _, err := os.Stat(p.SessionFile(".inbox")); err == nil {
		t.Fatal("a refused comment reached the inbox")
	}
}

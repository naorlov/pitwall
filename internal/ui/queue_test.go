package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pitwall/internal/artifacts"
	"pitwall/internal/rounds"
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
	if err := QueueComment("", LineComment{File: file, First: 1, Last: 1, Comment: "ok"}); err == nil || err.Error() != "no session given" {
		t.Fatalf("a comment on a file for no session gave %v", err)
	}
	if _, err := os.Stat(p.SessionFile(".inbox")); err == nil {
		t.Fatal("a refused comment reached the inbox")
	}
}

func TestACommentQueuedFromAnEditorOnAPlanJoinsItsRoundsAsOneTypedInThePane(t *testing.T) {
	p := paneWithPlan(t)
	if err := QueueComment(p.session, LineComment{File: p.SessionFile(".plan"), First: 4, Last: 4, Comment: "why apart?"}); err != nil {
		t.Fatal(err)
	}
	checkCommentUnder(t, strings.Split(p.WaitFor(contains("▶ why apart?")), "\n"), "▶ why apart?", "Keep the plan apart from the status.")
	p.inboxIs(`@plan-comment plan 1: @4 ("Keep the plan apart from the status.") why apart?` + "\n")
}

func TestACommentOnAPlansLinesNamesTheItemsThePaneWouldSelect(t *testing.T) {
	statusFile := filepath.Join(resolvedTempDir(t), "status.md")
	os.WriteFile(statusFile, []byte("# Goal\nTest\n\n# Waiting on you\n- Pick one\n  - red\n"), 0o644)
	plan := testPlan + "\nA first sentence here. And a second one.\n"
	for _, c := range []struct {
		first, last int
		want        string
	}{
		{4, 4, `@6 ("Keep the plan apart from the status.") ok`},
		{5, 7, `@7-8 ("## Open questions") ok`},
		{10, 10, `@10 ("A first sentence here. …") ok`},
		{2, 2, ""},
	} {
		sent, _, ok := documentCommentRequest(statusFile, plan, LineComment{First: c.first, Last: c.last, Comment: "ok"})
		if sent != c.want || ok != (c.want != "") {
			t.Errorf("lines %d-%d: got %q %v, want %q", c.first, c.last, sent, ok, c.want)
		}
	}
}

func TestAnEditorCommentOnAnEndedSessionsArtifactTakesItOverAndRequeuesTheAnsweringComment(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	file := p.artifactFile("merge")
	p.Write(file, testArtifact)
	p.Write(artifacts.OwnerFile(file), "zz-test-ended\n")
	before := "before"
	asked := rounds.Rounds{Rounds: []rounds.Round{{Number: 1, Comment: `@3 ("- [ ] ai-01 on main") first?`, Line: "- [ ] ai-01 on main", PlanBefore: &before}}}
	asked.WriteRoundsFile(artifacts.RoundsFile(file))
	if err := QueueComment(p.session, LineComment{File: file, First: 3, Last: 3, Comment: "merged?"}); err != nil {
		t.Fatal(err)
	}
	if owner := state.Owner(artifacts.OwnerFile(file)); owner != p.session {
		t.Fatalf("the artifact's owner is %q", owner)
	}
	p.Open()
	p.Text()
	p.inboxIs(`@artifact-comment merge 1: @3 ("- [ ] ai-01 on main") first?` + "\n")
	if kept := rounds.ReadRoundsFile(artifacts.RoundsFile(file)).Rounds; len(kept) != 2 || !kept[1].Waiting() || kept[1].Comment != `@3 ("- [ ] ai-01 on main") merged?` {
		t.Fatalf("the rounds kept: %+v", kept)
	}
}

func TestACommentFromAnEditorOnAnArtifactWhoseSessionRunsGoesToItWithNoSessionGiven(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.Write(filepath.Join(p.home, ".claude", "sessions", fmt.Sprintf("%d.json", os.Getpid())), `{"sessionId":"writer"}`)
	p.WriteSteps(2, "")
	p.Write(p.statusFileOf("writer"), "# Goal\nWrite the merge plan\n")
	file := p.artifactFile("merge")
	p.Write(file, testArtifact)
	p.Write(artifacts.OwnerFile(file), "writer\n")
	if err := QueueComment("", LineComment{File: file, First: 3, Last: 3, Comment: "merged?"}); err != nil {
		t.Fatal(err)
	}
	if kept := rounds.ReadRoundsFile(artifacts.RoundsFile(file)).Rounds; len(kept) != 1 || kept[0].Comment != `@3 ("- [ ] ai-01 on main") merged?` {
		t.Fatalf("the rounds kept: %+v", kept)
	}
	if owner := state.Owner(artifacts.OwnerFile(file)); owner != "writer" {
		t.Fatalf("the artifact's owner is %q", owner)
	}
}

func TestADecidedPlanIsCommentedOnAsAFile(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	decided := filepath.Join(filepath.Dir(p.SessionFile(".plans/x.md")), "1-x.approved.md")
	p.Write(decided, "# X\n\nDone.\n")
	if err := QueueComment(p.session, LineComment{File: decided, First: 3, Last: 3, Comment: "ok"}); err != nil {
		t.Fatal(err)
	}
	if inbox := p.Read(p.SessionFile(".inbox")); !strings.HasPrefix(inbox, "@file ~/") || !strings.HasSuffix(inbox, `1-x.approved.md:3 ("Done.") ok`+"\n") {
		t.Fatalf("the inbox holds %q", inbox)
	}
}

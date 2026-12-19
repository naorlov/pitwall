package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pitwall/internal/artifacts"
	"pitwall/internal/state"
)

// commentOnAnArtifactOf comments on the first line of the artifact merge, which owner wrote, in the
// pane of another session of its project.
func (p *testPane) commentOnAnArtifactOf(owner string) {
	p.WriteSteps(2, "")
	p.Write(p.artifactFile("merge"), testArtifact)
	p.Write(artifacts.OwnerFile(p.artifactFile("merge")), owner+"\n")
	p.Open()
	p.WaitFor(contains("Artifacts"))
	p.Type("/artifacts")
	p.Press("Enter")
	p.WaitFor(contains("ai-02 on ai-01"))
	for !strings.Contains(p.SelectedRow(), "ai-01 on main") {
		p.Press("Down")
	}
	p.Type("merged?")
	p.Press("Enter")
	p.Text()
}

func TestACommentOnAnArtifactWhoseSessionStillRunsReachesThatSessionsAgent(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.Write(filepath.Join(p.home, ".claude", "sessions", fmt.Sprintf("%d.json", os.Getpid())), `{"sessionId":"writer"}`)
	p.Write(p.statusFileOf("writer"), "# Goal\nWrite the merge plan\n")
	p.commentOnAnArtifactOf("writer")
	if exists(p.SessionFile(".inbox")) {
		t.Fatalf("the comment went to the session it was typed in: %q", p.Read(p.SessionFile(".inbox")))
	}
	want := `@artifact-comment merge 1: @3 ("- [ ] ai-01 on main") merged?` + "\n"
	if inbox := p.Read(state.SessionFile(p.statusFileOf("writer"), "inbox")); inbox != want {
		t.Fatalf("the writer's inbox holds %q", inbox)
	}
}

func TestACommentOnAnArtifactWhoseSessionEndedIsTakenOverByTheSessionItIsTypedIn(t *testing.T) {
	p := newParallelTestPane(t)
	p.commentOnAnArtifactOf("ended")
	p.inboxIs(`@artifact-comment merge 1: @3 ("- [ ] ai-01 on main") merged?` + "\n")
	if owner := state.Owner(artifacts.OwnerFile(p.artifactFile("merge"))); owner != p.session {
		t.Fatalf("the artifact's owner is %q", owner)
	}
}

func TestTheProjectsDecidedPlansFromEverySessionAreListedTheSessionsOwnFirst(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.Write(filepath.Join(p.home, ".claude", "sessions", fmt.Sprintf("%d.json", os.Getpid())), `{"sessionId":"other"}`)
	p.WriteSteps(2, "")
	plansDir := filepath.Dir(p.SessionFile(".plans/x.md"))
	p.Write(filepath.Join(plansDir, "1-mine.approved.md"), "# Mine\n")
	p.Write(filepath.Join(plansDir, "1-mine.approved.owner"), p.session+"\n")
	p.Write(filepath.Join(plansDir, "2-theirs.approved.md"), "# Theirs\n")
	p.Write(filepath.Join(plansDir, "2-theirs.approved.owner"), "other\n")
	p.Write(filepath.Join(plansDir, "under-review.md"), "# Under their review\n")
	p.Write(filepath.Join(plansDir, "under-review.owner"), "other\n")
	p.Write(filepath.Join(plansDir, "orphaned.md"), "# Its session ended\n")
	p.Write(filepath.Join(plansDir, "orphaned.owner"), "ended\n")
	p.Open()
	p.Type("/plan")
	p.Press("Enter")
	p.Press("C-b")
	text := p.WaitFor(contains("✓ Mine", "✓ Theirs", "Its session ended"))
	if strings.Index(text, "✓ Mine") > strings.Index(text, "✓ Theirs") || strings.Contains(text, "Under their review") {
		t.Fatalf("the session's own decided plan isn't first, or a running session's plan under review is listed:\n%s", text)
	}
}

func TestCtrlXArchivesTheDecidedPlanPickedAndBringsItBack(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	plansDir := filepath.Dir(p.SessionFile(".plans/x.md"))
	p.Write(filepath.Join(plansDir, "1-cache.approved.md"), "# Cache\n")
	p.Write(filepath.Join(plansDir, "ui.md"), "# UI\n")
	p.Open()
	p.Type("/plan")
	p.Press("Enter")
	p.Press("C-b")
	p.WaitFor(contains("✓ Cache"))
	p.Press("C-x")
	if text := p.WaitFor(contains("only a decided plan can be archived")); !exists(filepath.Join(plansDir, "ui.md")) {
		t.Fatalf("the plan under review was archived:\n%s", text)
	}
	for !strings.Contains(p.SelectedRow(), "Cache") {
		p.Press("Down")
	}
	p.Press("C-x")
	archived := filepath.Join(plansDir, "archive", "1-cache.approved.md")
	p.WaitFor(func(string) bool { return exists(archived) })
	if text := p.WaitFor(contains("Archived: 1")); !strings.Contains(text, "✓ Cache") {
		t.Fatalf("the archived plan isn't listed under Archived, picked:\n%s", text)
	}
	p.Press("C-x")
	p.WaitFor(func(string) bool { return exists(filepath.Join(plansDir, "1-cache.approved.md")) && !exists(archived) })
}

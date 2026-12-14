package ui

import (
	"strings"
	"testing"

	"pitwall/internal/changes"
)

func TestARequestTypedWithThePlanListFocusedIsAboutThePlanPicked(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("C-b")
	p.Type("why this plan?")
	if !strings.Contains(p.Text(), "Comment on plan") {
		t.Fatalf("the box doesn't say what the comment is on:\n%s", p.Text())
	}
	p.Press("Enter")
	p.inboxIs("@plan plan why this plan?\n")
}

func TestARequestTypedWithTheArtifactListFocusedIsAboutTheArtifactPicked(t *testing.T) {
	p := paneWithArtifact(t)
	p.Press("C-b")
	p.Type("is it done?")
	p.Press("Enter")
	p.inboxIs("@artifact merge is it done?\n")
}

func TestARequestTypedOnAnEmptyArtifactIsAboutTheArtifact(t *testing.T) {
	p := paneWithArtifact(t)
	p.Write(p.artifactFile("merge"), "")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "ai-01 on main") })
	p.Type("fill it in")
	if !strings.Contains(p.Text(), "Comment on merge") {
		t.Fatalf("the box doesn't say what the comment is on:\n%s", p.Text())
	}
	p.Press("Enter")
	p.inboxIs("@artifact merge fill it in\n")
}

func TestARequestTypedOnANonEmptyArtifactWithNoLineSelectedNamesNoArtifact(t *testing.T) {
	p := paneWithArtifact(t)
	p.Press("C-r")
	p.Type("hello")
	p.Press("Enter")
	p.inboxIs("hello\n")
}

func TestARepoPickedInTheChangesFileListTakesARepoComment(t *testing.T) {
	p := paneWithChanges(t)
	p.Press("C-b")
	repo := p.model.frame.filesInScope[0].Root
	p.model.currentDirectory, p.model.currentFile = &changes.FileKey{Root: repo}, nil
	p.Type("what's here?")
	p.Press("Enter")
	p.inboxIs("@repo " + changes.TildePath(repo) + " what's here?\n")
}

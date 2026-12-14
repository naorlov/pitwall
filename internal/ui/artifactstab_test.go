package ui

import (
	"os"
	"strconv"
	"strings"
	"testing"

	"pitwall/internal/artifacts"
	"pitwall/internal/gdoc"
	"pitwall/internal/state"
)

const testArtifact = `# Merge the stack

- [ ] ai-01 on main
- [ ] ai-02 on ai-01
`

// paneWithArtifact is a pane that showed the status, then the Artifacts tab with the artifact merge.
func paneWithArtifact(t *testing.T) *testPane {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.Write(p.artifactFile("merge"), testArtifact)
	p.WaitFor(contains("Artifacts"))
	p.Type("/artifacts")
	p.Press("Enter")
	p.WaitFor(contains("ai-02 on ai-01"))
	return p
}

func (p *testPane) artifactFile(name string) string {
	return artifacts.Dir(p.StatusFile()) + "/" + name + ".md"
}

func TestTheArtifactsTabIsShownOnceTheSessionHasAnArtifact(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	if strings.Contains(p.Rows()[0], "Artifacts") {
		t.Fatalf("an Artifacts tab with no artifacts: %q", p.Rows()[0])
	}
	p.Write(p.artifactFile("merge"), testArtifact)
	p.WaitFor(contains("Artifacts"))
	p.Type("/artifacts")
	p.Press("Enter")
	text := p.WaitFor(contains("ai-01 on main"))
	if !strings.Contains(text, "Merge the stack") {
		t.Fatalf("the artifact isn't listed by its title:\n%s", text)
	}
}

func TestSpaceTicksTheBoxOfTheArtifactLineSelectedInItsFile(t *testing.T) {
	p := paneWithArtifact(t)
	for !strings.Contains(p.SelectedRow(), "ai-01 on main") {
		p.Press("Down")
	}
	p.Press(" ")
	if got := p.Read(p.artifactFile("merge")); !strings.Contains(got, "- [x] ai-01 on main") || !strings.Contains(got, "- [ ] ai-02 on ai-01") {
		t.Fatalf("Space didn't tick that line's box alone:\n%s", got)
	}
	p.Press(" ")
	if got := p.Read(p.artifactFile("merge")); got != testArtifact {
		t.Fatalf("Space again didn't untick it:\n%s", got)
	}
}

func TestSpaceOnSeveralLinesTicksEveryBoxAndUnticksThemOnceAllAreTicked(t *testing.T) {
	p := paneWithArtifact(t)
	p.Write(p.artifactFile("merge"), strings.Replace(testArtifact, "- [ ] ai-02", "- [x] ai-02", 1))
	p.WaitFor(contains("✓ ai-02"))
	for !strings.Contains(p.SelectedRow(), "Merge the stack") {
		p.Press("Up")
	}
	p.Press("S-Down", "S-Down", "S-Down", " ")
	ticked := strings.NewReplacer("[ ]", "[x]").Replace(testArtifact)
	if got := p.Read(p.artifactFile("merge")); got != ticked {
		t.Fatalf("Space didn't tick every box:\n%s", got)
	}
	p.WaitFor(contains("✓ ai-01"))
	p.Press(" ")
	if got := p.Read(p.artifactFile("merge")); got != testArtifact {
		t.Fatalf("Space again didn't untick them all:\n%s", got)
	}
}

func TestArtifactCommentsReachTheAgentOneAtATimeEachOnceTheLastIsMarkedAnswered(t *testing.T) {
	p := paneWithArtifact(t)
	for !strings.Contains(p.SelectedRow(), "ai-01 on main") {
		p.Press("Down")
	}
	p.Type("merged?")
	p.Press("Enter")
	p.Press("Down")
	p.Type("after ai-01")
	p.Press("Enter")
	p.inboxIs(`@artifact-comment merge 1: @3 ("- [ ] ai-01 on main") merged?` + "\n")

	state.TakeInbox(p.StatusFile())
	p.Write(p.artifactFile("merge"), strings.Replace(testArtifact, "- [ ] ai-01", "- [x] ai-01", 1))
	p.Text()
	p.agentTurnEnds()
	if exists(p.SessionFile(".inbox")) {
		t.Fatalf("the next comment is handed over before the last is marked answered: %q", p.Read(p.SessionFile(".inbox")))
	}
	p.Write(artifacts.AnsweredFile(p.artifactFile("merge")), "1\n")
	p.Text()
	p.agentTurnEnds()
	p.inboxIs(`@artifact-comment merge 2: @4 ("- [ ] ai-02 on ai-01") after ai-01` + "\n")
}

// changeArtifactWhileAway changes the artifact merge while the Status tab is shown, then shows it again.
func (p *testPane) changeArtifactWhileAway() string {
	p.Type("/status")
	p.Press("Enter")
	p.Text()
	p.Write(p.artifactFile("merge"), strings.Replace(testArtifact, "ai-02 on ai-01", "ai-02 on ai-01, after review", 1))
	p.Type("/artifacts")
	p.Press("Enter")
	return p.WaitFor(contains("after review"))
}

func TestChangedArtifactLinesStayMarkedUntilAltYMarksThemReviewed(t *testing.T) {
	p := paneWithArtifact(t)
	text := p.changeArtifactWhileAway()
	if !strings.Contains(text, "1 line changed since you last reviewed") || !strings.Contains(text, "Alt+Y reviewed") {
		t.Fatalf("the changed line isn't counted, or Alt+Y isn't offered:\n%s", text)
	}
	p.Type("/status")
	p.Press("Enter")
	p.Text()
	p.Type("/artifacts")
	p.Press("Enter")
	if text := p.WaitFor(contains("after review")); !strings.Contains(text, "1 line changed since you last reviewed") {
		t.Fatalf("the mark went once the artifact was left:\n%s", text)
	}
	p.Press("M-y")
	if text := p.Text(); strings.Contains(text, "changed since you last reviewed") || strings.Contains(text, "Alt+Y reviewed") {
		t.Fatalf("still marked after Alt+Y:\n%s", text)
	}
}

func TestReviewAllMarksTheArtifactShownReviewed(t *testing.T) {
	p := paneWithArtifact(t)
	p.changeArtifactWhileAway()
	p.Type("/review-all")
	p.Press("Enter")
	if text := p.Text(); strings.Contains(text, "changed since you last reviewed") {
		t.Fatalf("still marked after /review-all:\n%s", text)
	}
}

func TestArtifactSeenFileFromAnEarlierPaneIsStillComparedWith(t *testing.T) {
	p := paneWithArtifact(t)
	p.Type("/status")
	p.Press("Enter")
	p.Text()
	file := p.artifactFile("merge")
	os.Remove(artifacts.ReviewedFile(file))
	p.Write(strings.TrimSuffix(artifacts.ReviewedFile(file), ".reviewed")+".seen", testArtifact)
	p.Write(file, strings.Replace(testArtifact, "ai-02 on ai-01", "ai-02 on ai-01, after review", 1))
	p.Type("/artifacts")
	p.Press("Enter")
	if text := p.WaitFor(contains("after review")); !strings.Contains(text, "1 line changed since you last reviewed") {
		t.Fatalf("the text kept in .seen isn't compared with:\n%s", text)
	}
}

func TestCtrlDStepsBackThroughTheVersionsOfAnArtifactThePaneSaw(t *testing.T) {
	p := paneWithArtifact(t)
	p.Write(p.artifactFile("merge"), strings.Replace(testArtifact, "ai-02 on ai-01", "ai-02 on main", 1))
	p.WaitFor(contains("ai-02 on main"))
	p.Press("C-d")
	text := p.WaitFor(contains("ai-02 on ai-01"))
	if !strings.Contains(text, "Version 1 of 2") {
		t.Fatalf("the version stepped back to isn't named:\n%s", text)
	}
	p.Press("C-d")
	p.WaitFor(contains("ai-02 on main"))
}

func TestCtrlXArchivesTheArtifactPickedAndBringsItBack(t *testing.T) {
	p := paneWithArtifact(t)
	p.Press("C-b")
	p.Press("C-x")
	if _, err := os.Stat(p.artifactFile("merge")); err == nil {
		t.Fatal("the artifact is still in the list's directory")
	}
	archived := artifacts.ArchiveDir(p.StatusFile()) + "/merge.md"
	if p.Read(archived) != testArtifact {
		t.Fatal("the artifact isn't in archive/")
	}
	if text := p.WaitFor(contains("Archived: 1")); !strings.Contains(text, "Merge the stack") {
		t.Fatalf("the archived artifact isn't listed under Archived:\n%s", text)
	}
	p.Press("C-x")
	if p.Read(p.artifactFile("merge")) != testArtifact || exists(archived) {
		t.Fatal("Ctrl+X again didn't bring it back")
	}
}

func TestCtrlYReviewsTheSelectedArtifactHunkAndMovesToTheNext(t *testing.T) {
	p := paneWithArtifact(t)
	p.Type("/status")
	p.Press("Enter")
	p.Text()
	changed := strings.NewReplacer(
		"- [ ] ai-01 on main\n", "- [x] ai-01 on main\n- [ ] ai-01b on ai-01\n",
		"- [ ] ai-02 on ai-01\n", "- [ ] ai-02 on ai-01\n- [ ] ai-03 on ai-02\n",
	).Replace(testArtifact)
	p.Write(p.artifactFile("merge"), changed)
	p.Type("/artifacts")
	p.Press("Enter")
	p.WaitFor(contains("3 lines changed since you last reviewed"))
	for !p.isSelected("ai-02 on ai-01") {
		p.Press("Down")
	}
	p.Press("C-y")
	if text := p.Text(); !strings.Contains(text, "3 lines changed") {
		t.Fatalf("Ctrl+Y on a line not changed marked something reviewed:\n%s", text)
	}
	for !p.isSelected("ai-01 on main") {
		p.Press("Up")
	}
	if text := p.Text(); !strings.Contains(text, "Ctrl+Y hunk reviewed") {
		t.Fatalf("the key hints don't offer Ctrl+Y on a changed line:\n%s", text)
	}
	p.Press("C-y")
	rows := strings.Split(p.WaitFor(contains("1 line changed since you last reviewed")), "\n")
	if row := rows[yOfRowWith(t, rows, "ai-01b on ai-01")]; strings.Contains(row, ChangedLineBar) {
		t.Fatalf("the hunk's added line is still marked: %q", row)
	}
	if reviewed, _ := artifacts.Reviewed(p.artifactFile("merge")); !strings.Contains(reviewed, "- [x] ai-01 on main") ||
		!strings.Contains(reviewed, "ai-01b on ai-01") || strings.Contains(reviewed, "ai-03") {
		t.Fatalf("the reviewed text doesn't take in just that hunk:\n%s", reviewed)
	}
	if !p.isSelected("ai-03 on ai-02") {
		t.Fatalf("the next hunk isn't selected:\n%s", p.Text())
	}
	p.Press("C-y")
	text := p.WaitFor(func(text string) bool { return !strings.Contains(text, "changed since you last reviewed") })
	if strings.Contains(text, ChangedLineBar) {
		t.Fatalf("with every hunk reviewed, marks stay:\n%s", text)
	}
}

func TestATickedItemStartsFoldedToItsFirstRowAndArrowsOpenAndFoldIt(t *testing.T) {
	p := paneWithArtifact(t)
	long := strings.Repeat("moved and checked again ", 12) + "the end of it"
	p.Write(p.artifactFile("merge"), "# Merge the stack\n\n- [x] ai-00 "+long+"\n  - the nested detail\n- [ ] ai-01 on main\n")
	text := p.WaitFor(contains("ai-01 on main"))
	if strings.Contains(text, "the end of it") || strings.Contains(text, "the nested detail") || !strings.Contains(text, "…") {
		t.Fatalf("the ticked item isn't folded to one row:\n%s", text)
	}
	for !strings.Contains(p.SelectedRow(), "ai-00") {
		p.Press("Down")
	}
	p.Press("Right")
	p.WaitFor(contains("the end of it", "the nested detail"))
	p.Press("Left")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "the nested detail") })
	p.Type("/open-ticked")
	p.Press("Enter")
	p.WaitFor(contains("the nested detail"))
	p.Type("/fold-ticked")
	p.Press("Enter")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "the nested detail") })
}

func TestAnArchivedGoogleDocKeepsItsMarkInTheList(t *testing.T) {
	p := paneWithArtifact(t)
	gdoc.WriteState(p.artifactFile("merge"), gdoc.DocState{ID: "doc1"})
	p.Press("C-b")
	p.Press("C-x")
	p.WaitFor(contains("Archived: 1"))
	p.Press("Down")
	p.Press("Right")
	text := p.WaitFor(contains("Merge the stack"))
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "Merge the stack") && !strings.Contains(line, "G ") {
			t.Errorf("the archived Doc lost its G: %q", line)
		}
	}
}

func TestShiftDownSelectsArtifactsInTheListAndCtrlXArchivesThemAll(t *testing.T) {
	p := paneWithArtifact(t)
	p.Write(p.artifactFile("runbook"), "# Runbook\n")
	p.WaitFor(contains("Runbook"))
	p.Press("C-b")
	for !strings.Contains(p.SelectedRow(), "Runbook") {
		p.Press("Up")
	}
	p.Press("S-Down")
	p.WaitFor(contains("Ctrl+X archive 2"))
	p.Press("Escape")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "Ctrl+X archive 2") })
	p.Press("Up")
	p.Press("S-Down")
	p.Press("C-x")
	p.WaitFor(func(string) bool { return !exists(p.artifactFile("merge")) && !exists(p.artifactFile("runbook")) })
	p.WaitFor(contains("Archived: 2"))
}

func TestCtrlXArchivesEveryTabOfAGoogleDocAndBringsThemAllBack(t *testing.T) {
	p := paneWithArtifact(t)
	tabs := []string{p.artifactFile("gdoc-notes--intro"), p.artifactFile("gdoc-notes--plans")}
	for i, tab := range tabs {
		gdoc.WriteState(tab, gdoc.DocState{ID: "doc1", Title: "Notes", TabID: "t" + strconv.Itoa(i), TabTitle: "Tab " + strconv.Itoa(i), TabIndex: i})
		p.Write(tab, "# Tab "+strconv.Itoa(i)+"\n")
	}
	p.WaitFor(contains("Notes"))
	p.Press("C-b")
	p.pressUntilPicked(t, "Down", "Notes")
	p.Press("C-x")
	archived := artifacts.ArchiveDir(p.StatusFile())
	p.WaitFor(func(string) bool { return exists(archived+"/gdoc-notes--intro.md") && exists(archived+"/gdoc-notes--plans.md") })
	if exists(tabs[0]) || exists(tabs[1]) {
		t.Fatal("a tab of the Doc stayed in the list's directory")
	}
	p.WaitFor(contains("Archived: 2"))
	p.pressUntilPicked(t, "Up", "Tab 1")
	p.Press("C-x")
	p.WaitFor(func(string) bool { return exists(tabs[0]) && exists(tabs[1]) })

	p.Press("Up")
	p.pressUntilPicked(t, "Up", "Notes")
	p.Press("Right")
	p.Press("Down")
	p.Press("C-x")
	p.WaitFor(func(string) bool { return !exists(tabs[0]) && !exists(tabs[1]) })
	p.WaitFor(contains("a Doc's tabs are archived together"))
}

// pressUntilPicked presses key until the row picked holds text, failing the test after twenty presses.
func (p *testPane) pressUntilPicked(t *testing.T, key, text string) {
	t.Helper()
	for range 20 {
		if strings.Contains(p.SelectedRow(), text) {
			return
		}
		p.Press(key)
	}
	t.Fatalf("no row with %q picked; picked %q, row %q:\n%s", text, p.model.currentPlanEntry(), p.SelectedRow(), p.Text())
}

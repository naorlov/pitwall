package ui

import (
	"path/filepath"
	"strings"
	"testing"

	"pitwall/internal/later"
	"pitwall/internal/rounds"
	"pitwall/internal/state"
)

// paneWithTwoPlans is a pane showing two plans under review, cache and input-box, the one listed
// last shown; and the Later list of its session's repo.
func paneWithTwoPlans(t *testing.T) (*testPane, string) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Write(p.SessionFile(".plans/cache.md"), testPlan)
	p.Write(p.SessionFile(".plans/input-box.md"), strings.Replace(testPlan, "# Plan", "# Input box", 1))
	laterDir := p.laterDirOfSessionIn(filepath.Join(p.scratchDir, "work"))
	p.Open()
	p.WaitFor(contains("Under review · Input box"))
	return p, laterDir
}

// showPlanAbove shows the plan listed above the one shown, Plan: from the list beside the plan if it
// shows, else from the list Ctrl+B shows.
func (p *testPane) showPlanAbove() {
	toList := "C-b"
	if strings.Contains(p.Text(), "+ New plan") {
		toList = "Escape"
	}
	p.Press(toList, "Up", "Enter")
	p.WaitFor(contains("Under review · Plan"))
}

func TestTwoPlansUnderReviewAreBothListedAndCommentsOnThemReachTheAgentOneAtATime(t *testing.T) {
	p, _ := paneWithTwoPlans(t)
	p.WaitFor(contains("2 plans under review · 1 unanswered question", "Plan ·2"))
	p.Press("C-b")
	p.WaitFor(contains("● Plan", "● Input box"))
	p.Press("Right")
	p.commentOn(2, "why apart?")
	p.showPlanAbove()
	p.commentOn(2, "drop it")
	p.inboxIs(`@plan-comment input-box 1: @4 ("Keep the plan apart from the status.") why apart?` + "\n")

	state.TakeInbox(p.StatusFile())
	p.Write(p.SessionFile(".plans/input-box.answered"), "1\n")
	p.agentTurnEnds()
	p.inboxIs(`@plan-comment cache 2: @4 ("Keep the plan apart from the status.") drop it` + "\n")
	if r := rounds.Read(p.SessionFile(".plans/cache.md")); len(r.Rounds) != 1 || r.Rounds[0].Number != 2 {
		t.Fatalf("the second plan's rounds: %+v", r.Rounds)
	}
}

func TestBuildingOnePlanLeavesTheOtherUnderReview(t *testing.T) {
	p, _ := paneWithTwoPlans(t)
	p.Type("/build")
	p.Press("Enter")
	p.WaitFor(func(string) bool { return exists(p.SessionFile(".plans/1-input-box.approved.md")) })
	if !strings.HasPrefix(p.Read(p.SessionFile(".inbox")), "The plan `input-box` is approved: implement it") {
		t.Fatalf("the inbox holds %q", p.Read(p.SessionFile(".inbox")))
	}
	if exists(p.SessionFile(".plans/input-box.md")) || !exists(p.SessionFile(".plans/cache.md")) {
		t.Fatal("the plan shown isn't the one built, or the other was moved too")
	}
	p.WaitFor(contains("Under review · Plan"))
}

func TestApproveStillBuildsThePlan(t *testing.T) {
	p := paneWithPlan(t)
	p.Type("/approve")
	p.Press("Enter")
	p.WaitFor(func(string) bool { return exists(p.SessionFile(".plan.1.approved")) })
}

func TestStashingOnePlanLeavesTheOtherUnderReview(t *testing.T) {
	p, laterDir := paneWithTwoPlans(t)
	p.Type("/stash")
	p.Press("Enter")
	p.WaitFor(func(string) bool { return len(ideaFiles(laterDir)) == 1 })
	idea := ideaFiles(laterDir)[0]
	if p.Read(filepath.Join(later.StashedPlanDir(idea), later.StashedPlanFile)) != strings.Replace(testPlan, "# Plan", "# Input box", 1) {
		t.Fatal("the plan shown isn't the one stashed")
	}
	if exists(p.SessionFile(".plans/input-box.md")) || !exists(p.SessionFile(".plans/cache.md")) {
		t.Fatal("the other plan was moved too")
	}
	p.inboxIs("The plan `input-box` is set aside for later: stop work on it and don't implement it. It is in the Later list, at " + idea + ".\n")
}

func TestAPlanFileFromAnOlderPaneIsListedAsPlanAndCommentedOnByName(t *testing.T) {
	p := newParallelTestPane(t)
	p.flat = true
	p.WriteSteps(2, "")
	p.Write(p.SessionFile(".plan"), testPlan)
	p.Write(p.SessionFile(".plans/input-box.md"), strings.Replace(testPlan, "# Plan", "# Input box", 1))
	p.Open()
	p.WaitFor(contains("Under review · Input box"))
	p.showPlanAbove()
	p.commentOn(2, "why apart?")
	p.inboxIs(`@plan-comment plan 1: @4 ("Keep the plan apart from the status.") why apart?` + "\n")
	p.Press("C-b", "Down", "Enter")
	p.WaitFor(contains("Under review · Input box"))
	p.commentOn(2, "drop it")
	state.TakeInbox(p.StatusFile())
	p.Write(p.SessionFile(".plan.answered"), "1\n")
	p.agentTurnEnds()
	p.inboxIs(`@plan-comment input-box 2: @4 ("Keep the plan apart from the status.") drop it` + "\n")
}

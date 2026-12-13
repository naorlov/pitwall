package ui

import (
	"slices"
	"strings"
	"testing"
	"time"

	"pitwall/internal/handover"
	"pitwall/internal/rounds"
	"pitwall/internal/state"
)

// commentOn selects the plan's line down from the one selected and comments on it.
func (p *testPane) commentOn(down int, comment string) {
	for range down {
		p.Press("Down")
	}
	p.Type(comment)
	p.Press("Enter")
}

// agentTurnEnds does the hand-over the Stop hook does at the end of the agent's turn.
func (p *testPane) agentTurnEnds() { handover.Comments(p.StatusFile(), time.Now()) }

func TestPlanCommentsReachTheAgentOneAtATimeEachOnceTheLastIsMarkedAnswered(t *testing.T) {
	p := paneWithPlan(t)
	p.commentOn(2, "why apart?")
	p.commentOn(2, "yes, all")
	p.inboxIs(`@plan-comment plan 1: @4 ("Keep the plan apart from the status.") why apart?` + "\n")
	checkCommentUnder(t, strings.Split(p.WaitFor(contains("▶ yes, all")), "\n"), "▶ yes, all", "Keep every approved plan?")
	p.Press("C-r")
	p.Type("about the whole thing")
	p.Press("Enter")
	p.inboxIs(`@plan-comment plan 1: @4 ("Keep the plan apart from the status.") why apart?` + "\nabout the whole thing\n")

	state.TakeInbox(p.StatusFile())
	answered := strings.Replace(testPlan, "apart from the status.", "apart from the status, which changes too often.", 1)
	p.Write(p.SessionFile(".plan"), answered)
	p.Text()
	p.agentTurnEnds()
	if exists(p.SessionFile(".inbox")) {
		t.Fatalf("the next comment is handed over before the last is marked answered: %q", p.Read(p.SessionFile(".inbox")))
	}
	p.Write(p.SessionFile(".plan.answered"), "1\n")
	p.Text()
	if exists(p.SessionFile(".inbox")) {
		t.Fatalf("the pane hands over the next comment itself: %q", p.Read(p.SessionFile(".inbox")))
	}
	p.agentTurnEnds()
	p.inboxIs(`@plan-comment plan 2: @6 ("- [ ] Keep every approved plan?") yes, all` + "\n")
	r := rounds.Read(p.SessionFile(".plan"))
	if len(r.Rounds) != 2 || *r.Rounds[0].PlanBefore != testPlan || *r.Rounds[0].PlanAfter != answered || *r.Rounds[1].PlanBefore != answered || r.Rounds[1].PlanAfter != nil {
		t.Fatalf("the rounds kept: %+v", r.Rounds)
	}
}

func TestApprovingHandsOverTheCommentsStillWaitingAndTakesTheRoundsWithThePlan(t *testing.T) {
	p := paneWithPlan(t)
	p.commentOn(2, "why apart?")
	p.commentOn(2, "yes, all")
	p.Press("C-a", "Enter")
	inbox := p.Read(p.SessionFile(".inbox"))
	if !strings.HasPrefix(inbox, `@plan-comment plan 1: @4 ("Keep the plan apart from the status.") why apart?`+"\n"+`@plan-comment plan 2: @6 ("- [ ] Keep every approved plan?") yes, all`+"\nThe plan `plan` is approved: ") {
		t.Fatalf("the inbox holds %q", inbox)
	}
	if exists(p.SessionFile(".plan.rounds.json")) || len(rounds.Read(p.SessionFile(".plan.1.approved")).Rounds) != 2 {
		t.Fatal("the rounds aren't moved to .plan.1.rounds.json with the plan")
	}
}

func TestComparingPlansGoesByTheLinesThePlanViewSelects(t *testing.T) {
	answered := strings.Replace(testPlan, "Keep the plan apart from the status.", "Keep the plan apart\nfrom the status file.", 1)
	got := comparePlans(testPlan, answered)
	if len(got.Changes) != 1 || got.Changes[0].Kind != rounds.Changed || got.Changes[0].New != "Keep the plan apart from the status file." {
		t.Fatalf("a paragraph rewrapped and changed is one line changed: %+v", got.Changes)
	}
}

// answeredPlan is testPlan as the agent changed it for a comment: a line reworded, one removed.
var answeredPlan = strings.Replace(strings.Replace(testPlan, "apart from the status.", "apart from the status file.", 1), "- [x] Name of the file\n", "", 1)

// paneWithAnAnsweredComment is a pane with a comment on the plan that the agent has answered by changing the plan.
func paneWithAnAnsweredComment(t *testing.T) *testPane {
	p := paneWithPlan(t)
	p.commentOn(2, "why apart?")
	state.TakeInbox(p.StatusFile())
	p.Write(p.SessionFile(".plan"), answeredPlan)
	p.Write(p.SessionFile(".plan.answered"), "1\n")
	return p
}

func TestAnAnswerShowsAtOnceWithWhatItChangedMarked(t *testing.T) {
	p := paneWithAnAnsweredComment(t)
	p.WaitFor(contains("Your 1 comment changed 2 lines", "status file."))
	p.Press("Up")
	rows := p.Rows()
	changed := yOfRowWith(t, rows, "status file.")
	if !strings.HasPrefix(rows[changed], "  "+ChangedLineBar) || p.AttrOf(changed, "file.")&Reverse == 0 || p.AttrOf(changed, "Keep")&Reverse != 0 {
		t.Fatalf("the changed line has no bar, or its changed word doesn't stand out: %q", rows[changed])
	}
	removed := yOfRowWith(t, rows, "Name of the file")
	if !strings.Contains(rows[removed-1], "Keep every approved plan?") || !strings.HasPrefix(rows[removed], "  "+ChangedLineBar) {
		t.Fatalf("the removed line isn't marked where it was:\n%s", strings.Join(rows, "\n"))
	}
	if attr := p.AttrOf(removed, "Name of the file"); attr&Strike == 0 || attr.Pair() != ContradictedColor {
		t.Fatalf("the removed line is drawn %v, not red and struck through", attr)
	}
	if unchanged := rows[yOfRowWith(t, rows, "Keep every approved plan?")]; strings.Contains(unchanged, ChangedLineBar) {
		t.Fatalf("an unchanged line is marked: %q", unchanged)
	}
	if strings.Contains(strings.Join(rows, "\n"), "Reading the version of") {
		t.Fatal("a version is pinned")
	}
}

func TestThePlanHoldsWhileYouTypeAndShowsTheLatestOnceTheLineIsSent(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("Down", "Down")
	p.Type("why apart")
	p.Write(p.SessionFile(".plan"), answeredPlan)
	text := p.WaitFor(contains("Changed while you typed: send or clear the line"))
	if strings.Contains(text, "status file.") || !strings.Contains(text, "Name of the file") {
		t.Fatalf("the plan changed while a comment was typed:\n%s", text)
	}
	p.Type("?")
	p.Press("Enter")
	p.WaitFor(contains("status file."))
	p.inboxIs(`@plan-comment plan 1: @4 ("Keep the plan apart from the status.") why apart?` + "\n")
	if r := rounds.Read(p.SessionFile(".plan")); r.Reviewed == nil || r.Reviewed.Text != testPlan {
		t.Fatalf("the comment isn't on the version read: %+v", r.Reviewed)
	}
	p.WaitFor(contains("Your 1 comment changed 2 lines"))
	if !p.isSelected("status file.") {
		t.Fatalf("the selection doesn't follow its line:\n%s", p.Text())
	}
}

func TestEmptyingTheLineShowsTheLatestVersion(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("Down", "Down")
	p.Type("wh")
	p.Write(p.SessionFile(".plan"), answeredPlan)
	p.WaitFor(contains("Changed while you typed: send or clear the line"))
	p.Press("BSpace", "BSpace")
	p.WaitFor(contains("status file."))
}

func TestCtrlShiftYMarksEveryChangedLineReviewed(t *testing.T) {
	p := paneWithAnAnsweredComment(t)
	p.WaitFor(contains("Your 1 comment changed 2 lines"))
	p.Press("C-S-y")
	text := p.WaitFor(func(text string) bool { return !strings.Contains(text, "Your 1 comment changed") })
	if strings.Contains(text, ChangedLineBar) || strings.Contains(text, "Name of the file") {
		t.Fatalf("lines are still marked:\n%s", text)
	}
	if r := rounds.Read(p.SessionFile(".plan")); r.Reviewed.Text != answeredPlan {
		t.Fatal("the reviewed version isn't the plan as it is")
	}
}

func TestCtrlDShowsWhatEachCommentChangedAndAgainThePlan(t *testing.T) {
	p := paneWithAnAnsweredComment(t)
	p.Press("C-d")
	p.WaitFor(contains("Your comments, newest first"))
	p.Press("C-d")
	p.WaitFor(contains("Your 1 comment changed 2 lines", "status file."))
	if !p.isSelected("status file.") {
		t.Fatalf("the first line changed isn't selected:\n%s", p.Text())
	}
}

func TestACommentOnARemovedLineGoesOutAsARequest(t *testing.T) {
	p := paneWithAnAnsweredComment(t)
	p.WaitFor(contains("Your 1 comment changed 2 lines"))
	p.Press("Down", "Down", "Down")
	if p.AttrOf(yOfRowWith(t, p.Rows(), "Name of the file"), "Name")&Reverse == 0 {
		t.Fatal("the removed line can't be selected")
	}
	p.Type("why drop it?")
	p.Press("Enter")
	p.Text()
	p.inboxIs(`@7 ("- [x] Name of the file") why drop it?` + "\n")
	if got := len(rounds.Read(p.SessionFile(".plan")).Rounds); got != 1 {
		t.Fatalf("a comment on a removed line is queued as a plan comment: %d rounds", got)
	}
}

func TestTheMarksStayThroughTheNextComment(t *testing.T) {
	p := paneWithAnAnsweredComment(t)
	p.WaitFor(contains("Your 1 comment changed 2 lines"))
	p.commentOn(0, "and the status?")
	p.Write(p.SessionFile(".plan"), strings.Replace(answeredPlan, "Keep every approved plan?", "Keep every approved plan, and the drafts?", 1))
	p.Write(p.SessionFile(".plan.answered"), "1\n2\n")
	text := p.WaitFor(contains("Your 2 comments changed 3 lines", "drafts"))
	rows := strings.Split(text, "\n")
	for _, line := range []string{"status file.", "drafts?"} {
		if row := rows[yOfRowWith(t, rows, line)]; !strings.Contains(row, ChangedLineBar) {
			t.Fatalf("%q isn't marked:\n%s", line, text)
		}
	}
}

func TestAVersionThatKeptLittleOfTheOneReadShowsAsANewPlan(t *testing.T) {
	p := paneWithPlan(t)
	p.commentOn(2, "start over")
	p.Write(p.SessionFile(".plan"), "# Another plan\n\nSomething else entirely.\n")
	if text := p.WaitFor(contains("Rewritten after your comment", "Something else entirely.")); strings.Contains(text, ChangedLineBar) || strings.Contains(text, "removed ›") {
		t.Fatalf("a rewrite is marked line by line:\n%s", text)
	}
}

func TestApprovingAnOlderVersionShowsTheLatestFirstAndEnterApprovesIt(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("C-a")
	p.Write(p.SessionFile(".plan"), answeredPlan)
	p.WaitFor(contains("Changed while you typed: send or clear the line"))
	p.Press("Enter")
	p.WaitFor(contains("status file."))
	if exists(p.SessionFile(".plan.1.approved")) {
		t.Fatal("the older version read is approved")
	}
	p.Press("Enter")
	p.WaitFor(contains("▶ The plan `plan` is approved"))
	if p.Read(p.SessionFile(".plan.1.approved")) != answeredPlan {
		t.Fatal("the latest version isn't the one approved")
	}
}

func TestTheRoundsViewShowsEachCommentUnderItsLineNewestFirstWithWhatItChanged(t *testing.T) {
	p := paneWithAnAnsweredComment(t)
	p.Resize(testWidth, 40)
	p.commentOn(0, "and this?")
	p.commentOn(2, "drop it")
	p.Type("/comments")
	p.Press("Enter")
	rows := strings.Split(p.WaitFor(contains("Comment 3 · waiting", "Comment 2 · Claude is on it", "Comment 1 · 2 lines changed")), "\n")
	order := []int{yOfRowWith(t, rows, "Comment 3"), yOfRowWith(t, rows, "Comment 2"), yOfRowWith(t, rows, "Comment 1")}
	if !slices.IsSorted(order) {
		t.Fatalf("the comments aren't newest first:\n%s", strings.Join(rows, "\n"))
	}
	first := order[2]
	want := []string{
		"Comment 1 · 2 lines changed",
		"Keep the plan apart from the status.",
		"▷ why apart?",
		"changed",
		"Keep the plan apart from the status.",
		"Keep the plan apart from the status file.",
		"removed",
		"✓ Name of the file",
	}
	for i, part := range want {
		if !strings.Contains(rows[first+i], part) {
			t.Fatalf("row %d of the first comment isn't %q:\n%s", i, part, strings.Join(rows[first:], "\n"))
		}
	}
	if p.AttrOf(first+4, "Keep")&Dim == 0 || p.AttrOf(first+5, "Keep")&Dim != 0 || p.AttrOf(first+5, "file.")&Reverse == 0 {
		t.Fatal("the old text isn't dim above the new, or the changed word doesn't stand out")
	}
	if attr := p.AttrOf(first+7, "Name of the file"); attr&Strike == 0 || attr&Dim == 0 {
		t.Fatal("a removed line isn't dim and struck through")
	}
	if !strings.Contains(rows[order[0]+2], "▶ drop it") {
		t.Fatalf("the comment waiting isn't under its line:\n%s", strings.Join(rows[order[0]:], "\n"))
	}
}

func TestARewriteFoldsThePlanBeforeItInTheRoundsViewAndRightOpensIt(t *testing.T) {
	// ← alone goes to the list of plans, as in a plan, and Shift+← folds.
	p := paneWithPlan(t)
	p.Resize(testWidth, 40)
	p.commentOn(2, "start over")
	state.TakeInbox(p.StatusFile())
	p.Write(p.SessionFile(".plan"), "# Another plan\n\nSomething else entirely.\n")
	p.Write(p.SessionFile(".plan.answered"), "1\n")
	p.Press("C-d")
	text := p.WaitFor(contains("Comment 1 · rewritten as a new plan", "The plan before comment 1"))
	if strings.Contains(text, "Decision") {
		t.Fatalf("the plan before is open:\n%s", text)
	}
	p.Press("Down", "Down", "Right")
	p.WaitFor(contains("Decision", "Keep every approved plan?"))
	p.Press("S-Left")
	if text := p.WaitFor(func(text string) bool { return !strings.Contains(text, "Decision") }); !strings.Contains(text, "The plan before comment 1") {
		t.Fatalf("Shift+← doesn't fold the plan before again:\n%s", text)
	}
}

func TestTheWordsACommentChangedAreDrawnOnGreenOnTheSelectedLineToo(t *testing.T) {
	p := paneWithAnAnsweredComment(t)
	p.Press("C-d", "C-d")
	p.WaitFor(contains("Your 1 comment changed 2 lines"))
	onGreen := func(attr Attr) bool { return attr.Pair() == AddedColor && attr&Reverse != 0 && attr&Bold != 0 }
	changed := yOfRowWith(t, p.Rows(), "status file.")
	if word, rest := p.AttrOf(changed, "file."), p.AttrOf(changed, "Keep"); !onGreen(word) || rest&Reverse == 0 || rest.Pair() != 0 {
		t.Fatalf("on the selected line, the changed word is drawn %v and the rest %v", word, rest)
	}
	p.Press("Up")
	changed = yOfRowWith(t, p.Rows(), "status file.")
	if word, rest := p.AttrOf(changed, "file."), p.AttrOf(changed, "Keep"); !onGreen(word) || rest&Reverse != 0 || rest.Pair() != 0 {
		t.Fatalf("on a line not selected, the changed word is drawn %v and the rest %v", word, rest)
	}
}

func TestTheRoundsViewDrawsOldWordsOnRedAndNewOnGreen(t *testing.T) {
	p := paneWithPlan(t)
	p.Resize(testWidth, 40)
	p.commentOn(2, "why apart?")
	state.TakeInbox(p.StatusFile())
	p.Write(p.SessionFile(".plan"), strings.Replace(testPlan, "apart from the status.", "apart from the steps.", 1))
	p.Write(p.SessionFile(".plan.answered"), "1\n")
	p.Press("C-d")
	rows := strings.Split(p.WaitFor(contains("Comment 1 · 1 line changed")), "\n")
	label := yOfRowWith(t, rows, "  changed")
	old, new := label+1, label+2
	if attr := p.AttrOf(old, "status"); attr.Pair() != ContradictedColor || attr&Reverse == 0 || attr&Dim != 0 {
		t.Fatalf("the old word is drawn %v, not on red: %q", attr, rows[old])
	}
	if attr := p.AttrOf(old, "Keep"); attr&Dim == 0 || attr.Pair() != 0 {
		t.Fatalf("the rest of the old text is drawn %v, not dim", attr)
	}
	if attr := p.AttrOf(new, "steps"); attr.Pair() != AddedColor || attr&Reverse == 0 {
		t.Fatalf("the new word is drawn %v, not on green: %q", attr, rows[new])
	}
}

// paneWithChangesToReview is a pane showing the latest version of the plan, which the agent changed
// for a comment: a line changed, one added and one removed, each marked.
func paneWithChangesToReview(t *testing.T) *testPane {
	p := paneWithAnAnsweredComment(t)
	p.Write(p.SessionFile(".plan"), strings.Replace(answeredPlan, "- [ ] Keep every approved plan?\n", "- [ ] Keep every approved plan?\n- [ ] Keep the drafts too?\n", 1))
	p.Press("C-d", "C-d")
	p.WaitFor(contains("Your 1 comment changed 3 lines"))
	return p
}

// isSelected is whether the row with text on it is drawn selected.
func (p *testPane) isSelected(text string) bool {
	p.t.Helper()
	return p.AttrOf(yOfRowWith(p.t, p.Rows(), text), text)&Reverse != 0
}

func TestCtrlYReviewsTheSelectedLineAndMovesToTheNextMarkedOne(t *testing.T) {
	p := paneWithChangesToReview(t)
	p.Press("Up", "C-y")
	p.WaitFor(contains("Your 1 comment changed 3 lines"))
	p.Press("Down")
	if !strings.Contains(p.Text(), "Ctrl+Y reviewed") {
		t.Fatalf("the key hints don't offer Ctrl+Y on a marked line:\n%s", p.Text())
	}
	p.Press("C-y")
	rows := strings.Split(p.WaitFor(contains("Your 1 comment changed 2 lines")), "\n")
	if row := rows[yOfRowWith(t, rows, "status file.")]; strings.Contains(row, ChangedLineBar) {
		t.Fatalf("the line reviewed is still marked: %q", row)
	}
	if reviewed := rounds.Read(p.SessionFile(".plan")).Reviewed.Text; !strings.Contains(reviewed, "status file.") || !strings.Contains(reviewed, "Name of the file") {
		t.Fatalf("the reviewed version doesn't take just that line:\n%s", reviewed)
	}
	if !p.isSelected("Name of the file") {
		t.Fatalf("the next marked line, the one removed, isn't selected:\n%s", p.Text())
	}
	p.Press("C-y")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "Your 1 comment changed 1 line") && !strings.Contains(text, "Name of the file")
	})
	if !p.isSelected("drafts too?") {
		t.Fatalf("the line added isn't selected next:\n%s", p.Text())
	}
	p.Press("C-y")
	text := p.WaitFor(func(text string) bool { return !strings.Contains(text, "comment changed") })
	if strings.Contains(text, ChangedLineBar) || strings.Contains(text, "comment changed") {
		t.Fatalf("with every line reviewed, marks or the header stay:\n%s", text)
	}
}

func TestReviewAllInThePlanTabReviewsEveryMarkedLine(t *testing.T) {
	p := paneWithChangesToReview(t)
	p.Type("/review")
	if !strings.Contains(p.Text(), "Mark every changed line") {
		t.Fatalf("/review-all isn't offered:\n%s", p.Text())
	}
	p.Type("-all")
	p.Press("Enter")
	text := p.WaitFor(func(text string) bool { return !strings.Contains(text, "Name of the file") })
	if strings.Contains(text, ChangedLineBar) || strings.Contains(text, "comment changed") {
		t.Fatalf("/review-all leaves marks:\n%s", text)
	}
	if reviewed := rounds.Read(p.SessionFile(".plan")).Reviewed.Text; reviewed != p.Read(p.SessionFile(".plan")) {
		t.Fatalf("the reviewed version isn't the plan shown:\n%s", reviewed)
	}
	p.Type("/review")
	if text := p.Text(); strings.Contains(text, "/review-all") && strings.Contains(text, "Mark every") {
		t.Fatalf("/review-all is offered with nothing to review:\n%s", text)
	}
}

func TestEveryLineInTheRoundsViewCanBeSelectedAndCommentedOn(t *testing.T) {
	p := paneWithAnAnsweredComment(t)
	p.Resize(testWidth, 40)
	p.Press("C-d", "C-d")
	p.WaitFor(contains("Your 1 comment changed 2 lines"))
	p.Press("C-d")
	p.WaitFor(contains("Comment 1 · 2 lines changed"))
	p.Press("Down", "Down")
	p.Type("why was it?")
	p.Press("Enter")
	p.Text()
	p.inboxIs(`@4 ("Keep the plan apart from the status.") why was it?` + "\n")
	state.TakeInbox(p.StatusFile())

	p.Press("Down", "Down")
	if !p.isSelected("Name of the file") {
		t.Fatalf("a removed line in the rounds view can't be selected:\n%s", p.Text())
	}
	p.Press("Up")
	p.Type("good")
	p.Press("Enter")
	p.Text()
	r := rounds.Read(p.SessionFile(".plan"))
	if len(r.Rounds) != 2 || r.Rounds[1].Line != "Keep the plan apart from the status file." {
		t.Fatalf("a comment on a line the plan has isn't a plan comment: %+v", r.Rounds)
	}
	p.inboxIs(`@plan-comment plan 2: @5 ("Keep the plan apart from the status file.") good` + "\n")
}

func TestShiftLeftFoldsAChangedLinesWordsThenItsSection(t *testing.T) {
	p := paneWithChangesToReview(t)
	onGreen := func() bool { return p.AttrOf(yOfRowWith(t, p.Rows(), "status file."), "file.").Pair() == AddedColor }
	if !p.isSelected("status file.") || !onGreen() {
		t.Fatalf("the changed line isn't selected, its changed word on green:\n%s", p.Text())
	}
	p.Press("S-Left")
	p.WaitFor(func(string) bool { return !onGreen() })
	if row := p.Rows()[yOfRowWith(t, p.Rows(), "status file.")]; !strings.Contains(row, ChangedLineBar) {
		t.Fatalf("a folded change loses its bar: %q", row)
	}
	p.Press("S-Left")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "status file.") })
	p.Press("S-Right")
	p.WaitFor(contains("status file."))
	if onGreen() {
		t.Fatal("Shift+→ opens the change along with the section")
	}
	p.Press("Down", "S-Right")
	p.WaitFor(func(string) bool { return onGreen() })
}

func TestShiftLeftFoldsARunOfRemovedLinesIntoOne(t *testing.T) {
	p := paneWithChangesToReview(t)
	p.Press("Down", "Down", "Down")
	if !p.isSelected("Name of the file") {
		t.Fatalf("the removed line isn't selected:\n%s", p.Text())
	}
	p.Press("S-Left")
	rows := strings.Split(p.WaitFor(contains("‹ 1 line removed ›")), "\n")
	if strings.Contains(strings.Join(rows, "\n"), "Name of the file") || !p.isSelected("‹ 1 line removed ›") {
		t.Fatalf("the removed line isn't folded into one, selected:\n%s", strings.Join(rows, "\n"))
	}
	if row := rows[yOfRowWith(t, rows, "‹ 1 line removed ›")]; !strings.Contains(row, ChangedLineBar) {
		t.Fatalf("the folded run has no bar: %q", row)
	}
	p.Press("S-Right")
	p.WaitFor(contains("Name of the file"))
}

func TestCtrlOFoldsEveryChangeWithTheSectionsAndOpensThemAgain(t *testing.T) {
	p := paneWithChangesToReview(t)
	p.Press("C-o")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "status file.") })
	p.Press("S-Right")
	p.WaitFor(contains("status file."))
	if p.AttrOf(yOfRowWith(t, p.Rows(), "status file."), "file.").Pair() == AddedColor {
		t.Fatal("Ctrl+O leaves a change open")
	}
	p.Press("C-o")
	p.WaitFor(contains("Name of the file"))
	if p.AttrOf(yOfRowWith(t, p.Rows(), "status file."), "file.").Pair() != AddedColor {
		t.Fatal("Ctrl+O doesn't open the changes again")
	}
}

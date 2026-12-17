package ui

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const testPlan = `# Plan

## Decision
Keep the plan apart from the status.

## Open questions
- [ ] Keep every approved plan?
- [x] Name of the file
`

// paneWithPlan is a pane that showed the status and then the plan put up for review.
func paneWithPlan(t *testing.T) *testPane {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.Write(p.SessionFile(".plan"), testPlan)
	p.WaitFor(contains("Under review · Plan"))
	return p
}

// exists is whether a file is at path.
func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// tabDrawnSelected is whether the tab named is drawn selected, the focus on the tabs.
func (p *testPane) tabDrawnSelected(tab string) bool {
	row := p.Rows()[0]
	return strings.Contains(row, tab) && p.AttrOf(0, tab)&Reverse != 0
}

func TestAPlanForReviewReplacesTheStatusAndCountsItsOpenQuestions(t *testing.T) {
	text := paneWithPlan(t).Text()
	for _, shown := range []string{"Decision", "○ Keep every approved plan?", "✓ Name of the file", "Under review · Plan", "1 unanswered question · Ctrl+A"} {
		if !strings.Contains(text, shown) {
			t.Fatalf("no %q:\n%s", shown, text)
		}
	}
	if strings.Contains(text, "## Decision") || strings.Contains(text, "Step 1") {
		t.Fatalf("the plan's marks or the status are shown:\n%s", text)
	}
}

// checkCommentUnder checks that the row above the one holding comment holds line.
func checkCommentUnder(t *testing.T, rows []string, comment, line string) {
	t.Helper()
	y := yOfRowWith(t, rows, comment)
	// A comment being typed is in a box, whose top border is between it and its line.
	if strings.Contains(rows[y-1], "╭─ Comment on ") {
		y--
	}
	if above := rows[y-1]; !strings.Contains(above, line) {
		t.Fatalf("%q is under %q, not %q", comment, above, line)
	}
}

func TestACommentIsTypedUnderTheSelectedLineAndQueuedWithItsText(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("Down", "Down")
	p.Type("why apart?")
	checkCommentUnder(t, p.Rows(), "@ why apart?", "Keep the plan apart from the status.")
	p.Press("Enter")
	checkCommentUnder(t, strings.Split(p.WaitFor(contains("▶ why apart?")), "\n"), "▶ why apart?", "Keep the plan apart from the status.")
	p.inboxIs(`@plan-comment plan 1: @4 ("Keep the plan apart from the status.") why apart?` + "\n")
}

func TestTypingASlashListsTheCommands(t *testing.T) {
	p := paneWithPlan(t)
	p.Type("/")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "/build") && strings.Contains(text, "/status") && !strings.Contains(text, "/plan")
	})
	p.Type("stat")
	if text := p.WaitFor(func(text string) bool { return !strings.Contains(text, "/build") }); !strings.Contains(text, "❯ /status") {
		t.Fatalf("/status isn't picked:\n%s", text)
	}
	p.Press("Enter")
	p.WaitFor(contains("Step 1"))
}

func TestCtrlAAndEnterApproveThePlanAndCtrlTReopensIt(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("C-a")
	p.Type(" looks good")
	p.Press("Enter")
	p.WaitFor(contains("Step 1"))
	if exists(p.SessionFile(".plan")) || p.Read(p.SessionFile(".plan.1.approved")) != testPlan {
		t.Fatal("the plan isn't moved to .plan.1.approved")
	}
	if inbox := p.Read(p.SessionFile(".inbox")); !strings.HasPrefix(inbox, "The plan `plan` is approved: implement it, handing the work off as the instructions say, so you stay free for requests. It is now in ") || !strings.Contains(inbox, "looks good") {
		t.Fatalf("the inbox holds %q", inbox)
	}
	p.Press("C-t")
	p.WaitFor(contains("✓ Approved ·", "Decision"))
}

func TestSlashHelpAndSlashShortcutsOpenABoxThatAnyKeyCloses(t *testing.T) {
	p := paneWithThirtySteps(t)
	p.Type("/sh")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "❯ /shortcuts") && !strings.Contains(text, "/help")
	})
	p.Press("Enter")
	p.WaitFor(contains("Shortcuts", "Tab         next question"))
	p.Type("x")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "Shortcuts") })
	if line := p.InputLine(); line != "❯" {
		t.Fatalf("the key closing the box was typed: %q", line)
	}
	p.Type("/help")
	p.Press("Enter")
	p.WaitFor(contains("─ Help"))
	if exists(p.SessionFile(".inbox")) {
		t.Fatal("a command was sent as a request")
	}
}

func TestAtNumbersOfPlanLinesSelectThemAndTheCommentGoesUnderTheFirst(t *testing.T) {
	p := paneWithPlan(t)
	p.Type("@6 and @4 both")
	checkCommentUnder(t, p.Rows(), "│ @6 and @4 both", "Keep the plan apart from the status.")
	if highlighted := p.HighlightedRows(); len(highlighted) != 2 || !strings.Contains(highlighted[1], "Keep every approved plan?") {
		t.Fatalf("selected %q", highlighted)
	}
	p.Press("Enter")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "@ @6") })
	p.inboxIs(`@plan-comment plan 1: @6 ("- [ ] Keep every approved plan?") and @4 ("Keep the plan apart from the status.") both` + "\n")
}

func TestShiftArrowsSelectSeveralLinesAndACommentNamesThemFromTheFirst(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("Down", "Down", "S-Down", "S-Down", "S-Up", "S-Down")
	if highlighted := p.HighlightedRows(); len(highlighted) != 3 || !strings.Contains(highlighted[0], "Keep the plan apart") ||
		!strings.Contains(highlighted[2], "Keep every approved plan?") {
		t.Fatalf("selected %q", highlighted)
	}
	p.Type("all three")
	p.Press("Enter")
	checkCommentUnder(t, strings.Split(p.WaitFor(contains("▶ all three")), "\n"), "▶ all three", "Keep the plan apart from the status.")
	p.inboxIs(`@plan-comment plan 1: @4-6 ("Keep the plan apart from the status.") all three` + "\n")
}

func TestArrowsClickOrEscEndRangeSelection(t *testing.T) {
	p := paneWithPlan(t)
	selectsOne := func() {
		t.Helper()
		if highlighted := p.HighlightedRows(); len(highlighted) != 1 {
			t.Fatalf("selected %q", highlighted)
		}
	}
	p.Press("S-Down", "S-Down", "Down")
	selectsOne()
	p.Press("S-Down", "Escape")
	selectsOne()
	p.Press("S-Down")
	p.clickRow(yOfRowWith(t, p.Rows(), "Keep the plan apart"))
	selectsOne()
}

func TestShiftClickSelectsTheLinesFromTheSelectedOneToTheOneClicked(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("Down")
	p.ShiftClick(9, yOfRowWith(t, p.Rows(), "Keep every approved plan?"))
	if highlighted := p.HighlightedRows(); len(highlighted) != 4 || !strings.Contains(highlighted[0], "Decision") {
		t.Fatalf("selected %q", highlighted)
	}
}

func TestCtrlTWithoutAPlanOffersANewPlan(t *testing.T) {
	p := paneWithThirtySteps(t)
	p.Press("C-t")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "opens a new draft") && !strings.Contains(text, "No plan ·")
	})
	p.Type("/")
	p.WaitFor(contains("/status"))
}

func TestAClickTakesTheFocusOffTheTabsAndSelectsTheLineClicked(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("Up")
	p.WaitFor(func(string) bool { return p.tabDrawnSelected("Plan") })
	row := yOfRowWith(t, p.Rows(), "Keep the plan apart from the status.")
	p.clickRow(row)
	p.WaitFor(func(string) bool { return !p.tabDrawnSelected("Plan") })
	if !slices.Contains(p.highlightedYs(), row) {
		t.Fatalf("row %d isn't selected:\n%s", row, p.Text())
	}
}

func TestTheQuestionsShowOnlyInTheStatusTab(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "Which colour?")
	p.Open()
	p.Write(p.SessionFile(".plan"), strings.Replace(testPlan, "- [ ] Keep every approved plan?", "- [x] Keep every approved plan?", 1))
	if text := p.WaitFor(contains("Under review · Plan")); strings.Contains(text, "Which colour?") || strings.Contains(text, "unanswered") {
		t.Fatalf("the questions show beside the plan:\n%s", text)
	}
	p.Type("/status")
	p.Press("Enter")
	p.WaitFor(contains("Which colour?"))
}

func TestACommandTypedInAPlanGoesInTheInputLineAtTheBottom(t *testing.T) {
	p := paneWithPlan(t)
	p.Type("/he")
	p.WaitFor(contains("❯ /help"))
	x, y := p.Cursor()
	if row := slices.IndexFunc(p.Rows(), func(row string) bool { return strings.HasPrefix(row, "│ /he ") }); x != 5 || y != row {
		t.Fatalf("the cursor is at %d, %d, not after /he on row %d", x, y, row)
	}
}

func TestSlashRejectSavesThePlanAsRejectedAndShowsTheStatus(t *testing.T) {
	p := paneWithPlan(t)
	p.Type("/reject too big")
	p.Press("Enter")
	p.WaitFor(contains("Step 1"))
	if p.Read(p.SessionFile(".plan.1.rejected")) != testPlan {
		t.Fatal("the plan isn't kept as rejected")
	}
	if inbox := p.Read(p.SessionFile(".inbox")); !strings.HasPrefix(inbox, "The plan `plan` is rejected: don't implement it.") {
		t.Fatalf("the inbox holds %q", inbox)
	}
	p.Press("C-t")
	p.WaitFor(contains("✗ Rejected ·"))
}

func TestEachViewShowsOnlyItsOwnRequests(t *testing.T) {
	p := paneWithPlan(t)
	p.Write(p.SessionFile(".inbox"), `@3 ("Keep the plan apart from the status.") why apart?`+"\nunrelated request\n")
	if text := p.WaitFor(contains("why apart?")); strings.Contains(text, "unrelated request") {
		t.Fatalf("the status's request shows in the plan:\n%s", text)
	}
	p.Press("C-t", "C-t", "C-t")
	if text := p.WaitFor(contains("unrelated request")); strings.Contains(text, "why apart?") {
		t.Fatalf("the plan's comment shows in the status:\n%s", text)
	}
}

func TestASelectedHeadingKeepsTheBlankLineAfterIt(t *testing.T) {
	p := paneWithPlan(t)
	var rows []string
	for _, row := range p.Rows() {
		rows = append(rows, strings.TrimSpace(strings.TrimPrefix(row, "◀")))
	}
	if after := rows[slices.Index(rows, "● Under review · Plan")+1]; after != "" {
		t.Fatalf("the heading is followed by %q", after)
	}
}

func TestShiftLeftFoldsTheSelectedLinesSectionAndRightUnfoldsIt(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("Down", "Down")
	p.Press("S-Left")
	rows := strings.Split(p.WaitFor(func(text string) bool { return !strings.Contains(text, "Keep the plan apart") }), "\n")
	if decision := rows[yOfRowWith(t, rows, "Decision")]; !strings.HasSuffix(decision, "▶") {
		t.Fatalf("the folded section reads %q", decision)
	}
	p.Press("Right")
	p.WaitFor(contains("Keep the plan apart"))
}

func TestFoldAllAndOpenAllFoldAndOpenEveryPlanSection(t *testing.T) {
	p := paneWithPlan(t)
	p.Type("/fold-all")
	p.Press("Enter")
	p.WaitFor(func(text string) bool {
		return !strings.Contains(text, "Keep the plan apart") && !strings.Contains(text, "Keep every approved plan?")
	})
	p.Type("/open-all")
	p.Press("Enter")
	p.WaitFor(contains("Keep the plan apart", "Keep every approved plan?"))
}

func TestThePlansFooterShowsCtrlOFoldAllThenOpenAll(t *testing.T) {
	p := paneWithPlan(t)
	p.Resize(120, testHeight)
	p.WaitFor(contains("Ctrl+O fold all · Alt+↑↓ section"))
	p.Press("C-o")
	p.WaitFor(contains("Ctrl+O open all · Alt+↑↓ section"))
}

func TestAPlanDrawsBoldAndCodeWithoutTheirMarks(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.Write(p.SessionFile(".plan"), "# Plan\n\n1. **Keep it** in `<id>.plan`, as `**` reads.\n")
	p.WaitFor(contains("1. Keep it in <id>.plan, as ** reads."))
}

func TestAltArrowsInAPlanGoFromSectionToSection(t *testing.T) {
	p := paneWithPlan(t)
	selected := func(want string) func(string) bool {
		return func(string) bool { return p.SelectedRow() == want }
	}
	p.Press("M-Down")
	p.WaitFor(selected("Decision"))
	p.Press("M-Down")
	p.WaitFor(selected("Open questions"))
	p.Press("M-Up")
	p.WaitFor(selected("Decision"))
}

func TestEscGoesBetweenTheListOfPlansBesideAPlanAndThePlan(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(2, "")
	t.Setenv("PITWALL_DIFF", "wide")
	p.Open()
	p.Write(p.SessionFile(".plan.1.approved"), "# Earlier plan\n\nDone before.\n")
	p.Write(p.SessionFile(".plan"), testPlan)
	rows := strings.Split(p.WaitFor(contains("Under review · Plan", "✓ Earlier plan")), "\n")
	if !slices.ContainsFunc(rows, func(row string) bool { return strings.Contains(row, "● Plan") && strings.Contains(row, "│") }) {
		t.Fatalf("the list of plans isn't beside the plan:\n%s", strings.Join(rows, "\n"))
	}
	p.Press("Escape", "Down")
	p.WaitFor(contains("Done before."))
	p.Press("Enter", "M-Up")
	p.WaitFor(func(string) bool { return strings.HasSuffix(p.SelectedRow(), "Earlier plan") })
	p.Press("Escape")
	p.WaitFor(contains("↑↓ plan"))
	p.Press("Escape")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "↑↓ plan") })
	p.Press("Escape", "Up", "Up", "Up")
	p.WaitFor(func(string) bool { return p.tabDrawnSelected("Plan") })
}

func TestLeftFoldsASectionOfThePlanBesideTheListOfPlans(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(2, "")
	t.Setenv("PITWALL_DIFF", "wide")
	p.Open()
	p.Write(p.SessionFile(".plan"), testPlan)
	p.WaitFor(contains("Keep the plan apart"))
	p.Press("Left")
	p.WaitFor(func(text string) bool {
		return !strings.Contains(text, "Keep the plan apart") && !strings.Contains(text, "↑↓ plan")
	})
	p.Press("Right")
	p.WaitFor(contains("Keep the plan apart"))
}

func TestCtrlBOrAClickOnTheArrowOnANarrowPaneShowsTheListOfPlansInPlaceOfThePlan(t *testing.T) {
	p := paneWithPlan(t)
	listShown := func(text string) bool {
		return strings.Contains(text, "● Plan") && !strings.Contains(text, "Keep the plan apart")
	}
	p.Resize(45, testHeight)
	p.WaitFor(contains("Keep the plan apart"))
	p.Press("C-b")
	p.WaitFor(listShown)
	p.Press("Enter")
	rows := strings.Split(p.WaitFor(contains("Keep the plan apart", "◀")), "\n")
	hint := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "◀") })
	p.Click(0, hint)
	p.WaitFor(listShown)
}

func TestCtrlBShowsTheListOfPlansWithTheFocusInItAndHidesIt(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("C-b")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "● Plan") && strings.Contains(text, "↑↓ plan") && !strings.Contains(text, "Keep the plan apart")
	})
	p.Press("C-b")
	p.WaitFor(contains("Keep the plan apart"))
}

func TestRightOrAClickOnAPlanInTheListOfPlansOpensIt(t *testing.T) {
	p := paneWithPlan(t)
	listShown := func(text string) bool {
		return strings.Contains(text, "● Plan") && !strings.Contains(text, "Keep the plan apart")
	}
	p.Resize(45, testHeight)
	p.WaitFor(contains("Keep the plan apart"))
	p.Press("C-b")
	p.WaitFor(listShown)
	p.Press("Right")
	p.WaitFor(contains("Keep the plan apart"))
	p.Press("C-b")
	rows := strings.Split(p.WaitFor(listShown), "\n")
	p.clickRow(yOfRowWith(t, rows, "● Plan"))
	p.WaitFor(contains("Keep the plan apart"))
}

func TestThePauseLineShowsAboveThePlanStatusLine(t *testing.T) {
	p := paneWithPlan(t)
	p.Type("/pause")
	p.Press("Enter")
	rows := strings.Split(p.WaitFor(contains("Pausing")), "\n")
	if !strings.Contains(rows[0], "Plan") || !strings.Contains(rows[1], "Ctrl+A to build") || !strings.Contains(rows[2], "Pausing") || !strings.HasPrefix(rows[3], "─") {
		t.Fatalf("the pause line isn't above the plan's status line:\n%s", strings.Join(rows, "\n"))
	}
}

func TestThePlanLineBeingCommentedOnStaysSelectedOnceTheRewrittenPlanShows(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("Down", "Down")
	p.Type("why apart?")
	p.Write(p.SessionFile(".plan"), strings.Replace(testPlan, "## Decision\n", "## Context\nA new paragraph above.\n\n## Decision\n", 1))
	text := p.WaitFor(contains("Changed while you typed: send or clear the line"))
	if strings.Contains(text, "A new paragraph above.") {
		t.Fatalf("the plan changed under the comment being typed:\n%s", text)
	}
	checkCommentUnder(t, strings.Split(text, "\n"), "@ why apart?", "Keep the plan apart from the status.")
	p.Press("Enter")
	p.WaitFor(contains("A new paragraph above."))
	if !p.isSelected("Keep the plan apart from the status.") {
		t.Fatalf("the selection doesn't stay on its line:\n%s", p.Text())
	}
}

func TestAPlanParagraphWrappedOverLinesShowsAsOneLine(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.Write(p.SessionFile(".plan"), "# Plan\n\nalpha\nbeta\n\n- one\n  two\n- three\n")
	if text := p.WaitFor(contains("Under review · Plan")); !strings.Contains(text, "alpha beta") || !strings.Contains(text, "one two") || !strings.Contains(text, "three") {
		t.Fatalf("the paragraphs aren't joined:\n%s", text)
	}
}

func TestANumberedPlanListShowsOneItemPerLine(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.Write(p.SessionFile(".plan"), "# Plan\n\n1. one\n2. two\n   more\n3. three\n")
	var lines []string
	for _, line := range strings.Split(p.WaitFor(contains("Under review · Plan")), "\n") {
		lines = append(lines, strings.TrimSpace(line))
	}
	for _, item := range []string{"1. one", "2. two more", "3. three"} {
		if !slices.Contains(lines, item) {
			t.Fatalf("no line %q:\n%s", item, strings.Join(lines, "\n"))
		}
	}
}

// showLongPlan opens p on a plan of lines numbered lines.
func showLongPlan(p *testPane, lines int) *testPane {
	p.WriteSteps(2, "")
	p.Open()
	var plan strings.Builder
	plan.WriteString("# Plan\n\n")
	for n := 1; n <= lines; n++ {
		fmt.Fprintf(&plan, "Line %d\n\n", n)
	}
	p.Write(p.SessionFile(".plan"), plan.String())
	p.WaitFor(contains("Under review · Plan"))
	return p
}

func TestWithCentredScrollingTheSelectedPlanLineStaysInTheMiddleUntilTheEnd(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	t.Setenv("PITWALL_SCROLL", "centre")
	showLongPlan(p, 40)
	selectedY := func() int {
		p.Rows()
		return p.highlightedYs()[0]
	}
	if selectedY() >= testHeight/3 {
		t.Fatalf("the first line is selected on row %d", selectedY())
	}
	p.Press(slices.Repeat([]string{"Down"}, 20)...)
	middle := selectedY()
	if middle < testHeight/3 || middle > testHeight*2/3 {
		t.Fatalf("the selection is on row %d, not in the middle", middle)
	}
	p.Press("Down")
	if selectedY() != middle {
		t.Fatalf("the selection moved from row %d to %d", middle, selectedY())
	}
	p.Press(slices.Repeat([]string{"Down"}, 40)...)
	if selectedY() <= middle {
		t.Fatalf("at the end the selection is still on row %d", selectedY())
	}
}

func TestPageDownMovesTheSelectionAPageAndTheArrowsGoOnFromThere(t *testing.T) {
	p := showLongPlan(newParallelTestPane(t), 60)
	selectedLine := func() int {
		fields := strings.Fields(p.HighlightedRows()[0])
		n, _ := strconv.Atoi(fields[len(fields)-1])
		return n
	}
	p.Press("NPage")
	paged := selectedLine()
	if paged <= 2 {
		t.Fatalf("PageDown selected line %d", paged)
	}
	p.Press("Down")
	if selectedLine() != paged+1 {
		t.Fatalf("Down selected line %d after %d", selectedLine(), paged)
	}
	p.Press("PPage")
	if selectedLine() >= paged {
		t.Fatalf("PageUp selected line %d", selectedLine())
	}
}

func TestEachDecidedPlanIsKeptAndTheListOfPlansOpensOne(t *testing.T) {
	p := paneWithPlan(t)
	plan := p.SessionFile(".plan")
	p.Type("/approve")
	p.Press("Enter")
	p.WaitFor(func(string) bool { return !exists(plan) })
	p.Write(plan, strings.Replace(testPlan, "# Plan", "# Second plan", 1))
	p.WaitFor(contains("Second plan"))
	p.Type("/reject")
	p.Press("Enter")
	p.WaitFor(func(string) bool { return !exists(plan) })
	if p.Read(p.SessionFile(".plan.1.approved")) != testPlan || !strings.Contains(p.Read(p.SessionFile(".plan.2.rejected")), "Second plan") {
		t.Fatal("the decided plans aren't both kept")
	}
	p.Press("C-t")
	p.WaitFor(contains("✗ Rejected ·", "Second plan"))
	p.Press("C-b")
	p.WaitFor(contains("✗ Second plan", "✓ Plan"))
	p.Press("Down")
	p.Press("Enter")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "✓ Approved ·") && !strings.Contains(text, "✗ Rejected ·")
	})
}

func TestCtrlTWalksTheTabsRoundAndAClickOnATabOpensIt(t *testing.T) {
	p := paneWithThirtySteps(t)
	tabs := p.Rows()[0]
	if fields := strings.Fields(tabs); !slices.Equal(fields, []string{"Status", "Plan", "Changes", "Later", "│"}) {
		t.Fatalf("the tabs are %q", fields)
	}
	p.Press("C-t")
	p.WaitFor(contains("opens a new draft"))
	p.Press("C-t")
	p.WaitFor(contains("Nothing changed since"))
	p.Press("C-t")
	p.WaitFor(contains("Nothing put off for later"))
	p.Press("C-t")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "Step 1") && !strings.Contains(text, "Nothing changed since")
	})
	p.Click(DisplayWidth(tabs[:strings.Index(tabs, "Changes")])+1, 0)
	p.WaitFor(contains("Nothing changed since"))
	p.Click(DisplayWidth(tabs[:strings.Index(tabs, "Plan")])+1, 0)
	p.WaitFor(contains("opens a new draft"))
}

func TestCtrlRSwitchesAPlanToInputModeWhereTypingSendsAPlainRequest(t *testing.T) {
	p := paneWithPlan(t)
	if len(p.HighlightedRows()) == 0 {
		t.Fatal("no line of the plan is selected")
	}
	p.Press("C-r")
	p.WaitFor(contains("Ctrl+R select"))
	if rows := p.HighlightedRows(); len(rows) > 0 {
		t.Fatalf("still selected: %q", rows)
	}
	p.Type("about the whole thing")
	p.Press("Enter")
	p.inboxIs("about the whole thing\n")
	p.Press("C-r")
	if len(p.HighlightedRows()) == 0 {
		t.Fatal("Ctrl+R didn't select a line again")
	}
}

func TestCtrlOFoldsEverySectionOfAPlanAndAgainOpensThem(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("C-o")
	text := p.WaitFor(func(text string) bool {
		return !strings.Contains(text, "Keep the plan apart") && strings.Contains(text, "Decision")
	})
	if strings.Contains(text, "Keep every approved plan?") {
		t.Fatalf("a section is still open:\n%s", text)
	}
	p.Press("C-o")
	p.WaitFor(contains("Keep the plan apart", "Keep every approved plan?"))
}

func TestEscClearsTheLineBeforeItLeavesTheTab(t *testing.T) {
	p := paneWithPlan(t)
	p.Type("half a comment")
	p.Press("Escape")
	if text := p.WaitFor(func(text string) bool { return !strings.Contains(text, "half a comment") }); !strings.Contains(text, "Under review · Plan") {
		t.Fatalf("Esc left the plan:\n%s", text)
	}
}

func TestUpTakesBackTheLastRequestClaudeHasNotReadToEditIt(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	lineIs := func(want string) func(string) bool {
		return func(string) bool { return p.InputLine() == want }
	}
	p.Type("first")
	p.Press("Enter")
	p.Type("@3 second")
	p.Press("Enter")
	p.WaitFor(contains("second"))
	p.inboxIs("first\n" + `@3 ("Step 1") second` + "\n")
	p.Press("Up")
	p.WaitFor(lineIs("❯ @3 second"))
	p.inboxIs("first\n")
	p.Type(", edited")
	p.Press("Enter")
	p.WaitFor(contains("edited"))
	p.inboxIs("first\n" + `@3 ("Step 1") second, edited` + "\n")
	p.Type("/edit")
	p.Press("Enter")
	p.WaitFor(lineIs("❯ @3 second, edited"))
}

func TestCtrlUpRecallsARequestWhileSelectingAndSlashHistoryPicksOne(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("C-r")
	p.Type("first request")
	p.Press("Enter")
	p.Type("second request")
	p.Press("Enter")
	p.Press("C-r")
	p.Press("C-Up")
	p.WaitFor(contains("│ @ second request"))
	p.Press(slices.Repeat([]string{"BSpace"}, len("second request"))...)
	p.Type("/history")
	p.Press("Enter")
	p.WaitFor(contains("Last requests", "2  first request"))
	p.Type("2")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "│ @ first request") && !strings.Contains(text, "Last requests")
	})
}

func TestTheCommandMenuFitsAPaneTooShortForAllItsCommands(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.Resize(testWidth, 10)
	p.Type("/")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "/new-plan") && !strings.Contains(text, "/shortcuts")
	})
	p.Press(slices.Repeat([]string{"Down"}, 40)...)
	p.WaitFor(contains("❯ /update            Update pitwall"))
}

func TestThePlanIsWrappedAgainWhenItsTextOrThePanesWidthChanges(t *testing.T) {
	p := paneWithPlan(t)
	p.Write(p.SessionFile(".plan"), strings.Replace(testPlan, "Keep the plan apart from the status.", "Keep the plan and the replies apart.", 1))
	p.WaitFor(contains("Keep the plan and the replies apart."))
	p.Resize(30, 40)
	text := p.WaitFor(contains("the replies apart."))
	if strings.Contains(text, "Keep the plan and the replies apart.") {
		t.Fatalf("the line isn't wrapped again at the narrower width:\n%s", text)
	}
}

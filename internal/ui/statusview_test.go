package ui

import (
	"pitwall/internal/state"

	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"pitwall/internal/status"
)

func paneWithThirtySteps(t *testing.T) *testPane {
	p := newParallelTestPane(t)
	p.WriteSteps(30, "")
	return p.Open()
}

// lastStep is the highest step on screen: rows pinned at the top don't move it.
func lastStep(p *testPane) int {
	highest := -1
	for _, row := range p.Rows() {
		if _, after, ok := strings.Cut(row, "Step "); ok {
			n, _ := strconv.Atoi(strings.Fields(after)[0])
			highest = max(highest, n)
		}
	}
	return highest
}

var footerAge = regexp.MustCompile(`updated \d+s ago`)
var stepTime = regexp.MustCompile(`(?m) \d+s$`)

// withoutTickingTimes is the screen less the footer's age and the current step's time in the margin, which
// tick on while a test acts.
func withoutTickingTimes(text string) string {
	return stepTime.ReplaceAllString(footerAge.ReplaceAllString(text, "updated"), "")
}

func TestScrollingShowsEveryRowOfALongWaitingOnYouOption(t *testing.T) {
	p := newParallelTestPane(t)
	var words []string
	for n := range 80 {
		words = append(words, fmt.Sprintf("word%d", n))
	}
	var steps strings.Builder
	for n := range 30 {
		fmt.Fprintf(&steps, "- [ ] Step %d\n", n)
	}
	p.Write(p.StatusFile(), "# Goal\nG\n\n# Waiting on you\n- Pick one:\n  - "+strings.Join(words, " ")+"\n  - second\n\n# Steps\n- [>] S\n"+steps.String())
	p.Open()
	for range 8 {
		var shown []int
		for _, word := range strings.Fields(p.Text()) {
			if n, err := strconv.Atoi(strings.TrimPrefix(word, "word")); err == nil && strings.HasPrefix(word, "word") {
				shown = append(shown, n)
			}
		}
		slices.Sort(shown)
		for i := range shown {
			if shown[i] != shown[0]+i {
				t.Fatalf("a row of the option is missing:\n%s", p.Text())
			}
		}
		p.Type(wheelDown)
	}
}

func TestPageKeysScrollHalfAScreen(t *testing.T) {
	p := paneWithThirtySteps(t)
	bottom := lastStep(p)
	p.Press("PageDown")
	if lastStep(p)-bottom < 4 {
		t.Fatalf("PageDown scrolled from step %d to %d", bottom, lastStep(p))
	}
	p.Press("PageUp")
	if lastStep(p) != bottom {
		t.Fatalf("PageUp scrolled back to step %d, not %d", lastStep(p), bottom)
	}
}

func TestScrollingStopsAtTheLastStep(t *testing.T) {
	p := paneWithThirtySteps(t)
	p.Type(strings.Repeat(wheelDown, 30))
	if lastStep(p) != 30 || strings.Contains(p.Text(), "↓") {
		t.Fatalf("scrolled past the last step:\n%s", p.Text())
	}
	p.Type(strings.Repeat(wheelUp, 30))
	if !strings.Contains(p.Rows()[2], "Test") {
		t.Fatalf("not back at the top:\n%s", p.Text())
	}
}

func TestScrollingAboveTheTopStaysAtTheTop(t *testing.T) {
	p := paneWithThirtySteps(t)
	before := p.Text()
	p.Type(strings.Repeat(wheelUp, 3))
	p.Press("PageUp")
	if withoutTickingTimes(p.Text()) != withoutTickingTimes(before) {
		t.Fatalf("the screen moved from\n%s\nto\n%s", before, p.Text())
	}
}

func TestWheelDoesNotRecallInputHistory(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(30, "")
	p.Write(p.SessionFile(".history"), "an earlier request\n")
	p.Open()
	p.Type(strings.Repeat(wheelUp, 3) + wheelDown)
	if line := p.InputLine(); line != "❯" {
		t.Fatalf("the wheel typed %q", line)
	}
	p.Press("Up")
	if line := p.InputLine(); line != "❯ an earlier request" {
		t.Fatalf("Up recalled %q", line)
	}
}

const finishedSubstepsStatus = "# Goal\nG\n\n# Steps\n- [x] A\n- [x] B\n- [>] C\n" +
	"  - [x] sub 1\n  - [x] sub 2\n  - [x] sub 3\n  - [x] sub 4\n  - [x] sub 5\n  - [ ] next\n"

func paneWithFinishedSubsteps(t *testing.T) *testPane {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), finishedSubstepsStatus)
	return p.Open()
}

// clickRow clicks column 10 of row y.
func (p *testPane) clickRow(y int) { p.Click(9, y) }

func TestARunOfFinishedSubstepsFoldsAllButItsLast(t *testing.T) {
	p := paneWithFinishedSubsteps(t)
	text := p.WaitFor(contains("✓ 4 done: sub 1 · sub 2 · sub 3 · sub 4"))
	if !strings.Contains(text, "✓ sub 5") || strings.Contains(text, "✓ sub 1") {
		t.Fatalf("not folded:\n%s", text)
	}
}

func TestAClickOnAFoldLineOpensItAndAClickOnItsStepFoldsIt(t *testing.T) {
	p := paneWithFinishedSubsteps(t)
	row := yOfRowWith(t, p.Rows(), "4 done")
	p.clickRow(row)
	text := p.WaitFor(contains("✓ sub 1", "✓ sub 2", "✓ sub 3", "✓ sub 4", "✓ sub 5"))
	if strings.Contains(text, "4 done") || !strings.Contains(text, "1 done: A") {
		t.Fatalf("the click opened the wrong fold:\n%s", text)
	}
	p.clickRow(row + 2)
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "✓ 4 done: sub 1") && !strings.Contains(text, "✓ sub 1")
	})
}

func TestAClickOnAStatusLineSelectsItAndAClickOnAFoldSelectsItsFirstStep(t *testing.T) {
	p := paneWithFinishedSubsteps(t)
	p.clickRow(yOfRowWith(t, p.Rows(), "▶ C"))
	p.WaitFor(func(string) bool {
		return slices.ContainsFunc(p.HighlightedRows(), func(row string) bool { return strings.Contains(row, "C") })
	})
	p.clickRow(yOfRowWith(t, p.Rows(), "4 done"))
	p.WaitFor(contains("✓ sub 1"))
	highlighted := p.HighlightedRows()
	if !slices.ContainsFunc(highlighted, func(row string) bool { return strings.Contains(row, "sub") }) ||
		slices.ContainsFunc(highlighted, func(row string) bool { return !strings.Contains(row, "sub 1") }) {
		t.Fatalf("selected %q, not sub 1", highlighted)
	}
}

func TestCtrlOOpensEveryFoldAndThenClosesThem(t *testing.T) {
	p := paneWithFinishedSubsteps(t)
	p.Press("C-o")
	if text := p.WaitFor(contains("✓ A", "✓ sub 1")); strings.Contains(text, "done") {
		t.Fatalf("a fold is still closed:\n%s", text)
	}
	// Folding every fold folds the steps' substeps too.
	p.Press("C-o")
	if text := p.WaitFor(contains("1 done: A", "▶ C · 5 of 6 done")); strings.Contains(text, "sub ") {
		t.Fatalf("a substep still shows:\n%s", text)
	}
	// Opening them all opens the finished runs the folded step hid, too.
	p.Press("C-o")
	if text := p.WaitFor(contains("✓ A", "✓ sub 1", "○ next")); strings.Contains(text, "done") {
		t.Fatalf("a fold is still closed:\n%s", text)
	}
}

func TestLeftFoldsACurrentStepFromAnyOfItsSubstepsAndRightOpensIt(t *testing.T) {
	p := paneWithFinishedSubsteps(t)
	p.clickRow(yOfRowWith(t, p.Rows(), "○ next"))
	p.Press("Left")
	text := p.WaitFor(contains("▶ C · 5 of 6 done"))
	if strings.Contains(text, "next") || strings.Contains(text, "sub ") {
		t.Fatalf("not folded:\n%s", text)
	}
	y := yOfRowWith(t, p.Rows(), "▶ C")
	if row := p.Rows()[y]; !strings.HasSuffix(row, "▶") {
		t.Fatalf("no ▶ in the margin of %q", row)
	}
	if attr := p.AttrOf(y, "· 5 of 6 done"); attr&Dim == 0 {
		t.Fatalf("the count is drawn %v", attr)
	}
	if highlighted := p.HighlightedRows(); len(highlighted) != 1 || !strings.Contains(highlighted[0], "▶ C") {
		t.Fatalf("selected %q, not the step", highlighted)
	}
	p.Press("Right")
	p.WaitFor(contains("○ next", "4 done: sub 1"))
}

func TestLeftFoldsTheInnermostCurrentStepAboveTheSelectedLineAndEachLevelIsThreeColumnsIn(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Steps\n- [>] Copy\n  - [x] list\n  - [~] each\n    - [x] photos\n    - [>] archive\n- [ ] Delete\n")
	p.Open()
	rows := strings.Split(p.WaitFor(contains("▶ archive")), "\n")
	for text, in := range map[string]int{"✓ list": 3, "✓ photos": 6} {
		if row, copying := rows[yOfRowWith(t, rows, text)], rows[yOfRowWith(t, rows, "▶ Copy")]; DisplayWidth(row[:strings.Index(row, text)])-DisplayWidth(copying[:strings.Index(copying, "▶ Copy")]) != in {
			t.Fatalf("%q isn't %d columns in from its top-level step:\n%s", text, in, strings.Join(rows, "\n"))
		}
	}
	p.clickRow(yOfRowWith(t, rows, "✓ photos"))
	p.Press("Left")
	if text := p.WaitFor(contains("▷ each · 1 of 2 done")); strings.Contains(text, "photos") || !strings.Contains(text, "✓ list") {
		t.Fatalf("not the inner step folded:\n%s", text)
	}
	if highlighted := p.HighlightedRows(); len(highlighted) != 1 || !strings.Contains(highlighted[0], "▷ each") {
		t.Fatalf("selected %q, not the folded step", highlighted)
	}
	p.Press("Up")
	p.Press("Left")
	p.WaitFor(contains("▶ Copy · 1 of 2 done"))
	p.Press("Right")
	if text := p.WaitFor(contains("✓ list")); !strings.Contains(text, "▷ each · 1 of 2 done") {
		t.Fatalf("opening the step opened the one under it:\n%s", text)
	}
}

func TestAClickOnACurrentStepsMarkFoldsItAndOneOnItsTextOnlySelectsIt(t *testing.T) {
	p := paneWithFinishedSubsteps(t)
	y := yOfRowWith(t, p.Rows(), "▶ C")
	row := p.Rows()[y]
	mark := DisplayWidth(row[:strings.Index(row, "▶ C")])
	p.Click(mark+2, y)
	p.WaitFor(func(string) bool {
		return slices.ContainsFunc(p.HighlightedRows(), func(row string) bool { return strings.Contains(row, "▶ C") })
	})
	if text := strings.Join(p.Rows(), "\n"); !strings.Contains(text, "○ next") {
		t.Fatalf("a click on the text folded it:\n%s", text)
	}
	p.Click(mark, y)
	p.WaitFor(contains("▶ C · 5 of 6 done"))
	p.Click(mark, y)
	p.WaitFor(contains("○ next"))
}

func TestAPlannedStepsMarkOpensAndFoldsItsSubstepsAndOneWithAllDoneIsWarnedNotMarkedCurrent(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Steps\n- [>] Copy\n- [ ] Delete\n  - [ ] originals\n- [ ] Archive\n  - [x] listed\n")
	p.Open()
	text := p.WaitFor(contains("○ Delete · 0 of 1 done", "! Archive · started but not marked current", "✓ listed"))
	if strings.Contains(text, "originals") {
		t.Fatalf("a planned step's substeps show:\n%s", text)
	}
	y := yOfRowWith(t, p.Rows(), "○ Delete")
	row := p.Rows()[y]
	mark := DisplayWidth(row[:strings.Index(row, "○ Delete")])
	p.Click(mark, y)
	p.WaitFor(contains("○ originals"))
	p.Click(mark, y)
	p.WaitFor(contains("○ Delete · 0 of 1 done"))
	p.clickRow(yOfRowWith(t, p.Rows(), "✓ listed"))
	p.Press("Left")
	if text := p.WaitFor(contains("! Archive · started but not marked current", "1 of 1")); strings.Contains(text, "listed") {
		t.Fatalf("not folded:\n%s", text)
	}
	p.Press("Right")
	p.WaitFor(contains("✓ listed"))
}

func TestFoldingEveryStepMovesTheSelectionToTheStepThatHidIt(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Steps\n- [~] Mine\n  - [ ] mine 1\n- [>] Port → porter\n")
	p.Write(status.SubagentFile(p.StatusFile(), "porter"), "# Steps\n- [x] Harness\n- [>] Status tests\n- [ ] Changes tests\n")
	p.Open()
	p.clickRow(yOfRowWith(t, strings.Split(p.WaitFor(contains("○ Changes tests")), "\n"), "○ Changes tests"))
	p.Press("C-o")
	p.WaitFor(contains("▷ Mine · 0 of 1 done", "▶ Port → porter · 1 of 3 done"))
	if highlighted := p.HighlightedRows(); len(highlighted) != 1 || !strings.Contains(highlighted[0], "Port") {
		t.Fatalf("selected %q, not the step that hid the line", highlighted)
	}
}

func TestAStepFoldedOrOpenedByHandStaysSoAcrossAReload(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.Write(p.StatusFile(), finishedSubstepsStatus)
	p.Open()
	p.model.stepFoldOverrides[status.StepFoldKey("C")] = true
	p.model.stepFoldOverrides[status.StepFoldKey("D")] = false
	p.model.reload()
	t.Setenv(reloadStateVariable, p.model.reloadStateJSON)
	if restored := New(p.StatusFile()); !restored.stepFoldOverrides[status.StepFoldKey("C")] {
		t.Fatalf("restored %v", restored.stepFoldOverrides)
	} else if opened, ok := restored.stepFoldOverrides[status.StepFoldKey("D")]; !ok || opened {
		t.Fatalf("a step opened by hand isn't restored as opened: %v", restored.stepFoldOverrides)
	}
}

func TestFoldLineShowsRightArrowAndOpenedFoldShowsDownArrow(t *testing.T) {
	p := paneWithFinishedSubsteps(t)
	row := yOfRowWith(t, p.Rows(), "4 done")
	if !strings.HasSuffix(p.Rows()[row], "▶") {
		t.Fatalf("no ▶ on %q", p.Rows()[row])
	}
	p.clickRow(row)
	p.WaitFor(contains("✓ sub 1"))
	if !strings.HasSuffix(p.Rows()[row], "▼") {
		t.Fatalf("no ▼ on %q", p.Rows()[row])
	}
}

func matching(pattern string) func(string) bool {
	re := regexp.MustCompile("(?m)" + pattern)
	return func(text string) bool { return re.MatchString(text) }
}

func TestAStepShowsHowLongItRanOnceItWasSeenCurrent(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Goal\nG\n\n# Steps\n- [x] Before\n- [>] Work\n- [ ] Next\n")
	p.Open()
	p.WaitFor(matching(`▶ Work +\d+s$`))
	if !matching(`✓ Before$`)(p.Text()) {
		t.Fatalf("a step never seen current has a time:\n%s", p.Text())
	}
	p.Write(p.StatusFile(), "# Goal\nG\n\n# Steps\n- [x] Before\n- [x] Work\n- [>] Next\n")
	p.WaitFor(func(text string) bool { return matching(`✓ Work +\d+s$`)(text) && matching(`▶ Next +\d+s$`)(text) })
	if !strings.Contains(p.Read(p.SessionFile(".times")), "Work") {
		t.Fatal("the times aren't kept")
	}
}

func TestWaitingOnYouSectionStaysPinnedWhileScrolled(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(30, "Pick a colour")
	p.Open()
	p.Type(strings.Repeat(wheelDown, 4))
	if !strings.Contains(p.Rows()[3], "Pick a colour") || lastStep(p) <= 15 {
		t.Fatalf("Waiting on you scrolled away:\n%s", p.Text())
	}
}

const clickOnDivider = "\x1b[<0;10;2M\x1b[<0;10;2m"

func TestClickAndWheelKeepTypedTextAndEnterQueuesIt(t *testing.T) {
	p := paneWithThirtySteps(t)
	p.Type("hello")
	p.Type(clickOnDivider + wheelDown)
	p.Type(" there")
	if line := p.InputLine(); line != "❯ hello there" {
		t.Fatalf("the line is %q", line)
	}
	p.Press("Enter")
	if inbox := p.Read(p.SessionFile(".inbox")); inbox != "hello there\n" {
		t.Fatalf("the inbox holds %q", inbox)
	}
	p.WaitFor(contains("▶ hello there"))
}

func TestAHalfTypedRequestComesBackAfterARestart(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(3, "")
	p.Open()
	p.Type("half typed")
	p.Open()
	if line := p.InputLine(); line != "❯ half typed" {
		t.Fatalf("after a restart the line is %q", line)
	}
}

func TestThePaneRedrawsWhenTheStatusChanges(t *testing.T) {
	p := paneWithThirtySteps(t)
	p.Write(p.StatusFile(), "# Goal\nChanged goal\n\n# Steps\n- [>] Only step\n")
	p.WaitFor(contains("Changed goal", "Only step"))
}

func TestAPausedStepShowsAnOpenTriangleAndItsSubsteps(t *testing.T) {
	p := paneWithThirtySteps(t)
	p.Write(p.StatusFile(), "# Goal\nTest\n\n# Steps\n- [x] Done step\n- [~] Paused step\n  - [ ] Its substep\n- [ ] Later step\n")
	p.WaitFor(contains("▷ Paused step", "Its substep", "○ Later step"))
}

func TestAnInProgressStepBesideAPausedOneIsAContradiction(t *testing.T) {
	p := paneWithThirtySteps(t)
	p.Write(p.StatusFile(), "# Goal\nTest\n\n# Steps\n- [>] In-progress step\n- [~] Paused step\n")
	p.WaitFor(contains("! In-progress step", "! Paused step"))
}

// kimiSession writes a Kimi Code session as ~/.kimi-code keeps it, open in this process: its index
// line, state.json and presence file; it returns its transcript's path.
func (p *testPane) kimiSession(sessionID, title string) string {
	p.t.Helper()
	kimi := filepath.Join(p.home, ".kimi-code")
	sessionDir := filepath.Join(kimi, "sessions", "wd_repo_0", sessionID)
	if err := os.MkdirAll(filepath.Join(sessionDir, "agents", "main"), 0o755); err != nil {
		p.t.Fatal(err)
	}
	line, _ := json.Marshal(map[string]any{"sessionId": sessionID, "sessionDir": sessionDir, "workDir": p.home})
	index, err := os.OpenFile(filepath.Join(kimi, "session_index.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		p.t.Fatal(err)
	}
	index.Write(append(line, '\n'))
	index.Close()
	stateJSON, _ := json.Marshal(map[string]any{"id": sessionID, "title": title, "cwd": p.home, "createdAt": 1796700000000})
	p.Write(filepath.Join(sessionDir, "state.json"), string(stateJSON))
	presence, _ := json.Marshal(map[string]any{"version": 1, "pid": os.Getpid(), "hostname": "test", "startedAt": 1796700000000})
	p.Write(filepath.Join(sessionDir, "presence", fmt.Sprintf("%d-%s.json", os.Getpid(), sessionID[8:])), string(presence))
	return filepath.Join(sessionDir, "agents", "main", "wire.jsonl")
}

func (p *testPane) Append(path, text string) {
	p.t.Helper()
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		p.t.Fatal(err)
	}
	defer file.Close()
	if _, err := file.WriteString(text); err != nil {
		p.t.Fatal(err)
	}
}

func TestAKimiSessionIsFollowedThroughItsPresenceFileAndTranscriptAndOnToANewSession(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	first, second := "session_11111111-1111-1111-1111-111111111111", "session_22222222-2222-2222-2222-222222222222"
	p.Write(p.statusFileOf(first), "# Goal\nParse the logs\n\n# Steps\n- [>] Read them\n")
	transcript := p.kimiSession(first, "Log parser")
	p.Write(transcript, `{"type": "turn.prompt", "turnId": 1, "origin": {"kind": "user"}}`+"\n")
	p.OpenSession(first)
	p.WaitFor(contains("Parse the logs", "Kimi is working"))
	if title := p.Title(); title != "Log parser" {
		t.Fatalf("the title is %q", title)
	}
	p.Append(transcript, `{"type": "turn.ended", "turnId": 1}`+"\n")
	p.WaitFor(contains("Kimi is idle"))
	// The pane's text names the session's agent.
	p.Type("/pa")
	p.WaitFor(contains("Stop Kimi after the tool call"))
	p.Press("Escape")
	// /new moves the process's presence file to the new session.
	p.Write(p.statusFileOf(second), "# Goal\nWrite the report\n\n# Steps\n- [>] Outline it\n")
	p.kimiSession(second, "Report")
	presence, _ := filepath.Glob(filepath.Join(p.home, ".kimi-code", "sessions", "*", first, "presence", "*.json"))
	if err := os.Remove(presence[0]); err != nil {
		t.Fatal(err)
	}
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "Write the report") && !strings.Contains(text, "Parse the logs")
	})
}

func TestThePaneFollowsTheTranscriptWhenItMovesToAnotherProject(t *testing.T) {
	p := paneWithThirtySteps(t)
	transcript := p.Transcript("-some-project")
	p.Write(transcript, `{"type":"custom-title","customTitle":"Before cd","sessionId":"test"}`+"\n")
	p.WaitFor(func(string) bool { return p.Title() == "Before cd" })
	moved := p.Transcript("-other-project")
	os.MkdirAll(filepath.Dir(moved), 0o755)
	if err := os.Rename(transcript, moved); err != nil {
		t.Fatal(err)
	}
	p.Append(moved, `{"type":"custom-title","customTitle":"After cd","sessionId":"test"}`+"\n")
	p.WaitFor(func(string) bool { return p.Title() == "After cd" })
}

func TestThePaneAndItsInboxSwitchToTheNewSessionAfterClear(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(3, "")
	record := filepath.Join(p.home, ".claude", "sessions", fmt.Sprintf("%d.json", os.Getpid()))
	p.Write(record, `{"sessionId":"test"}`)
	p.Open()
	p.Write(record, `{"sessionId":"cleared"}`)
	p.WaitFor(contains("waiting for"))
	cleared := p.statusFileOf("cleared")
	p.Write(cleared, "# Goal\nAfter clear\n\n# Steps\n- [>] Only step\n")
	p.WaitFor(contains("After clear"))
	p.Type("to the new session")
	p.Press("Enter")
	if inbox := p.Read(state.SessionFile(cleared, "inbox")); inbox != "to the new session\n" {
		t.Fatalf("the new session's inbox holds %q", inbox)
	}
}

func TestLeftAndRightMoveTheCursorAndEditsHappenAtIt(t *testing.T) {
	p := paneWithThirtySteps(t)
	cursorAt := func(want string) {
		t.Helper()
		if x, _ := p.Cursor(); x != DisplayWidth("│ "+want) {
			t.Fatalf("the cursor is at column %d, not after %q", x, want)
		}
	}
	lineIs := func(want string) {
		t.Helper()
		if line := p.InputLine(); line != want {
			t.Fatalf("the line is %q, not %q", line, want)
		}
	}
	p.Type("hllo big wrld")
	p.Press("Left", "Left", "Left")
	p.Type("o")
	lineIs("❯ hllo big world")
	cursorAt("❯ hllo big wo")
	p.Press(slices.Repeat([]string{"Left"}, 20)...)
	p.Press("Right")
	p.Type("e")
	lineIs("❯ hello big world")
	p.Press(slices.Repeat([]string{"Right"}, 8)...)
	p.Press("BSpace", "C-w")
	lineIs("❯ hello world")
	cursorAt("❯ hello ")
	p.Press("C-e")
	cursorAt("❯ hello world")
}

func TestTypingAnAtSignNumbersTheGoalQuestionsAndStepsUntilItIsDeleted(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "Pick a colour")
	p.Open()
	p.Type("@")
	p.WaitFor(func(text string) bool {
		return matching(`@1 +Test`)(text) && matching(`@2 +• Pick a colour`)(text) && matching(`@3 +▶ Step 0`)(text) && matching(`@5 +○ Step 2`)(text)
	})
	if pair := p.AttrOf(yOfRowWith(t, p.Rows(), "@1"), "@1").Pair(); pair != ItemNumberColor {
		t.Fatalf("@1 is drawn in colour pair %d", pair)
	}
	p.Press("BSpace")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "• Pick a colour") && !strings.Contains(text, "@1") && !strings.Contains(text, "@2")
	})
}

func TestTypingAnAtSignDoesNotMoveTheItemsText(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "Pick a colour")
	p.Open()
	columns := func() []int {
		var found []int
		for _, part := range []string{"Pick a colour", "Step 0"} {
			for _, row := range p.Rows() {
				if at := strings.Index(row, part); at >= 0 {
					found = append(found, DisplayWidth(row[:at]))
				}
			}
		}
		return found
	}
	before := columns()
	p.Type("@")
	p.WaitFor(matching(`@2 +• Pick a colour`))
	if after := columns(); !slices.Equal(after, before) {
		t.Fatalf("the items moved from columns %v to %v", before, after)
	}
}

func TestASentAtNumberIsFollowedByItsItemsText(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "Pick a colour")
	p.Open()
	p.Type("@2 red, then @4, not @9")
	p.Press("Enter")
	if inbox := p.Read(p.SessionFile(".inbox")); inbox != `@2 ("Pick a colour") red, then @4 ("Step 1"), not @9`+"\n" {
		t.Fatalf("the inbox holds %q", inbox)
	}
	if history := p.Read(p.SessionFile(".history")); history != "@2 red, then @4, not @9\n" {
		t.Fatalf("the history holds %q", history)
	}
}

func TestAWaitingOnYouItemKeepsItsContinuationLines(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Goal\nG\n\n# Waiting on you\n- Pick one:\n  (a) red\n  (b) blue\n\n# Steps\n- [>] S\n")
	p.Open()
	p.WaitFor(contains("• Pick one: (a) red (b) blue"))
}

const optionsStatus = "# Goal\nG\n\n# Waiting on you\n- Pick one:\n  - red\n  - blue\n- Push?\n\n# Steps\n- [>] S\n"

func paneWithOptions(t *testing.T) *testPane {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), optionsStatus)
	return p
}

func (p *testPane) inboxIs(want string) {
	p.t.Helper()
	if inbox := p.Read(p.SessionFile(".inbox")); inbox != want {
		p.t.Fatalf("the inbox holds %q, not %q", inbox, want)
	}
}

func TestASentAtNumberOnAnOptionIncludesItsQuestion(t *testing.T) {
	p := paneWithOptions(t).Open()
	p.Type("@4 please")
	p.Press("Enter")
	p.inboxIs(`@4 ("Pick one: › blue") please` + "\n")
}

func TestARequestNamingItemsShowsItsWordsUnderEachOfThem(t *testing.T) {
	p := paneWithOptions(t).Open()
	p.Type("@3 too dark, @5 yes")
	p.Press("Enter")
	rows := strings.Split(p.WaitFor(contains("▶ too dark")), "\n")
	red, push := yOfRowWith(t, rows, "◦ red"), yOfRowWith(t, rows, "• Push?")
	if !strings.Contains(rows[red+1], "▶ too dark") || !strings.Contains(rows[push+1], "▶ yes") {
		t.Fatalf("the words aren't under their items:\n%s", strings.Join(rows, "\n"))
	}
	if slices.ContainsFunc(rows, func(row string) bool { return strings.HasPrefix(row, "▶") }) {
		t.Fatalf("the request is shown on its own too:\n%s", strings.Join(rows, "\n"))
	}
}

func TestADeliveredRequestShowsACheckAndTheFooterCountsQueuedOnes(t *testing.T) {
	p := paneWithOptions(t)
	p.Write(p.SessionFile(".delivered"), `@4 ("Push?") yes`+"\n")
	p.Write(p.SessionFile(".inbox"), "and the colours\n")
	p.Open()
	rows := strings.Split(p.WaitFor(contains("▷ yes", "▶ and the colours")), "\n")
	if !strings.HasSuffix(rows[yOfRowWith(t, rows, "▷ yes")], "✓") || strings.HasSuffix(rows[yOfRowWith(t, rows, "▶ and the colours")], "✓") {
		t.Fatalf("the checks are wrong:\n%s", strings.Join(rows, "\n"))
	}
	if !strings.Contains(p.Text(), "1 not yet seen by Claude") {
		t.Fatalf("the footer doesn't count the queued request:\n%s", p.Text())
	}
}

func TestARequestThatOnlyPicksAnOptionShowsThatOptionAloneUnderlined(t *testing.T) {
	p := paneWithOptions(t)
	p.Write(p.SessionFile(".delivered"), `@3 ("Pick one: › blue")`+"\n")
	p.Open()
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "▷ blue") && !strings.Contains(text, "◦ red")
	})
	row := yOfRowWith(t, p.Rows(), "▷ blue")
	if !strings.HasSuffix(p.Rows()[row], "✓") || p.AttrOf(row, "blue")&Underline == 0 {
		t.Fatalf("blue isn't shown picked: %q", p.Rows()[row])
	}
}

func TestAWrappedPickedOptionIsUnderlinedFromTheFirstColumnOfItsNextRow(t *testing.T) {
	longOption := strings.TrimSpace("blue " + strings.Repeat("and a long tail ", 6))
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), strings.Replace(optionsStatus, "  - blue", "  - "+longOption, 1))
	p.Write(p.SessionFile(".delivered"), `@3 ("Pick one: › `+longOption+`")`+"\n")
	p.Open()
	p.WaitFor(contains("▷ blue"))
	rows := p.Rows()
	next := rows[yOfRowWith(t, rows, "blue")+1]
	if word := strings.TrimSpace(next); word == "" || p.AttrOf(yOfRowWith(t, rows, "blue")+1, word)&Underline == 0 {
		t.Fatalf("the option's second row %q isn't underlined from its first column", next)
	}
}

func TestAnOptionPickedInTheAnswerBoxHidesTheOtherOptions(t *testing.T) {
	p := paneWithOptions(t).Open()
	p.Type("@2")
	p.Press("Down")
	p.Press("Enter")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "▶ blue") && !strings.Contains(text, "◦ red")
	})
}

func TestARequestNamingAnItemNoLongerShownKeepsTheQuotedItemText(t *testing.T) {
	p := paneWithOptions(t)
	p.Write(p.SessionFile(".inbox"), `@1 ("Which colour?") red, see [Image #1] (/tmp/1.png)`+"\n")
	p.Open()
	p.WaitFor(contains(`▶ @1 ("Which colour?") red, see [Image #1]`))
}

func TestAnItemThatMentionsAnImageIsQuotedAsWritten(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Goal\nG\n\n# Waiting on you\n- Paste: you should see [Image #1]\n\n# Steps\n- [>] S\n")
	p.Write(filepath.Join(p.SessionFile(".images"), "1.png"), "png")
	p.Open()
	p.Type("@2 done")
	p.Press("Enter")
	p.inboxIs(`@2 ("Paste: you should see [Image #1]") done` + "\n")
	rows := strings.Split(p.WaitFor(contains("▶ done")), "\n")
	if !strings.Contains(rows[yOfRowWith(t, rows, "• Paste")+1], "▶ done") {
		t.Fatalf("the answer isn't under its item:\n%s", strings.Join(rows, "\n"))
	}
}

func TestAPastedImageFilePathBecomesAnImagePlaceholder(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	image := filepath.Join(p.scratchDir, "rex-clipboard-1.png")
	p.Write(image, "\x89PNG from rex")
	p.Open()
	p.Type("see " + image + " here")
	p.WaitFor(contains("❯ see [Image #1] here"))
	if data := p.Read(filepath.Join(p.SessionFile(".images"), "1.png")); data != "\x89PNG from rex" {
		t.Fatalf("the image holds %q", data)
	}
}

func TestAQuestionWithOptionsIsSetApartFromTheNext(t *testing.T) {
	p := paneWithOptions(t).Open()
	rows := strings.Split(p.WaitFor(contains("◦ blue", "• Push?")), "\n")
	blue := yOfRowWith(t, rows, "◦ blue")
	if strings.TrimSpace(rows[blue+1]) != "" || !strings.Contains(rows[blue+2], "• Push?") {
		t.Fatalf("no blank row between the questions:\n%s", strings.Join(rows, "\n"))
	}
}

func TestAnAtNumberOfAQuestionShowsItsAnswersAndEnterSendsTheChosenOne(t *testing.T) {
	p := paneWithOptions(t).Open()
	p.Type("@2")
	p.WaitFor(contains("Answers", "❯ red", "or type an answer of your own"))
	p.Press("Down")
	p.WaitFor(contains("❯ blue"))
	p.Press("Enter")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "Answers") })
	p.inboxIs(`@2 ("Pick one:") blue` + "\n")
	if history := p.Read(p.SessionFile(".history")); history != "@2 blue\n" {
		t.Fatalf("the history holds %q", history)
	}
}

func TestAnAtNumberOfAnOptionShowsItChosenAndTakesAComment(t *testing.T) {
	p := paneWithOptions(t).Open()
	p.Type("@3")
	p.WaitFor(contains("❯ red", "type on to add a comment"))
	p.Type(" but darker")
	p.Press("Down")
	p.WaitFor(contains("❯ blue"))
	if line := p.InputLine(); line != "? @4 but darker" {
		t.Fatalf("the line is %q", line)
	}
	p.Press("Enter")
	p.inboxIs(`@4 ("Pick one: › blue") but darker` + "\n")
}

func TestTypingAfterTheAtNumberSendsAnAnswerOfOnesOwn(t *testing.T) {
	p := paneWithOptions(t).Open()
	p.Type("@2 green")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "Answers") })
	p.Press("Enter")
	p.inboxIs(`@2 ("Pick one:") green` + "\n")
}

func TestTabTypesTheAtNumberOfEachQuestionInTurn(t *testing.T) {
	p := paneWithOptions(t).Open()
	lineIs := func(want string) {
		t.Helper()
		if line := p.InputLine(); line != want {
			t.Fatalf("the line is %q, not %q", line, want)
		}
	}
	p.WaitFor(contains("Tab answers"))
	p.Press("Tab")
	p.WaitFor(contains("❯ red"))
	lineIs("? @2")
	p.Press("Tab")
	p.WaitFor(contains("Push?", "  type an answer"))
	lineIs("? @5")
	p.Press("BTab")
	p.WaitFor(contains("❯ red"))
	lineIs("? @2")
}

func TestEscapeHidesTheAnswersUntilTheLineChanges(t *testing.T) {
	p := paneWithOptions(t).Open()
	p.Type("@2")
	p.WaitFor(contains("Answers"))
	p.Press("Escape")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "Answers") })
	p.Press("BSpace")
	p.Type("2")
	p.WaitFor(contains("Answers"))
	if _, err := os.Stat(p.SessionFile(".inbox")); err == nil {
		t.Fatal("Escape sent the line")
	}
}

func TestTheFooterSuggestsAtWhenAStatusIsShown(t *testing.T) {
	paneWithThirtySteps(t).WaitFor(contains("@N names an item"))
}

func TestTheStatusStopsUpdatingWhileTheLineHasAnAtSign(t *testing.T) {
	p := paneWithThirtySteps(t)
	p.Type("@")
	p.Write(p.StatusFile(), "# Goal\nChanged goal\n\n# Steps\n- [>] Only step\n")
	p.Text()
	if text := p.Text(); strings.Contains(text, "Changed goal") || !strings.Contains(text, "not updating while the input has @") {
		t.Fatalf("the status updated:\n%s", text)
	}
	p.Press("BSpace")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "Changed goal") && !strings.Contains(text, "not updating")
	})
}

func TestTheFooterSaysWhetherClaudeIsWorkingOrIdle(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(30, "")
	p.Open()
	record := filepath.Join(p.home, ".claude", "sessions", fmt.Sprintf("%d.json", os.Getpid()))
	p.Write(record, `{"sessionId":"test","status":"busy"}`)
	p.WaitFor(contains("Claude is working"))
	p.Write(record, `{"sessionId":"test","status":"idle"}`)
	p.WaitFor(contains("Claude is idle"))
}

func TestSlashPauseAsksForAPauseAndSlashResumeEndsIt(t *testing.T) {
	p := paneWithThirtySteps(t)
	p.Type("/pause")
	p.Press("Enter")
	p.WaitFor(contains("Pausing after the current tool call"))
	if _, err := os.Stat(p.SessionFile(".pause")); err != nil {
		t.Fatal(err)
	}
	// What the plugin does once the running tool call ends.
	os.Rename(p.SessionFile(".pause"), p.SessionFile(".paused"))
	p.WaitFor(contains("Paused · /resume to carry on"))
	p.Type("/resume")
	p.Press("Enter")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "Paused") })
	if _, err := os.Stat(p.SessionFile(".paused")); err == nil {
		t.Fatal("the pause is still on")
	}
	p.inboxIs("The pause is over: carry on with the current step.\n")
}

const selectionStatus = "# Goal\nG\n\n# Waiting on you\n- Pick one:\n  - red\n  - blue\n\n# Steps\n- [x] A\n- [x] B\n- [x] C\n- [>] D\n  - [ ] D1\n- [ ] E\n"

func selectingPane(t *testing.T) *testPane {
	p := newTestPaneInItsOwnHome(t)
	p.Write(p.StatusFile(), selectionStatus)
	t.Setenv("PITWALL_SELECTION", "on")
	return p.Open()
}

// highlights is whether a highlighted row holds part, and not except.
func (p *testPane) highlights(part string, except ...string) bool {
	return slices.ContainsFunc(p.HighlightedRows(), func(row string) bool {
		return strings.Contains(row, part) && !slices.ContainsFunc(except, func(e string) bool { return strings.Contains(row, e) })
	})
}

func TestWithSelectionOnTheCurrentStepIsSelectedAndACommentGoesUnderIt(t *testing.T) {
	p := selectingPane(t)
	if !p.highlights("D") {
		t.Fatalf("D isn't selected: %q", p.HighlightedRows())
	}
	p.Press("Down", "Down")
	p.Type("why E?")
	var rows []string
	for _, row := range p.Rows() {
		rows = append(rows, strings.TrimSpace(row))
	}
	at := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "│ @ why E?") })
	if above := rows[max(at-2, 0)]; at < 0 || above != "○ E" || !strings.HasPrefix(rows[at-1], "╭─ Comment on @8 ") {
		t.Fatalf("the comment is under %q", above)
	}
	p.Press("Enter")
	p.WaitFor(contains("▶ why E?"))
	p.inboxIs(`@8 ("E") why E?` + "\n")
}

func TestWithSelectionOnTheGoalIsTheFirstItemAndACommentOnItQuotesIt(t *testing.T) {
	p := selectingPane(t)
	p.Press("Up", "Up", "Up", "Up", "Up", "Up")
	if row := p.SelectedRow(); row != "G" {
		t.Fatalf("selected %q, not the goal", row)
	}
	if attr := p.AttrOf(yOfRowWith(t, p.Rows(), "G"), "G"); attr&Bold == 0 {
		t.Fatalf("the goal isn't bold: %v", attr)
	}
	p.Type("which G?")
	p.Press("Enter")
	rows := strings.Split(p.WaitFor(contains("▶ which G?")), "\n")
	if !strings.Contains(rows[yOfRowWith(t, rows, "G")+1], "▶ which G?") {
		t.Fatalf("the comment isn't under the goal:\n%s", strings.Join(rows, "\n"))
	}
	p.inboxIs(`@1 ("G") which G?` + "\n")
}

func TestATypedAtOneNamesTheGoal(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.Type("@1 is it still?")
	p.Press("Enter")
	p.inboxIs(`@1 ("Test") is it still?` + "\n")
}

func TestAGoalWrappedOntoSeveralRowsIsOneItem(t *testing.T) {
	goal := "Let the goal line be commented on like any other item, with its number and its own selection"
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Goal\n"+goal+"\n\n# Steps\n- [>] S\n")
	p.Open()
	rows := p.Rows()
	first, last := yOfRowWith(t, rows, "Let the goal"), yOfRowWith(t, rows, "selection")
	if last == first {
		t.Fatalf("the goal doesn't wrap:\n%s", strings.Join(rows, "\n"))
	}
	p.clickRow(last)
	if ys := p.highlightedYs(); len(ys) != last-first+1 || ys[0] != first {
		t.Fatalf("a click on the goal's last row highlighted rows %v, not %d to %d:\n%s", ys, first, last, p.Text())
	}
	p.Type("@")
	if labels := regexp.MustCompile(`(?m)^ *@1 `).FindAllString(p.Text(), -1); len(labels) != 1 {
		t.Fatalf("the goal is labelled %d times:\n%s", len(labels), p.Text())
	}
	p.Press("BSpace")
	p.Type("shorter?")
	p.Press("Enter")
	p.inboxIs(`@1 ("` + goal + `") shorter?` + "\n")
}

func TestWithSelectionOnShiftArrowsSelectFromTheGoalAndACommentQuotesIt(t *testing.T) {
	p := selectingPane(t)
	p.Press("Up", "Up", "Up", "Up", "Up", "Up", "S-Down", "S-Down", "S-Down", "S-Up")
	if highlighted := p.HighlightedRows(); len(highlighted) != 3 || !strings.Contains(highlighted[0], "G") || !strings.Contains(highlighted[2], "red") {
		t.Fatalf("selected %q", highlighted)
	}
	p.Type("all three")
	p.Press("Enter")
	rows := strings.Split(p.WaitFor(contains("▶ all three")), "\n")
	if !strings.Contains(rows[yOfRowWith(t, rows, "G")+1], "▶ all three") {
		t.Fatalf("the comment isn't under the goal:\n%s", strings.Join(rows, "\n"))
	}
	p.inboxIs(`@1-3 ("G") all three` + "\n")
}

func TestWithSelectionOnShiftClickSelectsSeveralItemsAndArrowsClickOrEscEndIt(t *testing.T) {
	p := selectingPane(t)
	selected := func(count int) {
		t.Helper()
		if highlighted := p.HighlightedRows(); len(highlighted) != count {
			t.Fatalf("selected %q, not %d rows", highlighted, count)
		}
	}
	p.ShiftClick(9, yOfRowWith(t, p.Rows(), "• Pick one:"))
	selected(6)
	p.Press("Down")
	selected(1)
	p.Press("S-Down", "Escape")
	selected(1)
	p.Press("S-Up")
	p.clickRow(yOfRowWith(t, p.Rows(), "▶ D"))
	selected(1)
}

func TestWithSelectionOnASelectedFoldLineShowsNoInputBoxAndRightLeftStillOpenAndFoldIt(t *testing.T) {
	p := selectingPane(t)
	p.Press("Up", "Up")
	if row := p.SelectedRow(); !strings.Contains(row, "2 done") {
		t.Fatalf("selected %q, not the fold", row)
	}
	if strings.Contains(p.Text(), "╭─") {
		t.Fatalf("a box opened on the fold line:\n%s", p.Text())
	}
	p.Press("Right")
	p.WaitFor(contains("✓ A", "✓ B"))
	p.Press("Left")
	p.WaitFor(contains("2 done: A · B"))
	if strings.Contains(p.Text(), "╭─") {
		t.Fatalf("a box opened on the folded line again:\n%s", p.Text())
	}
}

func TestEnterOnASelectedOptionPicksIt(t *testing.T) {
	p := selectingPane(t)
	p.Press("Up", "Up", "Up")
	p.Press("Enter")
	p.WaitFor(func(text string) bool { return strings.Contains(text, "▶ blue") && !strings.Contains(text, "red") })
	p.inboxIs(`@4 ("Pick one: › blue")` + "\n")
}

func TestRightOpensASelectedFoldAndLeftFoldsItAgain(t *testing.T) {
	p := selectingPane(t)
	p.Press("Up", "Up")
	p.Press("Right")
	p.WaitFor(func(text string) bool { return strings.Contains(text, "✓ A") && !strings.Contains(text, "2 done") })
	p.Press("Left")
	p.WaitFor(contains("2 done: A · B"))
}

func TestCtrlRTurnsSelectionOnAndOff(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), selectionStatus)
	p.Write(p.SessionFile(".history"), "an earlier request\n")
	p.Open()
	if rows := p.HighlightedRows(); len(rows) > 0 {
		t.Fatalf("selected without Ctrl+R: %q", rows)
	}
	p.Press("C-r")
	p.WaitFor(contains("↑↓ pick · type to comment"))
	if !p.highlights("D") {
		t.Fatalf("D isn't selected: %q", p.HighlightedRows())
	}
	p.Press("C-r")
	p.Press("Up")
	if line := p.InputLine(); line != "❯ an earlier request" {
		t.Fatalf("Up recalled %q", line)
	}
}

func TestTheSelectionStaysOnItsItemWhenTheStatusChanges(t *testing.T) {
	p := selectingPane(t)
	p.Press("Down", "Down")
	p.Write(p.StatusFile(), strings.Replace(selectionStatus, "- [ ] E\n", "- [ ] New\n- [ ] E\n", 1))
	p.WaitFor(contains("New"))
	if !p.highlights("E", "New") {
		t.Fatalf("the selection left E: %q", p.HighlightedRows())
	}
}

func TestWithSelectionOnATypedReferenceMovesTheSelectionAndLeavesTheLineEmpty(t *testing.T) {
	p := selectingPane(t)
	p.Type("@7")
	p.WaitFor(func(string) bool { return p.highlights("D1") })
	if strings.Contains(p.Text(), "@7") {
		t.Fatalf("@7 was typed:\n%s", p.Text())
	}
	p.Type("why?")
	p.Press("Enter")
	p.WaitFor(contains("▶ why?"))
	p.inboxIs(`@7 ("D1") why?` + "\n")
}

func TestANothingWaitsItemIsHiddenAndNotCountedButAnOptionSayingNoneIsKept(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Goal\nG\n\n# Waiting on you\n- Nothing at the moment\n\n# Steps\n- [>] S\n")
	p.Open()
	text := p.WaitFor(contains("S", "Status"))
	for _, hidden := range []string{"Nothing at the moment", "WAITING ON YOU", "Status ·"} {
		if strings.Contains(text, hidden) {
			t.Fatalf("%q is shown:\n%s", hidden, text)
		}
	}
	p.Write(p.StatusFile(), "# Goal\nG\n\n# Waiting on you\n- Nothing.\n- Which parser?\n  - Lark\n  - None\n\n# Steps\n- [>] S\n")
	text = p.WaitFor(contains("Which parser?"))
	if !strings.Contains(text, "Status ·1") || !strings.Contains(text, "None") || strings.Contains(text, "Nothing.") {
		t.Fatalf("wrong items or count:\n%s", text)
	}
}

func TestWithSelectionOnACommentTypedStraightAfterAReferenceDropsTheReference(t *testing.T) {
	p := selectingPane(t)
	p.Type("@7why?")
	p.WaitFor(contains("│ @ why?"))
	if strings.Contains(p.Text(), "@7why") || !p.highlights("D1") {
		t.Fatalf("the reference wasn't taken as a selection:\n%s", p.Text())
	}
	p.Press("Enter")
	p.WaitFor(contains("▶ why?"))
	p.inboxIs(`@7 ("D1") why?` + "\n")
}

func TestAStepHandedOverToASubagentShowsItsStepsLiveAndWhenItLastWrote(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Goal\nTest\n\n# Steps\n- [>] My own step\n- [>] Port the tests → porter\n- [ ] Review → reviewer\n")
	p.Open()
	p.WaitFor(contains("▶ My own step", "▶ Port the tests → porter", "porter · no file yet", "reviewer · no file yet"))
	subagentFile := status.SubagentFile(p.StatusFile(), "porter")
	p.Write(subagentFile, "# Steps\n- [x] Harness\n- [>] Status tests\n  - [>] The clock\n- [ ] Changes tests\n")
	p.WaitFor(contains("porter · wrote 0s ago", "✓ Harness", "▶ Status tests", "▶ The clock", "○ Changes tests"))
	if strings.Contains(p.Text(), "!") {
		t.Fatalf("a handed-over step current beside the main agent's own is drawn as a contradiction:\n%s", p.Text())
	}
	p.Advance(90 * time.Second)
	p.WaitFor(contains("porter · wrote 1m ago"))
	p.Write(subagentFile, "# Steps\n- [x] Harness\n- [x] Status tests\n- [x] Changes tests\n")
	text := p.WaitFor(contains("✓ Port the tests → porter"))
	if strings.Contains(text, "porter · wrote") || strings.Contains(text, "Changes tests") {
		t.Fatalf("a done handed-over step still shows its subagent line or steps:\n%s", text)
	}
}

func TestAStepHandedOverInsideAGroupShowsItsSubagentsStepsUnderIt(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Goal\nTest\n\n# Steps\n- [>] My own step\n- [ ] Waiting on the photos\n  - [ ] Step 28 → photos\n")
	p.Write(status.SubagentFile(p.StatusFile(), "photos"), "# Steps\n- [x] Copy\n- [>] Index\n")
	p.Open()
	p.WaitFor(contains("▶ Step 28 → photos", "photos · wrote", "✓ Copy", "▶ Index"))
}

func TestASubagentsStepsContradictingThemselvesAreMarkedUnderItsStep(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Goal\nTest\n\n# Steps\n- [>] Port the tests → porter\n")
	p.Write(status.SubagentFile(p.StatusFile(), "porter"), "# Steps\n- [>] Status tests\n- [~] Changes tests\n")
	p.Open()
	p.WaitFor(contains("▶ Port the tests → porter", "! Status tests", "! Changes tests"))
}

// twoSubagentsPane has two subagents at work, each with a step called Docs and one called Commit.
func twoSubagentsPane(t *testing.T) *testPane {
	p := newTestPaneInItsOwnHome(t)
	p.Write(p.StatusFile(), "# Goal\nTest\n\n# Steps\n- [>] Build A → alpha\n- [>] Build B → beta\n")
	p.Write(status.SubagentFile(p.StatusFile(), "alpha"), "# Steps\n- [x] Read\n- [>] Docs\n- [ ] Commit\n")
	p.Write(status.SubagentFile(p.StatusFile(), "beta"), "# Steps\n- [>] Code\n- [ ] Docs\n- [ ] Commit\n")
	t.Setenv("PITWALL_SELECTION", "on")
	return p.Open()
}

func TestWithSelectionOnTwoSubagentsStepsWithTheSameTextAreSelectedOneAtATime(t *testing.T) {
	p := twoSubagentsPane(t)
	p.WaitFor(contains("○ Docs"))
	p.Press("Up", "Up", "Up", "Up", "Up", "Up", "Up", "Up")
	var visited []string
	for range 10 {
		p.Press("Down")
		if highlighted := p.HighlightedRows(); len(highlighted) != 1 {
			t.Fatalf("with %q selected, %d rows are highlighted:\n%s", p.SelectedRow(), len(highlighted), p.Text())
		}
		if strings.Contains(p.Text(), "draft") {
			t.Fatalf("a comment's placeholder shows as text:\n%s", p.Text())
		}
		text, _, _ := strings.Cut(p.SelectedRow(), "  ")
		visited = append(visited, text)
	}
	want := []string{"Test", "▶ Build A → alpha", "✓ Read", "▶ Docs", "○ Commit", "▶ Build B → beta", "▶ Code", "○ Docs", "○ Commit", "○ Commit"}
	if !slices.Equal(visited, want) {
		t.Fatalf("Down selected %q, not %q", visited, want)
	}
	p.Type("why?")
	p.Press("Enter")
	p.WaitFor(contains("▶ why?"))
	if inbox := p.Read(p.SessionFile(".inbox")); !strings.HasSuffix(inbox, ` ("Commit") why?`+"\n") {
		t.Fatalf("the request doesn't quote the step's text alone: %q", inbox)
	}
}

func TestASubagentsStepTakesNoTimeFromAnotherSubagentsStepOfTheSameText(t *testing.T) {
	p := twoSubagentsPane(t)
	p.Advance(6 * time.Minute)
	rows := strings.Split(p.WaitFor(contains("○ Docs")), "\n")
	planned := rows[yOfRowWith(t, rows, "○ Docs")]
	if strings.Contains(planned, "6m") {
		t.Fatalf("beta's planned Docs shows alpha's time: %q", planned)
	}
	p.Write(status.SubagentFile(p.StatusFile(), "beta"), "# Steps\n- [x] Code\n- [>] Docs\n- [ ] Commit\n")
	p.WaitFor(contains("✓ Code"))
	p.Advance(2 * time.Minute)
	p.WaitFor(func(text string) bool {
		return slices.ContainsFunc(strings.Split(text, "\n"), func(row string) bool {
			return strings.Contains(row, "▶ Docs") && strings.HasSuffix(row, " 2m")
		})
	})
}

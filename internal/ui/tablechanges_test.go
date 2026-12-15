package ui

import (
	"slices"
	"strings"
	"testing"

	"pitwall/internal/state"
)

const ownersPlan = `# Plan

## Decision
| Step | Owner |
|---|---|
| build | me |
| test | you |
| ship | them |
`

// paneWithATableChangedForAComment is a pane whose plan's table the agent changed for a comment on
// one of its rows: a cell changed in one row, and the row commented on removed.
func paneWithATableChangedForAComment(t *testing.T) *testPane {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.Write(p.SessionFile(".plan"), ownersPlan)
	p.WaitFor(contains("Under review · Plan"))
	p.Resize(testWidth, 40)
	p.commentOn(4, "who tests?")
	state.TakeInbox(p.StatusFile())
	p.Write(p.SessionFile(".plan"), strings.Replace(strings.Replace(ownersPlan, "| test | you |\n", "", 1), "| build | me |", "| build | us |", 1))
	p.Write(p.SessionFile(".plan.answered"), "1\n")
	return p
}

func TestARowRemovedFromATableIsDrawnInsideItsBox(t *testing.T) {
	p := paneWithATableChangedForAComment(t)
	rows := strings.Split(p.WaitFor(contains("Your 1 comment changed 2 lines", "ship")), "\n")
	if text := strings.Join(rows, "\n"); strings.Contains(text, "| test") {
		t.Fatalf("the row removed is drawn as its Markdown source:\n%s", text)
	}
	removed := yOfRowWith(t, rows, "│ test")
	if p.AttrOf(removed, "test")&Strike == 0 {
		t.Fatalf("the row removed isn't struck through: %q", rows[removed])
	}
	// The comment on it is drawn under it, then the border.
	if !strings.Contains(rows[removed-1], "├") || !strings.Contains(rows[removed+1], "who tests?") || !strings.Contains(rows[removed+2], "├") {
		t.Fatalf("the row removed isn't between the table's borders:\n%s", strings.Join(rows[removed-1:removed+3], "\n"))
	}
}

func TestTheRoundsViewDrawsTheTableRowsACommentChangedAsATable(t *testing.T) {
	p := paneWithATableChangedForAComment(t)
	p.WaitFor(contains("Your 1 comment changed 2 lines"))
	p.Type("/comments")
	p.Press("Enter")
	rows := strings.Split(p.WaitFor(contains("Comment 1 · 2 lines changed")), "\n")
	if text := strings.Join(rows, "\n"); strings.Contains(text, "| build") || strings.Contains(text, "| test") {
		t.Fatalf("a table row is drawn as its Markdown source:\n%s", text)
	}
	old, new := yOfRowWith(t, rows, "│ build │ me"), yOfRowWith(t, rows, "│ build │ us")
	if new != old+1 || p.AttrOf(old, "build")&Dim == 0 || p.AttrOf(new, "us")&Reverse == 0 || p.AttrOf(new, "build")&Reverse != 0 {
		t.Fatalf("the changed row isn't its old text dim above the new, the changed cell standing out:\n%s", strings.Join(rows[old-1:new+2], "\n"))
	}
	label := yOfRowWith(t, rows, "  removed")
	removed := label + 1 + yOfRowWith(t, rows[label+1:], "│ test")
	if p.AttrOf(removed, "test")&Strike == 0 || !strings.Contains(rows[removed-1], "┌") || !strings.Contains(rows[removed+1], "└") {
		t.Fatalf("the row removed isn't struck through in a box:\n%s", strings.Join(rows[removed-1:removed+2], "\n"))
	}
}

func TestRowsRemovedFromATableAfterItsHeaderOrLastRowStayInsideItsBox(t *testing.T) {
	before := "# P\n\n| a | b |\n|---|---|\n| 1 | 2 |\n| 3 | 4 |\n| 5 | 6 |\n"
	after := "# P\n\n| a | b |\n|---|---|\n| 3 | 4 |\n"
	got := RenderPlan(after, nil, PlanRenderOptions{Selected: -1, ChangeMarks: changeMarksOf(comparePlans(before, after))})
	want := []string{
		"P",
		"",
		"  ┌───┬───┐",
		"  │ a │ b │",
		"  ├───┼───┤",
		"  │ 1 │ 2 │",
		"  ├───┼───┤",
		"  │ 3 │ 4 │",
		"  ├───┼───┤",
		"  │ 5 │ 6 │",
		"  └───┴───┘",
	}
	if texts := rowTexts(Wrapped(got.Rows, 80, nil)); !slices.Equal(texts, want) {
		t.Fatalf("rows:\n%s", strings.Join(texts, "\n"))
	}
	if got.SelectableLines[2] != "| 1 | 2 |" || !got.RemovedLines[2] || got.SelectableLines[4] != "| 5 | 6 |" || !got.RemovedLines[4] {
		t.Fatalf("the rows removed aren't the lines removed: %q", got.SelectableLines)
	}
}

func TestATableRemovedWholeIsDrawnAsATable(t *testing.T) {
	before := "# P\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\nText\n"
	after := "# P\n\nText\n"
	got := RenderPlan(after, nil, PlanRenderOptions{Selected: -1, ChangeMarks: changeMarksOf(comparePlans(before, after))})
	want := []string{"P", "  ┌───┬───┐", "  │ a │ b │", "  ├───┼───┤", "  │ 1 │ 2 │", "  └───┴───┘", "", "  Text"}
	if texts := rowTexts(Wrapped(got.Rows, 80, nil)); !slices.Equal(texts, want) {
		t.Fatalf("rows:\n%s", strings.Join(texts, "\n"))
	}
}

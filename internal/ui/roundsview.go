package ui

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"pitwall/internal/plans"
	"pitwall/internal/rounds"
)

type RoundsRenderOptions struct {
	Numbered bool
	Selected int
	// Whether the plan is under review, where a comment not answered is being answered or waits its
	// turn, rather than decided, where it never will be.
	UnderReview bool
	AgentName   string
	// The lines whose section is folded, by their text: a comment's, or a rewrite's plan before.
	FoldedSections map[string]bool
	// The columns the rows are wrapped to, which a table's rows are laid out to fit; 0 draws them at full width.
	Width int
}

// roundsTableIndent is what a table's rows changed for a comment start with: the plan's two columns
// and the four the changes are indented by.
const roundsTableIndent = "      "

// RoundHeading is the line a comment starts with in the rounds view, which says where it is at.
func RoundHeading(round rounds.Round, underReview bool, agentName string) string {
	state := ""
	switch {
	case round.Waiting():
		state = "waiting"
	case round.Answering() && underReview:
		state = agentName + " is on it"
	case round.Answering():
		state = "never marked answered"
	default:
		switch changes := comparePlans(*round.PlanBefore, *round.PlanAfter); {
		case changes.IsRewrite():
			state = "rewritten as a new plan"
		case len(changes.Changes) == 0:
			state = "the plan unchanged"
		default:
			state = countPhrase(len(changes.Changes), "line") + " changed"
		}
	}
	return "Comment " + strconv.Itoa(round.Number) + " · " + state
}

// PlanBeforeRewriteHeading is the line a rewrite's plan before it is folded under.
func PlanBeforeRewriteHeading(round rounds.Round) string {
	return "The plan before comment " + strconv.Itoa(round.Number)
}

// lineRow is a line of the plan as the plan view draws it, indented by indent.
func lineRow(line, indent string, attr Attr) Row {
	shown, style := plans.StyleLine(line, false)
	return Row{Text: indent + shown, Attr: styleAttr(style) | attr}
}

// RenderRounds is the rounds view of a plan: each comment on it, newest first, under the line it is
// on as the user saw it, then what the agent changed for it: each line changed, its old text dim
// above the new, the words that changed standing out; the lines added; and the lines removed, dim
// and struck through. A rewrite's plan before it is folded under it. Every line can be selected, as
// in the plan; the headings fold.
func RenderRounds(all []rounds.Round, numberedItems []string, options RoundsRenderOptions) RenderedPlan {
	render := RenderedPlan{NumberedItems: numberedItems, Selected: options.Selected}
	heading := -1
	selectable := func(row Row, item string, isHeading bool) {
		selected := len(render.SelectableLines) == options.Selected
		if selected {
			row.Attr |= Reverse
		}
		render.NumberedItems = append(render.NumberedItems, item)
		if options.Numbered {
			row.Label = "@" + strconv.Itoa(len(render.NumberedItems))
		}
		if options.FoldedSections[item] {
			row.MarginNote = "▶"
		}
		render.SelectableLineRows = append(render.SelectableLineRows, len(render.Rows))
		render.Rows = append(render.Rows, row)
		if selected {
			render.Rows = append(render.Rows, Row{Label: CommentDraftLabel, MarginNote: strings.Repeat(" ", leadingSpaces(row.Text)+2)})
		}
		if isHeading {
			heading = len(render.SelectableLines)
		}
		render.HeadingOf = append(render.HeadingOf, heading)
		render.SelectableLines = append(render.SelectableLines, item)
	}
	label := func(text string) {
		render.Rows = append(render.Rows, Row{Text: "  " + text, Attr: Dim})
	}
	for _, round := range slices.Backward(all) {
		if len(render.Rows) > 0 {
			render.Rows = append(render.Rows, Row{})
		}
		title := RoundHeading(round, options.UnderReview, options.AgentName)
		selectable(Row{Text: title, Attr: Bold}, title, true)
		if options.FoldedSections[title] {
			continue
		}
		commented := lineRow(round.Line, "  ", 0)
		if grid := newGridForRows("    ", []string{round.Line}, options.Width); plans.IsTableRow(round.Line) && grid != nil {
			commented = grid.row(round.Line, 0)
			render.Rows = append(render.Rows, grid.border("┌", "┬", "┐"))
			selectable(commented, round.Line, false)
			render.Rows = append(render.Rows, grid.border("└", "┴", "┘"))
		} else {
			selectable(commented, round.Line, false)
		}
		mark, attr := "▷", Pair(QueuedColor)|Dim
		if round.Waiting() {
			mark, attr = "▶", Pair(QueuedColor)
		}
		words := CommentByItem(round.Comment)[round.Line]
		if words == "" {
			words = cmp.Or(CommentByItem(round.Comment)[plans.ShortQuote(round.Line)], WithoutExpansions(round.Comment, nil))
		}
		render.Rows = append(render.Rows, Row{Text: strings.Repeat(" ", leadingSpaces(commented.Text)+2) + mark + " " + words, Attr: attr})
		if !round.IsAnswered() {
			continue
		}
		changes := comparePlans(*round.PlanBefore, *round.PlanAfter)
		if changes.IsRewrite() {
			before := PlanBeforeRewriteHeading(round)
			selectable(Row{Text: "  " + before, Attr: Dim}, before, true)
			if !options.FoldedSections[before] {
				for _, row := range RenderPlan(*round.PlanBefore, nil, PlanRenderOptions{Selected: -1}).Rows {
					row.Text, row.Attr = "    "+row.Text, row.Attr|Dim
					for i := range row.PrewrappedRows {
						row.PrewrappedRows[i] = "    " + row.PrewrappedRows[i]
					}
					render.Rows = append(render.Rows, row)
				}
			}
			continue
		}
		var changed, added, removed []rounds.LineChange
		for _, change := range changes.Changes {
			switch change.Kind {
			case rounds.Changed:
				changed = append(changed, change)
			case rounds.Added:
				added = append(added, change)
			case rounds.Removed:
				removed = append(removed, change)
			}
		}
		if len(changed) > 0 {
			label("changed")
		}
		for i := 0; i < len(changed); i++ {
			end := i
			var tableRows []string
			for end < len(changed) && plans.IsTableRow(changed[end].Old) && plans.IsTableRow(changed[end].New) {
				tableRows = append(tableRows, changed[end].Old, changed[end].New)
				end++
			}
			if grid := newGridForRows(roundsTableIndent, tableRows, options.Width); end > i && grid != nil {
				render.Rows = append(render.Rows, grid.border("┌", "┬", "┐"))
				for j, change := range changed[i:end] {
					if j > 0 {
						render.Rows = append(render.Rows, grid.border("├", "┼", "┤"))
					}
					oldRow, newRow := grid.row(change.Old, Dim), grid.row(change.New, 0)
					oldRow.IsOldText = true
					grid.markChangedCells(&oldRow, &newRow, change.Old, change.New)
					selectable(oldRow, change.Old, false)
					selectable(newRow, change.New, false)
				}
				render.Rows = append(render.Rows, grid.border("└", "┴", "┘"))
				i = end - 1
				continue
			}
			change := changed[i]
			oldRow, newRow := lineRow(change.Old, "    ", Dim), lineRow(change.New, "    ", 0)
			oldRow.IsOldText = true
			oldShown, _ := plans.StyleLine(change.Old, false)
			newShown, _ := plans.StyleLine(change.New, false)
			if oldSpans, newSpans, ok := plans.ChangedSpans(oldShown, newShown); ok {
				oldRow.Text, newRow.Text = withSpansMarked(oldRow.Text, oldSpans, 4), withSpansMarked(newRow.Text, newSpans, 4)
			}
			selectable(oldRow, change.Old, false)
			selectable(newRow, change.New, false)
		}
		// addAddedOrRemovedLines adds lines added or removed, in attr, a run of table rows as a table.
		addAddedOrRemovedLines := func(lines []string, attr Attr) {
			for i := 0; i < len(lines); i++ {
				end := i
				for end < len(lines) && plans.IsTableRow(lines[end]) {
					end++
				}
				if grid := newGridForRows(roundsTableIndent, lines[i:end], options.Width); end > i && grid != nil {
					render.Rows = append(render.Rows, grid.border("┌", "┬", "┐"))
					for j, line := range lines[i:end] {
						if j > 0 {
							render.Rows = append(render.Rows, grid.border("├", "┼", "┤"))
						}
						selectable(grid.row(line, attr), line, false)
					}
					render.Rows = append(render.Rows, grid.border("└", "┴", "┘"))
					i = end - 1
					continue
				}
				selectable(lineRow(lines[i], "    ", attr), lines[i], false)
			}
		}
		if len(added) > 0 {
			label("added")
		}
		var lines []string
		for _, change := range added {
			lines = append(lines, change.New)
		}
		addAddedOrRemovedLines(lines, 0)
		if len(removed) > 0 {
			label("removed")
		}
		lines = nil
		for _, change := range removed {
			lines = append(lines, change.Old)
		}
		addAddedOrRemovedLines(lines, Dim|Strike)
	}
	if len(render.SelectableLines) > 0 && options.Selected >= len(render.SelectableLines) {
		options.Selected = len(render.SelectableLines) - 1
		return RenderRounds(all, numberedItems, options)
	}
	return render
}

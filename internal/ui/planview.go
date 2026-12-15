package ui

import (
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"pitwall/internal/changes"
	"pitwall/internal/plans"
	"pitwall/internal/rounds"
)

type PlanRenderOptions struct {
	Numbered           bool
	RequestLinesByItem map[string][]RequestLine
	Selected           int
	// Lines highlighted like the selected one: those an @N in the line being typed names.
	Mentioned      []int
	FoldedSections map[string]bool
	// Headings below the top level drawn in regular weight, two columns in, under their top heading.
	PlainSubheadings bool
	// The text is a diff document of the Changes tab: laid out line by line, without joining a
	// paragraph's lines, and its removed and added lines in red and green, the words that changed
	// in a pair standing out.
	IsDiff bool
	// The columns the rows are wrapped to, which a table and a code block are laid out to fit; 0 draws a
	// table at its full width.
	Width int
	// ChangeMarks, if set, are the lines of a plan changed since the version the user last read, marked in it.
	ChangeMarks *ChangeMarks
	// The changes folded, by changeFoldKey: a changed line drawn without its changed words, a run of
	// removed lines as one line.
	FoldedChanges map[string]bool
	// Headings drawn without their underline: in the Replies tab, the questions of dismissed replies.
	HeadingsWithoutUnderline map[string]bool
}

// ChangeMarks are the lines of a plan changed since the version the user reviewed: each has a bar in
// the margin, the words that changed in a changed one stand out, and the lines removed show where they
// were, red and struck through.
type ChangeMarks struct {
	// The text each changed line had, by its text now.
	ChangedFrom map[string]string
	Added       map[string]bool
	// The lines removed after each line, by its text; "" for those before the first.
	RemovedAfter map[string][]string
}

// changeMarksOf are the change marks for the lines a comparison found changed.
func changeMarksOf(comparison rounds.Comparison) *ChangeMarks {
	changeMarks := &ChangeMarks{map[string]string{}, map[string]bool{}, map[string][]string{}}
	for _, change := range comparison.Changes {
		switch change.Kind {
		case rounds.Changed:
			changeMarks.ChangedFrom[change.New] = change.Old
		case rounds.Added:
			changeMarks.Added[change.New] = true
		case rounds.Removed:
			changeMarks.RemovedAfter[change.AfterLine] = append(changeMarks.RemovedAfter[change.AfterLine], change.Old)
		}
	}
	return changeMarks
}

// withChangedWords is shown, a line's text as drawn, with the words where it differs from the
// line's old text marked; source is the line's text, and old its old text, both as the plan has them.
func withChangedWords(shown, source, old string, inCode bool) string {
	oldShown, _ := plans.StyleLine(old, inCode)
	newShown, _ := plans.StyleLine(source, inCode)
	_, spans, ok := plans.ChangedSpans(oldShown, newShown)
	if !ok {
		return shown
	}
	// What shown has before the line's own text: the indent of a nested item.
	return withSpansMarked(shown, spans, utf8.RuneCountInString(shown)-utf8.RuneCountInString(newShown))
}

// withSpansMarked is text with each span, lead characters on, marked to stand out when drawn.
func withSpansMarked(text string, spans []plans.Span, lead int) string {
	runes := []rune(text)
	for _, span := range slices.Backward(spans) {
		start, end := lead+span.Start, lead+span.End
		if start < 0 || end > len(runes) {
			return text
		}
		runes = slices.Concat(runes[:start], []rune(ChangedSpanStart), runes[start:end], []rune(ChangedSpanEnd), runes[end:])
	}
	return string(runes)
}

type RenderedPlan struct {
	Rows []Row
	// The numbered items given, with the plan's lines that can be selected after them.
	NumberedItems []string
	// The text of each line that can be selected.
	SelectableLines []string
	// The document's lines as written, keeping indent, list and step marks and a diff's hidden change marks; each
	// paragraph is joined into one line, and folded lines are left out.
	SourceLines []string
	// For each selectable line, the index of its line in SourceLines; -1 for a line removed.
	SourceLineOf []int
	// For each selectable line, the index of the heading whose section it is in, -1 before the first heading.
	HeadingOf []int
	// The selected line's index, kept within the selectable lines.
	Selected int
	// The index in Rows of each selectable line's row.
	SelectableLineRows []int
	// The selectable lines that are lines removed, drawn where they were, by index.
	RemovedLines map[int]bool
	// The selectable lines that are a folded run of removed lines, by index: the line the run follows.
	FoldedRemovedRuns map[int]string
}

// changeFoldKey names a change for folding: a changed line by its text, a run of removed lines by
// the line it follows, so a change the agent makes again opens.
func changeFoldKey(change rounds.LineChange) string {
	if change.Kind == rounds.Removed {
		return "removed after " + change.AfterLine
	}
	return "changed " + change.New
}

func styleAttr(style plans.Style) Attr {
	var attr Attr
	if style&plans.Bold != 0 {
		attr |= Bold
	}
	if style&plans.Underline != 0 {
		attr |= Underline
	}
	if style&plans.Dim != 0 {
		attr |= Dim
	}
	return attr
}

func leadingSpaces(text string) int {
	runes := []rune(text)
	return len(runes) - len([]rune(strings.TrimLeftFunc(text, unicode.IsSpace)))
}

// RenderPlan is a plan, a draft or a diff document as rows. The pending requests about a line are drawn under it, and after
// them, under the selected line, a placeholder labelled CommentDraftLabel for the comment being typed.
// A heading in FoldedSections hides its section, up to the next heading of its level or above.
func RenderPlan(text string, numberedItems []string, options PlanRenderOptions) RenderedPlan {
	type visibleLine struct {
		plans.Line
		isHeading bool
	}
	var visible []visibleLine
	var lines []plans.Line
	foldedLevel := 0
	foldedItemIndent := -1
	// The changes' documents are laid out line by line, so only a plan's lines are joined.
	for _, line := range plans.Lines(text, !options.IsDiff) {
		var heading []string
		if !line.InCode {
			heading = plans.HeadingPattern.FindStringSubmatch(line.Text)
		}
		if foldedLevel > 0 && !(heading != nil && len(heading[1]) <= foldedLevel) {
			continue
		}
		foldedLevel = 0
		if heading != nil && options.FoldedSections[strings.TrimSpace(line.Text)] {
			foldedLevel = len(heading[1])
		}
		if foldedItemIndent >= 0 && strings.TrimSpace(line.Text) != "" {
			if indentWidth(line.Text) > foldedItemIndent && heading == nil {
				continue
			}
			foldedItemIndent = -1
		}
		if !options.IsDiff && isTickedItem(line) && options.FoldedSections[strings.TrimSpace(line.Text)] {
			foldedItemIndent = indentWidth(line.Text)
		}
		visible = append(visible, visibleLine{line, heading != nil})
		lines = append(lines, line)
	}
	underTicked := plans.UnderTickedItemByLine(lines)
	nonBlank := 0
	texts := make([]string, len(visible))
	for i, line := range visible {
		texts[i] = line.Text
		if strings.TrimSpace(line.Text) != "" {
			nonBlank++
		}
	}
	// A table is a header row, its delimiter and the rows after them.
	tables := map[int]*tableGrid{}
	isTableRow := func(i int) bool { return i < len(visible) && !visible[i].InCode && plans.IsTableRow(visible[i].Text) }
	for start := 0; start < len(visible); start++ {
		if !isTableRow(start) || !isTableRow(start+1) || !plans.IsTableDelimiterRow(visible[start+1].Text) {
			continue
		}
		end := start + 2
		for isTableRow(end) {
			end++
		}
		if grid := newTableGrid(texts, start, end, options.Width); grid != nil {
			for index := start; index < end; index++ {
				tables[index] = grid
			}
		}
		start = end - 1
	}
	var codeRows map[int]codeRow
	if !options.IsDiff {
		// A diff's lines are coloured as added and removed instead.
		codeRows = highlightCodeBlocks(lines)
	}
	// A code block is laid out whole, as wide as its widest line, so that a wide pane centres it as one.
	codeBlockWidths := map[int]int{}
	// A box drawing, such as a table made of box characters, stays centred; other code keeps to the text.
	boxDrawingBlocks := map[int]bool{}
	for start := 0; !options.IsDiff && options.Width > 0 && start < len(lines); {
		end := codeBlockEnd(lines, start)
		if lines[start].InCode {
			width, hasBoxDrawing := 0, false
			for index := start; index < end; index++ {
				shown, _ := plans.StyleLine(lines[index].Text, true)
				if code, highlighted := codeRows[index]; highlighted {
					shown = code.text
				}
				width = max(width, DisplayWidth(shown))
				hasBoxDrawing = hasBoxDrawing || strings.ContainsFunc(shown, isBoxDrawing)
			}
			for index := start; index < end; index++ {
				codeBlockWidths[index] = min(width, options.Width-1)
				boxDrawingBlocks[index] = hasBoxDrawing
			}
		}
		start = end
	}
	if options.ChangeMarks != nil {
		for after, removed := range options.ChangeMarks.RemovedAfter {
			if options.FoldedChanges[changeFoldKey(rounds.LineChange{Kind: rounds.Removed, AfterLine: after})] {
				removed = removed[:1]
			}
			nonBlank += len(removed)
		}
	}
	render := RenderedPlan{NumberedItems: numberedItems, Selected: min(options.Selected, max(nonBlank-1, 0)), SourceLines: slices.Clone(texts)}
	var spans map[int][]plans.Span
	if options.IsDiff {
		spans = plans.ChangedSpansByLine(lines)
	}
	currentHeading := -1
	// addSelectableRow adds a line's row, then the pending requests about it and, when selected, the
	// placeholder for the comment being typed.
	addSelectableRow := func(row Row, item string) {
		render.NumberedItems = append(render.NumberedItems, item)
		if len(render.SelectableLines) == render.Selected || slices.Contains(options.Mentioned, len(render.SelectableLines)) {
			row.Attr |= Reverse
		}
		render.SelectableLineRows = append(render.SelectableLineRows, len(render.Rows))
		if options.Numbered {
			row.Label = "@" + strconv.Itoa(len(render.NumberedItems))
		}
		render.Rows = append(render.Rows, row)
		indent := strings.Repeat(" ", leadingSpaces(row.Text)+2)
		requests := options.RequestLinesByItem[item]
		if len(requests) == 0 {
			requests = options.RequestLinesByItem[plans.ShortQuote(item)]
		}
		for _, request := range requests {
			render.Rows = append(render.Rows, request.Rows(indent)...)
		}
		if len(render.SelectableLines) == render.Selected {
			// Its margin note carries the indent the comment is typed at.
			render.Rows = append(render.Rows, Row{Label: CommentDraftLabel, MarginNote: indent})
		}
	}
	removedAfter := func(item string) []string {
		if options.ChangeMarks == nil {
			return nil
		}
		return options.ChangeMarks.RemovedAfter[item]
	}
	addRemovedLine := func(removed string, row Row) {
		if render.RemovedLines == nil {
			render.RemovedLines = map[int]bool{}
		}
		render.RemovedLines[len(render.SelectableLines)] = true
		addSelectableRow(row, removed)
		render.Rows[render.SelectableLineRows[len(render.SelectableLineRows)-1]].ChangeBar = true
		render.HeadingOf = append(render.HeadingOf, currentHeading)
		render.SelectableLines = append(render.SelectableLines, removed)
		render.SourceLineOf = append(render.SourceLineOf, -1)
	}
	// addRemovedLines adds the lines removed after item. Table rows removed from grid, the table item is
	// a row of, are drawn as its rows, a border before each unless the first comes right after one;
	// and when drawsBottomBorder, its bottom border follows them. Table rows removed elsewhere get a grid of their own.
	addRemovedLines := func(item, indent string, grid *tableGrid, startsAfterBorder, drawsBottomBorder bool) {
		run := removedAfter(item)
		if len(run) > 0 && options.FoldedChanges[changeFoldKey(rounds.LineChange{Kind: rounds.Removed, AfterLine: item})] {
			if render.FoldedRemovedRuns == nil {
				render.FoldedRemovedRuns = map[int]string{}
			}
			render.FoldedRemovedRuns[len(render.SelectableLines)] = item
			removed := "‹ " + countPhrase(len(run), "line") + " removed ›"
			addRemovedLine(removed, Row{Text: indent + removed, Attr: Dim})
			run = nil
		}
		for i := 0; i < len(run); i++ {
			if !plans.IsTableRow(run[i]) {
				if drawsBottomBorder {
					render.Rows = append(render.Rows, grid.border("└", "┴", "┘"))
					drawsBottomBorder = false
				}
				addRemovedLine(run[i], lineRow(run[i], indent, Pair(ContradictedColor)|Strike))
				continue
			}
			end := i + 1
			for end < len(run) && plans.IsTableRow(run[end]) {
				end++
			}
			rowsGrid := grid
			if grid == nil {
				rowsGrid = newGridForRows("  "+strings.Repeat(" ", leadingSpaces(run[i])), run[i:end], options.Width)
			}
			if rowsGrid == nil {
				end = i + 1
				addRemovedLine(run[i], lineRow(run[i], indent, Pair(ContradictedColor)|Strike))
				continue
			}
			if grid == nil {
				render.Rows = append(render.Rows, rowsGrid.border("┌", "┬", "┐"))
			}
			for j, removed := range run[i:end] {
				if j > 0 || grid != nil && !startsAfterBorder {
					render.Rows = append(render.Rows, rowsGrid.border("├", "┼", "┤"))
				}
				addRemovedLine(removed, rowsGrid.row(removed, Pair(ContradictedColor)|Strike))
			}
			if grid == nil {
				render.Rows = append(render.Rows, rowsGrid.border("└", "┴", "┘"))
			}
			i = end - 1
		}
		if drawsBottomBorder {
			render.Rows = append(render.Rows, grid.border("└", "┴", "┘"))
		}
	}
	// Set when the lines removed after a table's header are drawn under its delimiter, so that its
	// first row needs a border too.
	firstRowNeedsBorder := false
	addRemovedLines("", "", nil, false, false)
	for index, line := range visible {
		source := line.Text
		if strings.TrimSpace(source) == "" {
			if last := len(render.Rows) - 1; last >= 0 && (render.Rows[last].Text != "" || render.Rows[last].Label == CommentDraftLabel) {
				render.Rows = append(render.Rows, Row{})
			}
			continue
		}
		grid := tables[index]
		if grid != nil && index == grid.start {
			render.Rows = append(render.Rows, grid.border("┌", "┬", "┐"))
		}
		if grid != nil && index == grid.delimiterRow {
			// The lines removed after the header are drawn under the delimiter, inside the grid.
			header := strings.TrimSpace(visible[grid.start].Text)
			last := index == grid.end-1
			if last && len(removedAfter(header)) == 0 {
				render.Rows = append(render.Rows, grid.border("└", "┴", "┘"))
				continue
			}
			render.Rows = append(render.Rows, grid.border("├", "┼", "┤"))
			addRemovedLines(header, "", grid, true, last)
			firstRowNeedsBorder = !last && len(removedAfter(header)) > 0
			continue
		}
		if grid != nil && (index > grid.delimiterRow+1 || firstRowNeedsBorder) {
			render.Rows = append(render.Rows, grid.border("├", "┼", "┤"))
		}
		firstRowNeedsBorder = false
		shown, style := plans.StyleLine(source, line.InCode)
		if underTicked[index] {
			style |= plans.Dim
		}
		code, highlighted := codeRows[index]
		if highlighted {
			shown, style = code.text, style&^plans.Dim
		}
		var tableLines []string
		var tableLinks [][]Link
		if grid != nil {
			tableLines, tableLinks = grid.rowLines(source)
			shown, style = tableLines[0], 0
			if index == grid.start {
				style = plans.Bold
			}
		}
		attr := styleAttr(style)
		if kind := strings.TrimLeft(source, "​"); options.IsDiff && line.InCode && (strings.HasPrefix(kind, "+") || strings.HasPrefix(kind, "-")) {
			// Green or red, every row it wraps onto too; dimmed where it has a pair, so the words
			// that changed stand out.
			attr = Pair(ContradictedColor)
			if strings.HasPrefix(kind, "+") {
				attr = Pair(AddedColor)
			}
			lineSpans, paired := spans[index]
			if paired {
				attr |= Dim
			}
			runes := []rune(shown)
			for _, span := range slices.Backward(lineSpans) {
				start, end := 2+span.Start, 2+span.End
				runes = slices.Concat(runes[:start], []rune(ChangedSpanStart), runes[start:end], []rune(ChangedSpanEnd), runes[end:])
			}
			shown = string(runes)
		}
		if options.PlainSubheadings && line.isHeading && !strings.HasPrefix(source, "# ") {
			shown, attr = "  "+shown, 0
		}
		item := strings.TrimSpace(source)
		changeBar := false
		if options.ChangeMarks != nil {
			old, changed := options.ChangeMarks.ChangedFrom[item]
			changeBar = changed || options.ChangeMarks.Added[item]
			if changed && grid == nil && !options.FoldedChanges[changeFoldKey(rounds.LineChange{Kind: rounds.Changed, New: item})] {
				shown = withChangedWords(shown, item, old, line.InCode)
			}
		}
		foldedItem := !options.IsDiff && isTickedItem(line.Line) && options.FoldedSections[item]
		folded := line.isHeading && options.FoldedSections[item] || foldedItem
		if line.isHeading && options.HeadingsWithoutUnderline[item] {
			attr &^= Underline
		}
		row := Row{Text: shown, Attr: attr, PrewrappedRows: tableLines, PrewrappedLinks: tableLinks, ChangeBar: changeBar, Colours: code.colours}
		if grid != nil {
			row.CentredWidth = DisplayWidth(shown)
		}
		if width, inBlock := codeBlockWidths[index]; inBlock {
			// Wrapped to the whole text area, not the reading column, as a table is.
			indent := strings.Repeat(" ", indentWidth(shown)+2)
			row.CentredWidth, row.CodeWithoutBoxDrawing = width, !boxDrawingBlocks[index]
			row.PrewrappedRows = slices.Clone(wrappedLineCache.Get(wrappedLineKey{text: shown, indent: indent, width: options.Width}, wrapLine).parts)
		}
		if grid == nil && !line.InCode {
			row.Links = findLinkSpans(shown, plans.MarkdownLinks(source))
		}
		if folded {
			row.MarginNote = "▶"
		}
		if foldedItem && options.Width > 0 {
			indent := strings.Repeat(" ", indentWidth(shown)+2)
			if parts := Wrap(shown, options.Width-2, indent); len(parts) > 1 {
				row.PrewrappedRows = []string{parts[0] + "…"}
			}
		}
		if !line.InCode && plans.CommitGraphRowPattern.MatchString(source) {
			hanging := "  " + changes.GraphContinuation(source)
			row.HangingIndent = &hanging
		}
		addSelectableRow(row, item)
		if line.isHeading {
			currentHeading = len(render.SelectableLines)
		}
		render.HeadingOf = append(render.HeadingOf, currentHeading)
		render.SelectableLines = append(render.SelectableLines, item)
		render.SourceLineOf = append(render.SourceLineOf, index)
		switch {
		case grid == nil:
			addRemovedLines(item, strings.Repeat(" ", leadingSpaces(shown)), nil, false, false)
		case index != grid.start:
			addRemovedLines(item, "", grid, false, index == grid.end-1)
		}
		if folded && !foldedItem {
			render.Rows = append(render.Rows, Row{})
		}
	}
	if count := len(render.SelectableLines); count > 0 && render.Selected >= count {
		// Lines removed after one folded away aren't shown.
		options.Selected = count - 1
		return RenderPlan(text, numberedItems, options)
	}
	return render
}

// codeBlockEnd is the index after the code block that starts at start, or start+1 when the line is not code:
// a block is its lines one after another in the source, in one language.
func codeBlockEnd(lines []plans.Line, start int) int {
	end := start + 1
	for lines[start].InCode && end < len(lines) && lines[end].InCode && lines[end].Language == lines[start].Language && lines[end].Start == lines[end-1].End {
		end++
	}
	return end
}

type codeRow struct {
	text    string
	colours []ColourSpan
}

// highlightCodeBlocks are the lines of code blocks in a language chroma knows, by their index in
// lines, coloured.
func highlightCodeBlocks(lines []plans.Line) map[int]codeRow {
	var rows map[int]codeRow
	for start := 0; start < len(lines); {
		end := codeBlockEnd(lines, start)
		if lines[start].InCode && lines[start].Language != "" {
			texts := make([]string, end-start)
			for i, line := range lines[start:end] {
				texts[i] = line.Text
			}
			if block, ok := highlightCode(lines[start].Language, texts); ok {
				if rows == nil {
					rows = map[int]codeRow{}
				}
				for i := range texts {
					rows[start+i] = codeRow{block.texts[i], block.colours[i]}
				}
			}
		}
		start = end
	}
	return rows
}

// planHeaderRows are the line above the plan, if it has anything to say: first leadingParts, then
// how many of the plan's Open questions are unanswered, how many comments on its lines the agent
// hasn't answered yet, and how to build it; on a second row what doesn't fit width on the first,
// cut where that doesn't fit either.
func planHeaderRows(planText string, underReview bool, requests []request, planItems []string, leadingParts []string, width int) []HeaderRow {
	counted := func(count int, noun string) []string {
		switch {
		case count == 0:
			return nil
		case count > 1:
			noun += "s"
		}
		return []string{strconv.Itoa(count) + " " + noun}
	}
	unanswered := 0
	if underReview {
		unanswered = plans.OpenQuestionCount(planText)
	}
	comments := 0
	for _, r := range requests {
		for item := range CommentByItem(r.text) {
			if slices.Contains(planItems, item) {
				comments++
				break
			}
		}
	}
	parts := slices.Concat(leadingParts, counted(unanswered, "unanswered question"), counted(comments, "open comment"))
	if underReview {
		parts = append(parts, "Ctrl+A to build")
	}
	if len(parts) == 0 {
		return nil
	}
	indent := strings.Repeat(" ", LabelGutterWidth)
	rows := []HeaderRow{{{indent + parts[0], Bold}}}
	for _, part := range parts[1:] {
		last := &rows[len(rows)-1][0]
		if DisplayWidth(last.Text+" · "+part) > width && len(rows) < 2 {
			rows = append(rows, HeaderRow{{indent + part, Bold}})
		} else {
			last.Text += " · " + part
		}
	}
	return rows
}

func isBoxDrawing(r rune) bool { return r >= '─' && r <= '╿' }

// tickedItemsOf are the ticked list items of a plan, by their text as RenderPlan selects them.
func tickedItemsOf(text string) map[string]bool {
	var ticked map[string]bool
	for _, line := range plans.Lines(text, true) {
		if isTickedItem(line) {
			if ticked == nil {
				ticked = map[string]bool{}
			}
			ticked[strings.TrimSpace(line.Text)] = true
		}
	}
	return ticked
}

// isTickedItem is whether line is a list item with its box ticked, which can be folded to its first row.
func isTickedItem(line plans.Line) bool {
	item := plans.ListItemPattern.FindStringSubmatch(line.Text)
	return !line.InCode && item != nil && strings.EqualFold(item[2], "x")
}

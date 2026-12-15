package ui

import (
	"slices"
	"strings"
	"unicode/utf8"

	"pitwall/internal/plans"
)

// tableGrid is how a Markdown table in a plan is drawn: a grid with box-drawing borders, each
// cell's text wrapped inside its column.
type tableGrid struct {
	// What every row starts with: the two columns a plan line is drawn in, and the source's own indent.
	indent       string
	columnCount  int
	widths       []int
	start, end   int
	delimiterRow int
}

// newTableGrid lays out the table in lines[start:end], whose second line is its delimiter row, to fit
// width columns, or at its cells' full width when width is 0. It is nil when the width can't give
// every cell three characters, and the table is then drawn as plain plan lines.
func newTableGrid(lines []string, start, end, width int) *tableGrid {
	rows := append(slices.Clone(lines[start:start+1]), lines[start+2:end]...)
	grid := layOutGrid("  "+strings.Repeat(" ", leadingSpaces(lines[start])), len(plans.TableCells(lines[start])), rows, width)
	if grid != nil {
		grid.start, grid.end, grid.delimiterRow = start, end, start+1
	}
	return grid
}

// newGridForRows lays out table rows drawn apart from their table, such as the rows removed from it, to
// fit width columns after indent; nil as newTableGrid is.
func newGridForRows(indent string, rows []string, width int) *tableGrid {
	columnCount := 0
	for _, row := range rows {
		columnCount = max(columnCount, len(plans.TableCells(row)))
	}
	return layOutGrid(indent, columnCount, rows, width)
}

func layOutGrid(indent string, columnCount int, rows []string, width int) *tableGrid {
	grid := &tableGrid{indent: indent, columnCount: columnCount, delimiterRow: -1}
	fullWidths, longestWord := make([]int, grid.columnCount), make([]int, grid.columnCount)
	for _, row := range rows {
		for i, cell := range grid.cells(row) {
			fullWidths[i] = max(fullWidths[i], DisplayWidth(cell), 1)
			for _, word := range strings.Fields(cell) {
				longestWord[i] = max(longestWord[i], DisplayWidth(word))
			}
		}
	}
	room := width - 1 - DisplayWidth(grid.indent) - (3*grid.columnCount + 1)
	switch {
	case width == 0 || sum(fullWidths) <= room:
		grid.widths = fullWidths
	case room < 3*grid.columnCount:
		return nil
	default:
		grid.widths = fitColumnWidths(fullWidths, longestWord, room)
	}
	return grid
}

// fitColumnWidths fits the columns into room: each gets its longest word, the widest giving way
// first when those don't fit, so a column of short words keeps them whole; and then what is left
// in proportion to how much more its text takes. A column gets at least three.
func fitColumnWidths(fullWidths, longestWord []int, room int) []int {
	widths := make([]int, len(fullWidths))
	for i := range widths {
		widths[i] = max(min(longestWord[i], fullWidths[i]), 3)
	}
	if sum(widths) > room {
		for sum(widths) > room {
			widths[slices.Index(widths, slices.Max(widths))]--
		}
		return widths
	}
	shortfall := make([]int, len(widths))
	for i := range widths {
		shortfall[i] = max(fullWidths[i]-widths[i], 0)
	}
	spare, totalShortfall := room-sum(widths), sum(shortfall)
	for i := range widths {
		widths[i] += spare * shortfall[i] / totalShortfall
	}
	for i := 0; sum(widths) < room && i < len(widths); i++ {
		if widths[i] < fullWidths[i] {
			widths[i]++
		}
	}
	return widths
}

func sum(numbers []int) int {
	total := 0
	for _, n := range numbers {
		total += n
	}
	return total
}

// cells are a row's cells, as many as the table's header has.
func (g *tableGrid) cells(source string) []string {
	cells := plans.TableCells(source)
	return append(cells, make([]string, max(g.columnCount-len(cells), 0))...)[:g.columnCount]
}

// rowLines are a table row as the grid's lines, as many as its tallest cell wraps onto, and the
// links on each.
func (g *tableGrid) rowLines(source string) ([]string, [][]Link) {
	var wrapped [][]string
	var wrappedCellLinks [][][]Link
	height := 1
	targets := plans.MarkdownLinks(source)
	for i, cell := range g.cells(source) {
		parts := wrapCell(cell, g.widths[i])
		cellLinks := findLinkSpans(cell, targets)
		targets = targets[len(cellLinks):]
		wrapped = append(wrapped, parts)
		wrappedCellLinks = append(wrappedCellLinks, wrappedLinks(cell, parts, "", cellLinks))
		height = max(height, len(parts))
	}
	lines, links := make([]string, height), make([][]Link, height)
	for line := range lines {
		var drawn strings.Builder
		drawn.WriteString(g.indent + "│")
		for i, parts := range wrapped {
			part := ""
			if line < len(parts) {
				part = parts[line]
				start := utf8.RuneCountInString(drawn.String()) + 1
				for _, link := range wrappedCellLinks[i][line] {
					links[line] = append(links[line], Link{start + link.Start, start + link.End, link.URL})
				}
			}
			drawn.WriteString(" " + part + strings.Repeat(" ", g.widths[i]-DisplayWidth(part)) + " │")
		}
		lines[line] = drawn.String()
	}
	return lines, links
}

// wrapCell wraps a cell's text to width between its words. A word wider than width starts a row of
// its own and is cut into rows of width, at the last hyphen that fits when there is one.
func wrapCell(text string, width int) []string {
	var rows []string
	row := ""
	for _, word := range strings.Fields(text) {
		switch {
		case row != "" && DisplayWidth(row)+1+DisplayWidth(word) <= width:
			row += " " + word
			continue
		case row != "":
			rows = append(rows, row)
		}
		for DisplayWidth(word) > width {
			runes := []rune(word)
			end, used := 0, 0
			for end < len(runes) && used+DisplayWidth(string(runes[end])) <= width {
				used += DisplayWidth(string(runes[end]))
				end++
			}
			end = max(end, 1)
			if hyphen := strings.LastIndex(string(runes[:end]), "-"); hyphen > 0 && end < len(runes) {
				end = utf8.RuneCountInString(string(runes[:end])[:hyphen]) + 1
			}
			rows = append(rows, string(runes[:end]))
			word = string(runes[end:])
		}
		row = word
	}
	if row != "" || len(rows) == 0 {
		rows = append(rows, row)
	}
	return rows
}

// border is a border line of the grid: its top with ┌ ┬ ┐, a line between rows with ├ ┼ ┤, its bottom with └ ┴ ┘.
func (g *tableGrid) border(left, middle, right string) Row {
	segments := make([]string, len(g.widths))
	for i, width := range g.widths {
		segments[i] = strings.Repeat("─", width+2)
	}
	text := g.indent + left + strings.Join(segments, middle) + right
	// Laid out already, as the grid is wider than the text's column on a wide pane.
	return Row{Text: text, Attr: Dim, PrewrappedRows: []string{text}, CentredWidth: DisplayWidth(text)}
}

// row is a table row drawn as a row of the grid, in attr.
func (g *tableGrid) row(source string, attr Attr) Row {
	lines, links := g.rowLines(source)
	return Row{Text: lines[0], Attr: attr, PrewrappedRows: lines, PrewrappedLinks: links, CentredWidth: DisplayWidth(lines[0])}
}

// markChangedCells marks, in a table row's old and new text drawn by the grid, the words where each
// cell differs from its pair, or the whole cell when they share too little; rows a cell wraps in are left unmarked.
func (g *tableGrid) markChangedCells(oldRow, newRow *Row, oldSource, newSource string) {
	if len(oldRow.PrewrappedRows) != 1 || len(newRow.PrewrappedRows) != 1 {
		return
	}
	oldCells, newCells := g.cells(oldSource), g.cells(newSource)
	oldText, newText := oldRow.PrewrappedRows[0], newRow.PrewrappedRows[0]
	for i := len(oldCells) - 1; i >= 0; i-- {
		oldCell, newCell := strings.Join(strings.Fields(oldCells[i]), " "), strings.Join(strings.Fields(newCells[i]), " ")
		if oldCell == newCell {
			continue
		}
		oldSpans, newSpans, ok := plans.ChangedSpans(oldCell, newCell)
		if !ok {
			oldSpans, newSpans = []plans.Span{{End: utf8.RuneCountInString(oldCell)}}, []plans.Span{{End: utf8.RuneCountInString(newCell)}}
		}
		oldText = withSpansMarked(oldText, oldSpans, g.cellStart(oldCells, i))
		newText = withSpansMarked(newText, newSpans, g.cellStart(newCells, i))
	}
	oldRow.Text, oldRow.PrewrappedRows = oldText, []string{oldText}
	newRow.Text, newRow.PrewrappedRows = newText, []string{newText}
}

// cellStart is the character cell i's text starts at in a row of cells drawn on one line.
func (g *tableGrid) cellStart(cells []string, i int) int {
	start := utf8.RuneCountInString(g.indent+"│") + 1
	for j, cell := range cells[:i] {
		cell = strings.Join(strings.Fields(cell), " ")
		start += utf8.RuneCountInString(cell) + g.widths[j] - DisplayWidth(cell) + 3
	}
	return start
}

package ui

import (
	"fmt"
	"strings"
)

// Narrower than this, the input box drops its sides so the text keeps the width, as on a phone.
const inputBoxMinWidthForSides = 40

// InputBox is the rounded box the draft is typed in: its title says where Enter sends it, its glyph
// what kind of text it is (❯ a request, @ a comment on a line, ? an answer, none for a command, whose
// / stands in its place), its placeholder what can be typed while it is empty, and its hints the keys
// for it now, on its bottom border. Focused is whether it has focus; it is dim otherwise.
type InputBox struct {
	Title, Glyph, Placeholder, Hints string
	Focused                          bool
}

func (b InputBox) hasSides(width int) bool { return width >= inputBoxMinWidthForSides }

func (b InputBox) textLeft(width int) int {
	left := 0
	if b.hasSides(width) {
		left = 2
	}
	if b.Glyph != "" {
		left += 2
	}
	return left
}

// TextWidth is how many columns of the draft a row of the box width wide holds.
func (b InputBox) TextWidth(width int) int {
	right := 0
	if b.hasSides(width) {
		right = 2
	}
	return max(width-b.textLeft(width)-right, 1)
}

// BorderAttr is how the box's border is drawn.
func (b InputBox) BorderAttr() Attr {
	if b.Focused {
		return 0
	}
	return Dim
}

// InputBoxRows are the box drawn width columns wide around draft, at most height rows high: its
// draft rows scrolled to keep the cursor's in sight, with how many more there are above and below on
// its borders. CursorY and CursorX are where in the rows the cursor goes.
func InputBoxRows(b InputBox, draft string, cursor, width, height int) (rows []BoxRow, cursorY, cursorX int) {
	runes := []rune(draft)
	textWidth := b.TextWidth(width)
	spans := DraftRows(runes, textWidth)
	cursorRow := CursorRow(spans, cursor)
	shown := max(height-2, 1)
	first := max(cursorRow-shown+1, 0)
	last := min(first+shown, len(spans))
	above, below := first, len(spans)-last

	sides := b.hasSides(width)
	border := func(left, right, label, hint string) BoxRow {
		if !sides {
			left, right = "", ""
		}
		room := width - DisplayWidth(left) - DisplayWidth(right)
		if label != "" {
			label = "─ " + label + " "
		}
		if hint != "" {
			hint = " " + hint + " ─"
		}
		if DisplayWidth(label)+DisplayWidth(hint) > room {
			hint = ""
		}
		if DisplayWidth(label) > room {
			label = cutToWidth(label, room-1) + "…"
		}
		return BoxRow{left + label + strings.Repeat("─", max(room-DisplayWidth(label)-DisplayWidth(hint), 0)) + hint + right, b.BorderAttr()}
	}
	more := func(arrow string, count int) string {
		if count == 0 {
			return ""
		}
		return fmt.Sprintf("%s %d more", arrow, count)
	}
	rows = append(rows, border("╭", "╮", b.Title, more("↑", above)))
	glyph := ""
	if b.Glyph != "" {
		glyph = b.Glyph + " "
	}
	content := func(lead, text string, attr Attr) BoxRow {
		text = cutToWidth(strings.TrimRight(text, " "), textWidth)
		if sides {
			return BoxRow{"│ " + leftJustify(lead+text, width-4) + " │", attr}
		}
		return BoxRow{lead + text, attr}
	}
	if draft == "" {
		rows = append(rows, content(glyph, b.Placeholder, Dim))
	}
	for i := first; i < last && draft != ""; i++ {
		lead := strings.Repeat(" ", len([]rune(glyph)))
		if i == 0 {
			lead = glyph
		}
		rows = append(rows, content(lead, string(runes[spans[i][0]:spans[i][1]]), 0))
	}
	rows = append(rows, border("╰", "╯", more("↓", below), b.Hints))
	cursorY = 1 + cursorRow - first
	cursorX = b.textLeft(width) + DisplayWidth(string(runes[spans[cursorRow][0]:min(cursor, len(runes))]))
	return rows, cursorY, cursorX
}

// inputBox is the box the draft is typed in now: under the selected line when inline, else at the
// bottom.
func (m *Model) inputBox(f *frame, inline bool) InputBox {
	agentName := m.agent.AgentName()
	draft := m.line.Draft
	box := InputBox{Title: agentName, Glyph: "❯", Placeholder: "request · / command · @N a line"}
	if draft != "" {
		box.Hints = "⇧⏎ new line · ⏎ send"
	}
	answer := m.answerBox
	if !m.answerBoxHidden {
		answer = AnswerBoxAtCursor(m.line, f.numberedItems, f.openQuestions, m.answerBox)
	}
	switch {
	case inline:
		box.Title, box.Glyph = "Comment on "+strings.TrimPrefix(m.selectedLineReference(f), "@file "), "@"
		// A draft that starts with @ puts its own @ in the glyph's column, as a command's / does.
		if strings.HasPrefix(draft, "@") {
			box.Glyph = ""
		}
	case strings.HasPrefix(draft, "/"):
		box.Title, box.Glyph, box.Hints = "Command", "", "Tab completes · ⏎ runs"
	case answer != nil:
		box.Title, box.Glyph, box.Hints = "Answer: "+answer.Question, "?", "⏎ send · Esc hides"
	case referencePattern.MatchString(draft) && strings.HasPrefix(draft, "@"):
		box.Title = "Comment on " + referencePattern.FindString(draft)
	case m.fileListFocused && f.shownFile != nil && draft != "":
		box.Title = "Comment on " + strings.TrimSpace(strings.SplitN(m.changesReference(f), " ", 2)[1])
	case m.wholeDocumentReference() != "" && draft != "":
		box.Title = "Comment on " + strings.SplitN(m.wholeDocumentReference(), " ", 2)[1]
	}
	box.Focused = draft != "" && !m.tabsFocused && !f.typingInDraft && !m.keysGoToClaude()
	return box
}

func drawInputBoxSides(screen *Screen, y, x, width int, attr Attr) {
	screen.AddStr(y, x, "│", attr)
	screen.AddStr(y, x+width-1, "│", attr)
}

// cutToWidth is text cut to at most width columns.
func cutToWidth(text string, width int) string {
	runes := []rune(text)
	for len(runes) > 0 && DisplayWidth(string(runes)) > width {
		runes = runes[:len(runes)-1]
	}
	return string(runes)
}

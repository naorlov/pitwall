package ui

import "pitwall/internal/changes"

// tabHasListBeside is whether the tab shown has a list to show beside its text.
func (m *Model) tabHasListBeside() bool {
	f := &m.frame
	if m.tab == "Changes" {
		return f.shownFile != nil && m.openedChange == nil
	}
	return f.planListAvailable
}

// toggleListBeside hides the list beside the text, the focus going back to the text, or shows it with the
// focus in it: beside the text on a pane wide enough to show it there unasked, else in its place.
func (m *Model) toggleListBeside() {
	f := &m.frame
	if f.left > 0 || f.fileListCoversBody || f.planListCoversBody {
		if f.left > 0 {
			m.setSplitView(m.tab, false)
		}
		m.fileListFocused, m.planListFocused = false, false
		return
	}
	if changes.ListBesideDiff(UsableWidth(m.width)) {
		m.setSplitView(m.tab, true)
	}
	if m.tabHasListBeside() {
		m.fileListFocused, m.planListFocused = m.tab == "Changes", m.tab != "Changes"
	}
}

// focusListKey is the key that takes the focus to the list beside the text: Esc while it shows, else Ctrl+B.
func (m *Model) focusListKey(f *frame) string {
	if f.left > 0 {
		return "Esc"
	}
	return "Ctrl+B"
}

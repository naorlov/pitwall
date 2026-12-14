package ui

import (
	"strings"
	"time"
)

// tabJumpLetters are the letters that, with Alt or Ctrl+Shift, go straight to each tab.
var tabJumpLetters = map[string]string{"Status": "s", "Replies": "r", "Plan": "p", "Artifacts": "a", "Widgets": "w", "Changes": "c", "Later": "l", "Claude": "k"}

// After this many jumps the pane stops suggesting them.
const tabJumpsBeforeHintStops = 5

const footerNoteDuration = 3 * time.Second

// tabForJumpKey is the tab key goes straight to, or "".
func tabForJumpKey(key Key) string {
	for tab, letter := range tabJumpLetters {
		if key.Is("alt+"+letter, "ctrl+shift+"+letter) {
			return tab
		}
	}
	return ""
}

// tabJumpKey is the key that goes straight to tab, as the footer names it.
func tabJumpKey(tab string) string { return "Alt+" + strings.ToUpper(tabJumpLetters[tab]) }

// jumpToTab goes to tab, or back to the tab before it when it is the tab shown.
func (m *Model) jumpToTab(tab string) {
	if tab == m.tab {
		tab = m.previousTab
	}
	if tab == "" || tab == m.tab || tab == "Claude" && m.claude == nil {
		return
	}
	m.setTab(tab)
	if m.tabJumps < tabJumpsBeforeHintStops {
		m.tabJumps++
		m.saveSetting(func(saved *settings) { saved.TabJumps = m.tabJumps })
	}
}

// afterTabChange keeps fromTab for a jump back, and, while jumps are still new, suggests one when the
// tab was reached by Ctrl+T, Ctrl+Shift+T, a click or Esc.
func (m *Model) afterTabChange(fromTab string, suggestJumpKey bool) {
	if m.tab == fromTab {
		return
	}
	m.previousTab = fromTab
	if suggestJumpKey && m.tabJumps < tabJumpsBeforeHintStops {
		m.footerNote, m.footerNoteUntil = tabJumpKey(m.tab)+" goes straight here", m.now().Add(footerNoteDuration)
	}
}

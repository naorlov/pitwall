package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Headless is the pane drawn without a terminal, for `pitwall screen`: given a size and keys, never
// started with Init, so no Google Doc is synced and no tick, bell or clipboard write is sent.
type Headless struct{ m *Model }

func NewHeadless(statusFile string, width, height int) *Headless {
	m := New(statusFile)
	m.headless = true
	m.notifyLevel = "off"
	m.Update(tea.WindowSizeMsg{Width: width, Height: height})
	return &Headless{m}
}

// ShowTab shows the tab named, in any case, as a click on it would; false for no such tab.
func (h *Headless) ShowTab(name string) bool {
	for _, tab := range Tabs {
		if strings.EqualFold(tab, name) {
			h.m.setTab(tab)
			return true
		}
	}
	return false
}

// Press presses keys named as tmux names them, M-p, C-b, S-Down, Enter, or as Rex does, alt+p, ctrl+b,
// shift+down, enter; a name that is no key is typed. Each key waits for the screen to settle.
func (h *Headless) Press(names []string, timeout time.Duration) error {
	for _, name := range names {
		msgs, err := decodeTyping(bytesOfKey(tmuxKeyName(name)))
		if err != nil {
			return fmt.Errorf("key %q: %w", name, err)
		}
		for _, msg := range msgs {
			h.m.Update(msg)
		}
		h.Settle(timeout)
	}
	return nil
}

// Settle draws the pane until what it reads in the background, such as the changes and each widget's
// first run, has come in: the screen unchanged for a while, and every widget run, or until timeout has passed.
func (h *Headless) Settle(timeout time.Duration) {
	const quiet = 300 * time.Millisecond
	deadline := time.Now().Add(timeout)
	last, since := "", time.Now()
	for time.Now().Before(deadline) {
		text := h.Text()
		if text != last {
			last, since = text, time.Now()
		} else if time.Since(since) >= quiet && h.everyWidgetHasRun() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (h *Headless) everyWidgetHasRun() bool {
	for _, w := range h.m.frame.widgets {
		if h.m.frame.widgetStates[w.Name].Last == nil {
			return false
		}
	}
	return true
}

// Text is the screen as plain text, each row without the spaces that end it.
func (h *Headless) Text() string {
	h.m.render()
	screen := h.m.frame.screen
	rows := make([]string, screen.Height)
	for y := range rows {
		rows[y] = strings.TrimRight(screen.Text(y), " ")
	}
	return strings.Join(rows, "\n")
}

// ANSI is the screen as the terminal would draw it, with its colours.
func (h *Headless) ANSI() string {
	h.m.render()
	return h.m.frame.screen.Render()
}

var rexKeyNames = map[string]string{
	"enter": "Enter", "return": "Enter", "esc": "Escape", "escape": "Escape", "backspace": "BSpace", "tab": "Tab",
	"space": "Space", "up": "Up", "down": "Down", "left": "Left", "right": "Right", "home": "Home", "end": "End",
	"delete": "DC", "pageup": "PageUp", "pagedown": "PageDown",
}

// tmuxKeyName is a key named as Rex names it, such as ctrl+b or down, as tmux names it, C-b or Down;
// any other name as it is.
func tmuxKeyName(name string) string {
	parts := strings.Split(name, "+")
	base := parts[len(parts)-1]
	if tmux, ok := rexKeyNames[strings.ToLower(base)]; ok {
		base = tmux
	} else if len(parts) == 1 || len([]rune(base)) != 1 {
		return name
	}
	held := map[string]bool{}
	for _, modifier := range parts[:len(parts)-1] {
		switch strings.ToLower(modifier) {
		case "ctrl", "control":
			held["C-"] = true
		case "alt", "option", "meta":
			held["M-"] = true
		case "shift":
			held["S-"] = true
		default:
			return name
		}
	}
	if len(held) == 1 && held["S-"] && len([]rune(base)) == 1 {
		return strings.ToUpper(base)
	}
	prefix := ""
	for _, modifier := range []string{"C-", "M-", "S-"} {
		if held[modifier] {
			prefix += modifier
		}
	}
	return prefix + base
}

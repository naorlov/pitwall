package ui

import (
	"os"
	"testing"
)

func TestKeysNamedAsRexNamesThemAreTheKeysTmuxNames(t *testing.T) {
	for rex, tmux := range map[string]string{
		"alt+p": "M-p", "ctrl+b": "C-b", "shift+down": "S-Down", "ctrl+shift+t": "C-S-t", "enter": "Enter",
		"esc": "Escape", "shift+g": "G", "M-p": "M-p", "Down": "Down", "hello": "hello", "a+b": "a+b",
	} {
		if got := tmuxKeyName(rex); got != tmux {
			t.Errorf("%s is %s, not %s", rex, got, tmux)
		}
	}
}

func TestAHeadlessPaneSendsNothingTypedOnEnter(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.Open()
	p.model.headless = true
	p.Type("a request")
	p.Press("Enter")
	if inbox, _ := os.ReadFile(p.SessionFile(".inbox")); len(inbox) > 0 {
		t.Errorf("queued: %q", inbox)
	}
}

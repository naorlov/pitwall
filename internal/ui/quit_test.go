package ui

import (
	"strings"
	"testing"
)

func TestCtrlDOnAnEmptyLineQuits(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.Open()
	p.Type("x")
	p.Press("C-d")
	if p.model.quitting {
		t.Fatal("Ctrl+D with text on the line quit")
	}
	p.Press("BSpace", "C-d")
	if !p.model.quitting {
		t.Fatal("Ctrl+D on an empty line didn't quit")
	}
}

func TestExitQuits(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.Open()
	p.Type("/exit")
	p.Press("Enter")
	if !p.model.quitting {
		t.Fatal("/exit didn't quit")
	}
}

func TestCtrlDTwiceEndsTheClaudeThePaneStarted(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.OpenWithClaude("sleep 30")
	p.Press("C-d")
	if p.model.quitting {
		t.Fatal("one Ctrl+D ended Claude")
	}
	p.WaitFor(func(text string) bool { return strings.Contains(text, "Ctrl+D again ends Claude") })
	p.Press("C-c")
	if p.model.quitting {
		t.Fatal("Ctrl+C after Ctrl+D ended Claude")
	}
	p.Press("C-d", "C-d")
	if !p.model.quitting {
		t.Fatal("Ctrl+D twice didn't end Claude")
	}
}

func TestSessionIDShowsAndCopiesTheSessionsID(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.Open()
	p.Type("/session-id")
	p.Press("Enter")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, p.session) && strings.Contains(text, "copied 1 line")
	})
}

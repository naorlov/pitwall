package ui

import (
	"strings"
	"testing"
	"time"
)

func TestTabLetterWithAltOrCtrlShiftJumpsToTabAndPressedAgainJumpsBack(t *testing.T) {
	p := paneWithChanges(t)
	tabIs := func(tab string) func(string) bool { return func(string) bool { return p.model.tab == tab } }
	p.Press("M-s")
	p.WaitFor(tabIs("Status"))
	p.Press("M-s")
	p.WaitFor(tabIs("Changes"))
	p.Press("C-S-l")
	p.WaitFor(contains("Ctrl+A to a plan draft"))
	// The Later tab's editor has the keys, and lets the jump through.
	p.Press("M-p")
	p.WaitFor(tabIs("Plan"))
	p.Type("half a request")
	p.Press("M-c")
	p.WaitFor(tabIs("Changes"))
	if p.AttrOf(0, "Later")&Underline == 0 {
		t.Fatal("the letter that jumps to the Later tab isn't underlined")
	}
}

func TestCtrlTOrClickToATabShowsItsAltKeyInTheFooterUntilFiveJumps(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("C-t")
	p.WaitFor(contains("Alt+C goes straight here"))
	p.Press("Down")
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "goes straight here") })
	p.Press("C-S-t")
	p.WaitFor(contains("Alt+P goes straight here"))
	p.Advance(4 * time.Second)
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "goes straight here") })
	for range tabJumpsBeforeHintStops {
		p.Press("M-c")
	}
	if saved := readSettings(p.model.settingsFile).TabJumps; saved != tabJumpsBeforeHintStops {
		t.Fatalf("saved %d jumps", saved)
	}
	p.Press("C-t")
	if text := p.Text(); strings.Contains(text, "goes straight here") {
		t.Fatalf("the hint still shows after %d jumps:\n%s", tabJumpsBeforeHintStops, text)
	}
}

func TestLeftFoldsTheDiffBesideTheFileListRatherThanGoingToTheList(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(2, "")
	p.sessionWithChanges("Add the parser")
	t.Setenv("PITWALL_DIFF", "wide")
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("notes.md · new", "+three"))
	p.Press("Down", "Left")
	p.WaitFor(func(text string) bool {
		return !strings.Contains(text, "+three") && !strings.Contains(text, "↑↓ file or folder")
	})
	p.Press("Right")
	p.WaitFor(contains("+three"))
}

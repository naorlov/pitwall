package ui

import "testing"

func TestTheTerminalTabIsRenamedOnlyWhenTheSessionTitleChanges(t *testing.T) {
	m := &Model{}
	if m.nameTerminalTab() != nil {
		t.Fatal("named the tab with no title")
	}
	m.title = "Fix the build"
	if m.nameTerminalTab() == nil {
		t.Fatal("didn't name the tab after a new title")
	}
	if m.nameTerminalTab() != nil {
		t.Fatal("named the tab again with the same title")
	}
	m.title = "Ship it"
	if m.nameTerminalTab() == nil {
		t.Fatal("didn't name the tab after a rename")
	}
}

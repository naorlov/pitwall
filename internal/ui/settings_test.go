package ui

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSlashSplitInOneTabLeavesTheListBesideTheOthersToTheWidth(t *testing.T) {
	p := paneWithChanges(t)
	p.WaitFor(showsButNot([]string{"+three"}, "notes.md · new"))
	p.Type("/split")
	p.Press("Enter")
	p.WaitFor(contains("+three", "notes.md · new"))
	if beside := p.model.splitViewIn("Changes"); beside == nil || !*beside {
		t.Fatalf("Changes keeps %v", beside)
	}
	for _, tab := range []string{"Plan", "Artifacts"} {
		if beside := p.model.splitViewIn(tab); beside != nil {
			t.Fatalf("%s took Changes' choice: %v", tab, *beside)
		}
	}
	if saved := readSettings(p.model.settingsFile).SplitView; len(saved) != 1 || !saved["Changes"] {
		t.Fatalf("saved %v", saved)
	}
}

func TestTheListBesideEachTabIsKeptAcrossAReload(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(2, "")
	p.Open()
	p.model.setSplitView("Plan", false)
	p.model.setSplitView("Changes", true)
	p.model.reload()
	// The reload state alone brings them back.
	os.Remove(p.model.settingsFile)
	t.Setenv(reloadStateVariable, p.model.reloadStateJSON)
	restored := New(p.StatusFile())
	if plan, changes, artifacts := restored.splitViewIn("Plan"), restored.splitViewIn("Changes"), restored.splitViewIn("Artifacts"); plan == nil || *plan || changes == nil || !*changes || artifacts != nil {
		t.Fatalf("restored %v", restored.splitView)
	}
}

func TestThePaneStartsWithTheListsBesideThatTheSettingsFileKeeps(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(2, "")
	p.sessionWithChanges("Add the parser")
	p.Write(filepath.Join(p.home, ".local/state/pitwall/settings.json"), `{"split_view":{"Changes":true,"Plan":false}}`)
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("+three", "notes.md · new"))
	if plan := p.model.splitViewIn("Plan"); plan == nil || *plan {
		t.Fatalf("Plan starts with %v", plan)
	}
	p.Press("C-b")
	p.WaitFor(showsButNot([]string{"+three"}, "notes.md · new"))
	data, _ := os.ReadFile(filepath.Join(p.home, ".local/state/pitwall/settings.json"))
	if saved := readSettings(p.model.settingsFile).SplitView; saved["Changes"] || saved["Plan"] || len(saved) != 2 {
		t.Fatalf("saved %s", data)
	}
}

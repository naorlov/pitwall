package ui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"pitwall/internal/gdoc"
)

func TestTheLineAboveADocsArtifactSaysItsModeWhoEditedItAndWhatWentWrong(t *testing.T) {
	file := filepath.Join(t.TempDir(), "gdoc-notes.md")
	os.WriteFile(file, []byte("Notes\n"), 0o644)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	gdoc.WriteState(file, gdoc.DocState{ID: "doc1", Mode: gdoc.ModePropose, LastEditor: "Bo", CheckedAt: now.Add(-3 * time.Second),
		Proposals: []gdoc.Proposal{{CommentID: "c1"}}, Comments: []gdoc.DocComment{{Author: "Bo", Quoted: "Notes", Content: "Why?"}}})
	want := []string{"Google Doc, propose mode", "edited by Bo", "1 proposal pending", "1 comment on the Doc: /gdoc-comments", "read 3s ago"}
	if got := gdocHeaderParts(file, now); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	docState, _ := gdoc.ReadState(file)
	docState.Error = "not signed in to Google: run pitwall gdoc login"
	gdoc.WriteState(file, docState)
	if got := gdocHeaderParts(file, now); got[len(got)-1] != "not synced: not signed in to Google: run pitwall gdoc login" {
		t.Errorf("got %q", got)
	}
}

func TestTheDocCommandsAreOfferedOnADocsArtifactAndGdocAnywhere(t *testing.T) {
	names := func(c CommandContext) []string {
		var found []string
		for _, command := range SlashCommands(c) {
			found = append(found, command.Name)
		}
		return found
	}
	if got := names(CommandContext{}); !slices.Contains(got, "/gdoc") || slices.Contains(got, "/gdoc-mode") {
		t.Errorf("elsewhere: %q", got)
	}
	if got := names(CommandContext{GdocShown: true}); !slices.Contains(got, "/gdoc-mode") || !slices.Contains(got, "/gdoc-comments") {
		t.Errorf("on a Doc: %q", got)
	}
	if arguments, _ := CommandArguments(CommandContext{GdocShown: true}, "/gdoc-mode"); len(arguments) != 2 {
		t.Errorf("modes %v", arguments)
	}
}

func TestADocOfSeveralTabsIsOneEntryInTheListItsTabsUnderItWhenUnfolded(t *testing.T) {
	dir := t.TempDir()
	var files []string
	for i, name := range []string{"gdoc-notes--intro", "gdoc-notes--plans", "plain"} {
		file := filepath.Join(dir, name+".md")
		os.WriteFile(file, []byte("Text\n"), 0o644)
		if i < 2 {
			gdoc.WriteState(file, gdoc.DocState{ID: "doc1", TabID: name, TabIndex: i})
		}
		files = append(files, file)
	}
	m := &Model{}
	if got, want := m.artifactListEntries(files), []string{gdocEntryPrefix + "doc1", files[2]}; !slices.Equal(got, want) {
		t.Errorf("folded: %q, want %q", got, want)
	}
	m.setGdocUnfolded("doc1", true)
	if got, want := m.artifactListEntries(files), []string{gdocEntryPrefix + "doc1", files[0], files[1], files[2]}; !slices.Equal(got, want) {
		t.Errorf("unfolded: %q, want %q", got, want)
	}
	m.setGdocUnfolded("doc1", false)
	m.chosenArtifact = files[1]
	if got := m.artifactListEntries(files); !slices.Contains(got, files[1]) {
		t.Errorf("the tab picked is hidden: %q", got)
	}
}

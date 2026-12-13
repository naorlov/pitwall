package ui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"pitwall/internal/later"
	"pitwall/internal/state"
	"pitwall/internal/statesync"
)

// laterDirOf is the Later list of the repo or directory at dir.
func (p *testPane) laterDirOf(dir string) string {
	return filepath.Join(p.home, ".local", "state", "pitwall", state.ProjectName(dir), "later")
}

// laterDirOfSessionIn writes a transcript that has the session work in directory, and returns the Later
// list it keeps ideas in.
func (p *testPane) laterDirOfSessionIn(directory string) string {
	p.t.Helper()
	record, _ := json.Marshal(map[string]any{"cwd": directory, "timestamp": "2026-12-07T10:00:00Z"})
	if err := os.MkdirAll(directory, 0o755); err != nil {
		p.t.Fatal(err)
	}
	p.Write(p.Transcript("p"), string(record)+"\n")
	return p.laterDirOf(directory)
}

// writeIdeas writes ideas into the Later list at later as files of their own, a day apart, so they
// list in this order, and returns the files.
func (p *testPane) writeIdeas(later string, ideas ...string) []string {
	var files []string
	for n, idea := range ideas {
		file := filepath.Join(later, fmt.Sprintf("2026-12-0%d-100000.md", n+1))
		p.Write(file, idea)
		files = append(files, file)
	}
	return files
}

// ideaFiles are the files of the ideas in the Later list at later.
func ideaFiles(later string) []string {
	files, _ := filepath.Glob(filepath.Join(later, "*.md"))
	return files
}

func (p *testPane) openLaterTab() {
	p.Press("C-t", "C-t", "C-t")
	p.WaitFor(contains("Ctrl+A to a plan draft"))
}

// paneWithIdeas is a pane on a session working in a directory whose Later list holds ideas, and
// that list and the ideas' files.
func paneWithIdeas(t *testing.T, ideas ...string) (*testPane, string, []string) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	later := p.laterDirOfSessionIn(filepath.Join(p.scratchDir, "work"))
	files := p.writeIdeas(later, ideas...)
	p.Open()
	p.openLaterTab()
	return p, later, files
}

func TestTheLaterTabShowsAReposIdeasFromAnyOfItsWorktreesAsBulletsWithTheirDetailsUnderThem(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	repo := filepath.Join(p.scratchDir, "repo")
	p.Write(filepath.Join(repo, ".keep"), "")
	git(t, repo, "init", "-q")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "Start")
	git(t, repo, "worktree", "add", "-q", filepath.Join(p.scratchDir, "worktree"))
	// Keyed by the main worktree, so a session in another worktree of the repo sees the same list.
	p.laterDirOfSessionIn(filepath.Join(p.scratchDir, "worktree"))
	files := p.writeIdeas(p.laterDirOf(repo), "# First idea\n\nWith its details\n", "Second idea\n")
	p.Write(later.UnfoldedIdeasFile(p.laterDirOf(repo)), filepath.Base(files[0])+"\n")
	p.Open()
	p.openLaterTab()
	var rows []string
	for _, row := range strings.Split(p.WaitFor(contains("Second idea")), "\n") {
		rows = append(rows, strings.TrimSpace(row))
	}
	// Its row ends in the ▼ of an idea whose details show.
	first := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "• First idea") })
	if first < 0 || !slices.Equal(rows[first+1:first+4], []string{"", "With its details", "• Second idea"}) {
		t.Fatalf("the ideas aren't listed with their details:\n%s", strings.Join(rows, "\n"))
	}
}

func TestTypingInTheLaterTabAddsAnIdeaAndAnEditRewritesOnlyItsOwnFile(t *testing.T) {
	p, later, files := paneWithIdeas(t, "# First idea\n\nWith its details\n", "Second idea\n")
	p.Type("Third idea")
	p.WaitFor(func(string) bool {
		return slices.ContainsFunc(ideaFiles(later), func(file string) bool {
			return !slices.Contains(files, file) && p.Read(file) == "Third idea\n"
		})
	})
	p.Press("Up", "End")
	p.Type(" edited")
	p.WaitFor(func(string) bool { return p.Read(files[1]) == "Second idea edited\n" })
	if p.Read(files[0]) != "# First idea\n\nWith its details\n" || len(ideaFiles(later)) != 3 {
		t.Fatal("an edit touched another idea's file")
	}
	if exists(p.SessionFile(".inbox")) {
		t.Fatal("typing an idea sent a request")
	}
}

func TestEmptyingAnIdeasLineMovesItToDroppedAndOneAnAgentAddsShowsInTheOpenTab(t *testing.T) {
	p, later, files := paneWithIdeas(t, "First idea\n", "Second idea\n")
	p.WaitFor(contains("Second idea"))
	p.Press("Up", "Home", "C-k")
	p.WaitFor(func(string) bool { return !exists(files[1]) })
	if p.Read(filepath.Join(later, "dropped", filepath.Base(files[1]))) != "Second idea\n" || p.Read(files[0]) != "First idea\n" {
		t.Fatal("the emptied idea isn't in dropped, or the other one changed")
	}
	p.Write(filepath.Join(later, "2026-12-09-100000.md"), "From the agent\n")
	p.WaitFor(contains("• From the agent"))
}

func TestTheWheelScrollsTheLaterTabUntilTheCaretMoves(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	later := p.laterDirOfSessionIn(filepath.Join(p.scratchDir, "work"))
	for n := 1; n <= 20; n++ {
		p.Write(filepath.Join(later, fmt.Sprintf("2026-12-01-1000%02d.md", n)), fmt.Sprintf("Idea %02d\n", n))
	}
	p.Open()
	p.openLaterTab()
	p.WaitFor(showsButNot([]string{"• Idea 20"}, "Idea 01"))
	for range 8 {
		p.Type(wheelUp)
	}
	p.WaitFor(contains("• Idea 01"))
	p.Type("x")
	p.WaitFor(showsButNot([]string{"• x"}, "Idea 01"))
}

func TestAnIdeaTypedAndErasedLeavesNoFile(t *testing.T) {
	p, later, files := paneWithIdeas(t, "First idea\n")
	p.Type("x")
	p.WaitFor(func(string) bool { return len(ideaFiles(later)) == 2 })
	p.Press("BSpace")
	p.WaitFor(func(string) bool { return len(ideaFiles(later)) == 1 })
	if !exists(files[0]) || exists(filepath.Join(later, "dropped")) {
		t.Fatal("erasing the new idea touched the other one or dropped a file")
	}
}

// openCommandLineInDraft waits for the draft to open and leaves its text for the input line.
func (p *testPane) openCommandLineInDraft() {
	p.WaitFor(contains("Draft · Ctrl+A or /ready"))
	p.Press("Escape")
	p.WaitFor(func(string) bool {
		return inputBoxRow(p.Rows()) >= 0
	})
}

func TestCtrlAMovesTheIdeaAtTheCaretIntoANewDraftAndDiscardPutsItBack(t *testing.T) {
	p, _, files := paneWithIdeas(t, "# First idea\n\nWith its details\n")
	draft := p.SessionFile(".plan.draft.1")
	p.Press("Up")
	p.Press("C-a")
	p.openCommandLineInDraft()
	if p.Read(draft) != "# First idea\n\nWith its details\n" || exists(files[0]) {
		t.Fatal("the idea isn't moved into the draft")
	}
	p.Type("/discard")
	p.Press("Enter")
	p.WaitFor(func(string) bool { return exists(files[0]) })
	if p.Read(files[0]) != "# First idea\n\nWith its details\n" || exists(draft) || exists(draft+".idea") {
		t.Fatal("/discard didn't put the idea back as it was")
	}
}

func TestDropMovesTheIdeaAtTheCaretOutOfTheList(t *testing.T) {
	p, later, files := paneWithIdeas(t, "First idea\n", "Second idea\n")
	p.Press("Up", "Escape")
	p.Type("/drop")
	p.Press("Enter")
	p.WaitFor(showsButNot(nil, "Second idea"))
	if p.Read(filepath.Join(later, "dropped", filepath.Base(files[1]))) != "Second idea\n" || !exists(files[0]) {
		t.Fatal("/drop didn't move the idea at the caret, and only it, to dropped")
	}
}

func TestDraftsInTheOldPlanDraftsStashMoveIntoTheLaterList(t *testing.T) {
	// The stash is the project's, which every session in it would take from.
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(2, "")
	later := p.laterDirOfSessionIn(filepath.Join(p.scratchDir, "work"))
	stash := filepath.Join(filepath.Dir(p.Transcript("p")), "plan-drafts")
	p.Write(filepath.Join(stash, "1.md"), "# Old idea\n")
	p.Write(filepath.Join(stash, ".last"), "1\n")
	p.Open()
	p.WaitFor(func(string) bool { return !exists(filepath.Join(stash, "1.md")) })
	if moved := ideaFiles(later); len(moved) != 1 || p.Read(moved[0]) != "# Old idea\n" {
		t.Fatalf("the Later list holds %q", moved)
	}
	p.openLaterTab()
	p.WaitFor(contains("• Old idea"))
}

func TestCtrlRInTheLaterTabMovesToTheInputLineWhereALineIsARequestAndBack(t *testing.T) {
	p, later, files := paneWithIdeas(t, "First idea\n")
	p.Press("C-r")
	p.WaitFor(contains("typing sends a request"))
	if _, y := p.Cursor(); !p.model.frame.cursorShown || y != inputBoxRow(p.Rows()) {
		t.Fatalf("the cursor isn't on the input line:\n%s", p.Text())
	}
	p.Type("look at the first idea")
	p.Press("Enter")
	p.inboxIs("look at the first idea\n")
	p.Press("C-r")
	p.WaitFor(contains("Ctrl+R requests and"))
	p.Type("Second idea")
	p.WaitFor(func(string) bool { return len(ideaFiles(later)) == 2 })
	if p.Read(files[0]) != "First idea\n" {
		t.Fatal("the new idea changed the first")
	}
}

func TestTheLaterTabShowsTheSessionsProjectBeforeItsTranscriptNamesADirectory(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.writeIdeas(filepath.Join(filepath.Dir(filepath.Dir(p.StatusFile())), later.Directory), "From the session's project\n")
	p.Open()
	p.openLaterTab()
	p.WaitFor(contains("From the session's project"))
}

func TestTheLaterTabFollowsTheDirectoryTheSessionWorksInNow(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.writeIdeas(p.laterDirOfSessionIn(filepath.Join(p.scratchDir, "first")), "From the first directory\n")
	movedTo := filepath.Join(p.scratchDir, "moved")
	os.MkdirAll(movedTo, 0o755)
	record, _ := json.Marshal(map[string]any{"cwd": movedTo, "timestamp": "2026-12-07T10:05:00Z"})
	p.Append(p.Transcript("p"), string(record)+"\n")
	p.writeIdeas(p.laterDirOf(movedTo), "From where it works now\n")
	p.Open()
	p.openLaterTab()
	if text := p.WaitFor(contains("From where it works now")); strings.Contains(text, "From the first directory") {
		t.Fatalf("the Later tab still shows the first directory's ideas:\n%s", text)
	}
}

func TestTheLaterTabOpensWithDetailsFoldedAndShiftArrowsOpenAndFoldThem(t *testing.T) {
	p, _, _ := paneWithIdeas(t, "First idea\n\nWith its details\n", "Second idea\n")
	p.WaitFor(contains("• First idea", "▶2", "• Second idea"))
	if strings.Contains(p.Text(), "With its details") {
		t.Fatal("the idea's details show before it is opened")
	}
	p.Press("Up", "Up", "S-Right")
	p.WaitFor(contains("With its details", "▼"))
	p.Press("S-Left")
	p.WaitFor(func(text string) bool {
		return !strings.Contains(text, "With its details") && strings.Contains(text, "▶2")
	})
	p.Press("C-o")
	p.WaitFor(contains("With its details"))
}

func TestTheLaterTabsFooterSaysWhenTheStateDirLastSyncedOrWhyItFailed(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(2, "")
	p.laterDirOfSessionIn(filepath.Join(p.scratchDir, "work"))
	lastSyncFile := statesync.LastSyncFile(state.Dir())
	syncedAt := time.Now().Add(-3 * time.Minute).Format(time.RFC3339)
	p.Write(lastSyncFile, `{"synced_at":"`+syncedAt+`"}`)
	p.Open()
	p.Resize(200, testHeight)
	p.openLaterTab()
	p.WaitFor(contains("Tab makes it a detail · / more · synced 3m ago"))
	p.Write(lastSyncFile, `{"synced_at":"`+syncedAt+`","failed_at":"`+time.Now().Add(-2*time.Minute).Format(time.RFC3339)+`","error":"couldn't reach the remote"}`)
	p.WaitFor(contains("sync failed 2m ago: couldn't reach the remote · Ctrl+R"))
	p.Press("C-t")
	if strings.Contains(p.WaitFor(func(text string) bool { return !strings.Contains(text, "Tab makes it a detail") }), "sync failed") {
		t.Error("a tab other than Later shows the sync")
	}
}

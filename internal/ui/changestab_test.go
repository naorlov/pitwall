package ui

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// git runs git in repo as a user named t, and returns what it prints.
func git(t *testing.T, repo string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...).Output()
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return string(out)
}

// sessionWithTwoHunks writes a repo whose a.py changed in two places far apart, a new b.py, and the
// session's transcript, which wrote both; it returns the repo.
func (p *testPane) sessionWithTwoHunks() string {
	t := p.t
	t.Helper()
	repo := filepath.Join(p.scratchDir, "repo")
	var lines []string
	for n := 1; n <= 30; n++ {
		lines = append(lines, "line "+strconv.Itoa(n)+"\n")
	}
	p.Write(filepath.Join(repo, "a.py"), strings.Join(lines, ""))
	git(t, repo, "init", "-q")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "Before the session")
	repos, _ := json.Marshal(map[string]string{repo: strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))})
	p.Write(p.SessionFile(".repos"), string(repos))
	lines[2], lines[24] = "early change\n", "late change\n"
	p.Write(filepath.Join(repo, "a.py"), strings.Join(lines, ""))
	p.Write(filepath.Join(repo, "b.py"), "new file\n")
	p.writeTranscript(repo, "a.py", "b.py")
	return repo
}

// writeTranscript writes the session's transcript, in which the agent, working in repo, wrote files.
func (p *testPane) writeTranscript(repo string, files ...string) {
	p.t.Helper()
	var edits []map[string]any
	for _, name := range files {
		edits = append(edits, map[string]any{"type": "tool_use", "name": "Write", "input": map[string]any{"file_path": filepath.Join(repo, name)}})
	}
	record, _ := json.Marshal(map[string]any{"cwd": repo, "timestamp": "2026-12-07T10:00:00Z", "message": map[string]any{"content": edits}})
	p.Write(p.Transcript("p"), string(record)+"\n")
}

func TestAltArrowsGoFromHunkToHunkAndOnToTheNextFile(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.sessionWithTwoHunks()
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("+early change"))
	p.Press("M-Down")
	p.WaitFor(func(string) bool { return strings.HasPrefix(p.SelectedRow(), "a.py:1") })
	p.Press("M-Down")
	p.WaitFor(func(string) bool { return strings.HasPrefix(p.SelectedRow(), "a.py:22") })
	p.Press("M-Down")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "+new file") && strings.HasPrefix(p.SelectedRow(), "b.py:1")
	})
	p.Press("M-Up")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "+late change") && strings.HasPrefix(p.SelectedRow(), "a.py:22")
	})
}

func TestCtrlYInTheDiffReviewsTheHunkAndTheLastOneTheFile(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.sessionWithTwoHunks()
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("+early change"))
	p.Press("M-Down", "C-y")
	p.WaitFor(func(text string) bool {
		return !strings.Contains(text, "+early change") && strings.Contains(text, "+late change") && strings.HasPrefix(p.SelectedRow(), "a.py:22")
	})
	p.Press("C-y")
	p.WaitFor(contains("+new file"))
	p.Press("C-b")
	p.WaitFor(contains("✓ a.py · reviewed"))
	p.Advance(reviewedFileStaysListedFor)
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "a.py") })
}

// sessionWithChanges writes a repo with a commit from before the session, one made in it with subject,
// an edit and a new file, and the session's transcript; it returns the repo and the session's commit,
// short.
func (p *testPane) sessionWithChanges(subject string) (string, string) {
	t := p.t
	t.Helper()
	repo := filepath.Join(p.scratchDir, "repo")
	p.Write(filepath.Join(repo, "parser.py"), "one\n")
	git(t, repo, "init", "-q")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "Before the session")
	start := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))
	p.Write(filepath.Join(repo, "parser.py"), "one\ntwo\n")
	git(t, repo, "commit", "-q", "-am", subject)
	sessionCommit := strings.TrimSpace(git(t, repo, "rev-parse", "--short", "HEAD"))
	p.Write(filepath.Join(repo, "parser.py"), "one\ntwo\nthree\n")
	p.Write(filepath.Join(repo, "tests", "notes.md"), "notes\n")
	repos, _ := json.Marshal(map[string]string{repo: start})
	p.Write(p.SessionFile(".repos"), string(repos))
	edits := []map[string]any{
		{"type": "tool_use", "name": "Edit", "input": map[string]any{"file_path": filepath.Join(repo, "parser.py")}},
		{"type": "tool_use", "name": "Write", "input": map[string]any{"file_path": filepath.Join(repo, "tests", "notes.md")}},
	}
	record, _ := json.Marshal(map[string]any{"cwd": repo, "timestamp": "2026-12-07T10:00:00Z", "message": map[string]any{"content": edits}})
	p.Write(p.Transcript("p"), string(record)+"\n")
	return repo, sessionCommit
}

// paneWithChanges is a pane on a session with changes, its Changes tab open on them.
func paneWithChanges(t *testing.T) *testPane {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.sessionWithChanges("Add the parser")
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("+three"))
	return p
}

// foreground is the basic ANSI colour a cell is drawn in, or -1 for the terminal's own.
func foreground(attr Attr) int {
	if color, ok := pairForegrounds[attr.Pair()]; ok {
		return color
	}
	return -1
}

// rowHas is whether a cell of row y is drawn so that drawn holds.
func (p *testPane) rowHas(y int, drawn func(Attr) bool) bool {
	p.Rows()
	return slices.ContainsFunc(p.model.frame.screen.rows[y], func(c cell) bool { return drawn(c.attr) })
}

func TestTheChangesTabShowsTheWorkingDirectorysRepoAndNotTheStatusFilesRepo(t *testing.T) {
	// Its ~/.claude is a repo, which no other session's should be.
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(2, "")
	claudeDir, repo := filepath.Join(p.home, ".claude"), filepath.Join(p.home, "repo")
	for _, each := range []string{claudeDir, repo} {
		p.Write(filepath.Join(each, "kept.txt"), "one\n")
		git(t, each, "init", "-q")
		git(t, each, "add", "kept.txt")
		git(t, each, "commit", "-q", "-m", "Before the session")
	}
	p.Write(filepath.Join(claudeDir, "kept.txt"), "unrelated\n")
	repos, _ := json.Marshal(map[string]string{repo: strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))})
	p.Write(p.SessionFile(".repos"), string(repos))
	p.Write(filepath.Join(repo, "kept.txt"), "one\ntwo\n")
	git(t, repo, "commit", "-q", "-am", "Edited through Bash")
	bash := map[string]any{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": "sed -i s/x/y/ kept.txt"}}
	statusWrite := map[string]any{"type": "tool_use", "name": "Write", "input": map[string]any{"file_path": p.StatusFile()}}
	first, _ := json.Marshal(map[string]any{"cwd": repo, "timestamp": "2026-12-07T10:00:00Z", "message": map[string]any{"content": []any{bash}}})
	second, _ := json.Marshal(map[string]any{"timestamp": "2026-12-07T10:01:00Z", "message": map[string]any{"content": []any{statusWrite}}})
	p.Write(p.Transcript("p"), string(first)+"\n"+string(second)+"\n")
	p.Open()
	p.Press("C-t", "C-t")
	if text := p.WaitFor(contains("+two")); strings.Contains(text, "unrelated") {
		t.Fatalf("the status file's repo is shown:\n%s", text)
	}
	p.Press("C-s", "C-s")
	p.WaitFor(contains("Commits in 1 repo", "Edited through Bash"))
}

func TestTheChangesTabOpensOnTheDiffSinceTheSessionStartedAndMovesBetweenFiles(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.sessionWithChanges("Add the parser")
	p.Open()
	p.Press("C-t", "C-t")
	text := p.WaitFor(contains("Since review · 2 files", "+two", "+three"))
	if strings.Contains(text, "notes") {
		t.Fatalf("the second file shows with the first:\n%s", text)
	}
	rows := p.Rows()
	if below := rows[slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "──") })+1]; !strings.HasPrefix(below, "◀") {
		t.Fatalf("no ◀ for the hidden file list: %q", below)
	}
	p.Press("Down", "Down", "Down", "Down")
	p.Type("why three?")
	p.Press("Enter")
	p.WaitFor(contains("▶ why three?"))
	p.inboxIs(`@file parser.py:3 ("three") why three?` + "\n")
	p.Press("C-n")
	p.WaitFor(showsButNot([]string{"+notes"}, "+three"))
	p.Press("C-b")
	text = p.WaitFor(showsButNot([]string{"parser.py · +2 −0", "notes.md · new"}, "+notes"))
	if !matching(`^ +tests/\n +notes\.md · new`)(text) {
		t.Fatalf("notes.md isn't under tests/:\n%s", text)
	}
	p.Press("Up", "Up")
	p.Type("and this?")
	p.Press("Enter")
	inbox := strings.Split(strings.TrimSpace(p.Read(p.SessionFile(".inbox"))), "\n")
	if last := inbox[len(inbox)-1]; last != "@file parser.py and this?" {
		t.Fatalf("the comment on the file was sent as %q", last)
	}
	p.Press("Enter")
	p.WaitFor(contains("+three"))
	p.Press("Escape")
	p.WaitFor(showsButNot([]string{"Step 1"}, "Since review"))
}

func TestCtrlYMarksAFileReviewedAndALaterEditShowsOnlyWhatChangedSince(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	repo, _ := p.sessionWithChanges("Add the parser")
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("+three"))
	p.Press("C-y")
	p.WaitFor(contains("+notes"))
	p.Press("C-b")
	p.WaitFor(contains("✓ parser.py · reviewed"))
	p.Write(filepath.Join(repo, "parser.py"), "one\ntwo\nthree\nfour\n")
	p.Advance(time.Second)
	p.WaitFor(contains("● parser.py · +1 −0"))
	p.Press("Up", "Up", "Enter")
	p.WaitFor(showsButNot([]string{"+four"}, "+three"))
}

func TestARequestTypedInTheChangesNamesTheFileShown(t *testing.T) {
	p := paneWithChanges(t)
	p.Type("why this?")
	p.Press("Enter")
	if inbox := p.Read(p.SessionFile(".inbox")); !regexp.MustCompile(`^@file \S+ why this\?\n$`).MatchString(inbox) {
		t.Fatalf("the inbox holds %q", inbox)
	}
}

func TestADirectoryPickedInTheFileListTakesACommentAndCtrlYReviewsItsFiles(t *testing.T) {
	p := paneWithChanges(t)
	p.Press("C-b", "Down")
	p.Type("why here?")
	p.Press("Enter")
	p.inboxIs("@file tests/ why here?\n")
	p.Press("C-y")
	text := p.WaitFor(func(text string) bool {
		return matching(`✓ +notes\.md · reviewed`)(text) && strings.Contains(text, "✓ tests/")
	})
	if strings.Contains(text, "✓ parser.py") {
		t.Fatalf("a file outside the directory was reviewed:\n%s", text)
	}
	p.Press("Enter")
	p.WaitFor(contains("+three"))
}

func TestLeftFoldsADirectoryInTheFileListAndCtrlNSkipsItsFiles(t *testing.T) {
	p := paneWithChanges(t)
	p.Press("C-b", "Down", "Left")
	if text := p.WaitFor(contains("tests/ ▸ 1 file")); strings.Contains(text, "notes.md") {
		t.Fatalf("the folded directory's file is listed:\n%s", text)
	}
	p.Press("Enter", "C-p")
	p.WaitFor(contains("+three"))
	p.Press("C-n")
	p.WaitFor(contains("+three"))
	// → opens it; ← on a file in it picks it, and ← again folds it.
	p.Press("C-b", "Down", "Right")
	p.WaitFor(contains("notes.md"))
	p.Press("Down", "Left", "Left")
	p.WaitFor(contains("tests/ ▸ 1 file"))
}

func TestCtrlXHidesTheRepoPickedInTheFileListUntilSlashShowHiddenRepos(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	repo := p.sessionWithTwoHunks()
	other := filepath.Join(p.scratchDir, "other")
	p.Write(filepath.Join(other, "c.py"), "one\n")
	git(t, other, "init", "-q")
	git(t, other, "add", ".")
	git(t, other, "commit", "-q", "-m", "Before the session")
	p.Write(filepath.Join(other, "c.py"), "one\nother change\n")
	p.writeTranscript(repo, "a.py", "b.py", "../other/c.py")
	p.Open()
	p.Press("C-t", "C-t")
	// other's c.py comes first, other sorting before repo.
	p.WaitFor(contains("+other change"))
	p.Press("C-b", "C-x")
	if text := p.WaitFor(contains("a.py", "Hidden repos: 1 · /show-hidden-repos")); strings.Contains(text, "c.py") {
		t.Fatalf("the hidden repo's file is listed:\n%s", text)
	}
	if hidden := p.Read(p.SessionFile(".hidden-repos")); hidden != other+"\n" {
		t.Fatalf(".hidden-repos = %q", hidden)
	}
	p.Type("/show-hidden-repos")
	p.Press("Enter")
	p.WaitFor(contains("a.py", "c.py"))
}

func TestALongChangedLineIsColouredAndDimmedOnEveryRowAndReversesEachWordThatChanged(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	repo := p.sessionWithTwoHunks()
	longLine := "the quick %s fox jumps over the lazy dog and keeps on running far beyond the %s hills\n"
	p.Write(filepath.Join(repo, "a.py"), fmt.Sprintf(longLine, "brown", "green"))
	git(t, repo, "commit", "-qam", "Long line")
	repos, _ := json.Marshal(map[string]string{repo: strings.TrimSpace(git(t, repo, "rev-parse", "HEAD"))})
	p.Write(p.SessionFile(".repos"), string(repos))
	p.Write(filepath.Join(repo, "a.py"), fmt.Sprintf(longLine, "red", "purple"))
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("purple"))
	rows := p.Rows()
	added := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(strings.TrimSpace(row), "+the quick") })
	// The row the added line wraps onto is green and dimmed too.
	if !p.rowHas(added, func(a Attr) bool { return a&Dim != 0 }) || !p.rowHas(added+1, func(a Attr) bool { return foreground(a) == 2 }) || strings.TrimSpace(rows[added+1]) == "" {
		t.Fatalf("the added line isn't green and dimmed on both its rows:\n%s", p.Text())
	}
	for _, word := range []string{"red", "purple", "green"} {
		if y := yOfRowWith(t, rows, word); p.AttrOf(y, word)&Reverse == 0 {
			t.Fatalf("%q isn't reversed on %q", word, rows[y])
		}
	}
}

func TestAltYReviewsEveryFile(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.sessionWithTwoHunks()
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("+early change"))
	p.Press("M-y", "C-b")
	p.WaitFor(contains("✓ a.py · reviewed", "✓ b.py · reviewed"))
}

func TestCtrlSShowsTheUncommittedChangesTheCommitsThenTheBranch(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	_, sessionCommit := p.sessionWithChanges("Add the parser")
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("Since review"))
	p.Press("C-s")
	p.WaitFor(showsButNot([]string{"Uncommitted · 2 files · +1 −0", "+three"}, "+two"))
	p.Press("C-s")
	// The commit the session started from shows too, as context.
	p.WaitFor(contains("Commits in 1 repo", sessionCommit, "Add the parser", "Before the session"))
	// The repo's initial branch, main or master as init.defaultBranch names it, so only what is uncommitted differs.
	p.Press("Down", "C-y", "C-s")
	p.WaitFor(matching(`Since ma(in|ster) · 2 files · \+1 −0`))
	p.Press("C-s")
	p.WaitFor(showsButNot([]string{"Since review", "+three"}, "+two"))
}

func TestACommitMessageTooLongForThePaneWrapsWithTheGraphLineCarriedOn(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.sessionWithChanges("Add the parser, which reads every line of the input and keeps the ones the next step needs, then ends with zebra")
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("Since review"))
	p.Press("C-s", "C-s")
	rows := strings.Split(p.WaitFor(contains("zebra")), "\n")
	if wrapped := rows[yOfRowWith(t, rows, "zebra")]; strings.Contains(wrapped, "Add the parser") || !strings.HasPrefix(strings.TrimSpace(wrapped), "│") {
		t.Fatalf("the message's last row is %q", wrapped)
	}
}

func TestTheBranchScopeFallsBackToMasterAndSlashBasePicksAnotherRef(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	repo, _ := p.sessionWithChanges("Add the parser")
	git(t, repo, "checkout", "-q", "-b", "feature")
	for _, branch := range []string{"main", "master"} {
		exec.Command("git", "-C", repo, "branch", "-q", "-D", branch).Run()
	}
	git(t, repo, "branch", "master", strings.TrimSpace(git(t, repo, "rev-list", "--max-parents=0", "HEAD")))
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("Since review"))
	p.Press("C-s", "C-s", "C-s")
	// A line committed in the session and one not yet, and the new file, whose lines aren't counted.
	p.WaitFor(contains("Since master · 2 files · +2 −0", "+two", "+three"))
	p.Type("/base main")
	p.Press("Enter")
	p.WaitFor(contains("No main in repo"))
	p.Type("/base HEAD")
	p.Press("Enter")
	p.WaitFor(showsButNot([]string{"HEAD..working-copy · 2 files · +1 −0", "+three"}, "+two"))
	if ranges := p.Read(p.SessionFile(".ranges")); !strings.Contains(ranges, `"base": "HEAD"`) {
		t.Fatalf("the ranges file holds %q", ranges)
	}
	p.Type("/scope branch default")
	p.Press("Enter")
	p.WaitFor(contains("Since master"))
	if ranges := p.Read(p.SessionFile(".ranges")); strings.TrimSpace(ranges) != "{}" {
		t.Fatalf("/scope branch default kept %q", ranges)
	}
}

func TestBaseAndSourcePickARevisionFromAMenuAndCtrlRSwapsThem(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	repo, _ := p.sessionWithChanges("Add the parser")
	git(t, repo, "branch", "feature")
	git(t, repo, "reset", "-q", "--soft", "HEAD~1")
	git(t, repo, "tag", "v0")
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("Since review"))
	p.Type("/scope branch")
	p.Press("Enter")
	p.WaitFor(contains("Since master"))
	// The menu offers the branches, then the tags, then the recent commits.
	p.Type("/base")
	p.Press("Enter")
	p.WaitFor(contains("❯ feature", "master", "v0", "tag", "Before the session"))
	p.Type("v")
	p.Press("Enter")
	p.WaitFor(contains("v0..working-copy · 2 files"))
	// A click on the source picks another.
	rows := strings.Split(p.WaitFor(contains("v0..working-copy")), "\n")
	p.Click(strings.Index(rows[1], "working"), 1)
	p.WaitFor(contains("working-copy", "the files as they are on disk"))
	p.Type("feature")
	p.Press("Enter")
	p.WaitFor(showsButNot([]string{"v0..feature · 1 file", "+two"}, "+three"))
	// A revision typed that the menu doesn't offer is taken as typed; Ctrl+R in the menu swaps the two ends.
	p.Type("/source")
	p.Press("Enter")
	p.Type("HEAD~0")
	p.Press("Enter")
	p.WaitFor(contains("v0..HEAD~0 · 0 files"))
	p.Type("/source")
	p.Press("Enter")
	p.Press("C-r")
	p.WaitFor(contains("HEAD~0..v0 · 0 files"))
	// Typed after /base and a space, the revisions are offered as they are in its menu.
	p.Type("/base fea")
	p.WaitFor(contains("❯ feature"))
	p.Press("Enter")
	p.WaitFor(contains("feature..v0"))
}

// clickTheArrow clicks the ◀ that shows the hidden file list.
func (p *testPane) clickTheArrow(text string) {
	rows := strings.Split(text, "\n")
	p.Click(0, slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "◀") }))
}

func TestTheFileListShowsBesideTheDiffOnAWidePaneAndAClickOnTheArrowShowsItInPlaceOnANarrowOne(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(2, "")
	p.sessionWithChanges("Add the parser")
	t.Setenv("PITWALL_DIFF", "wide")
	p.Open()
	p.Press("C-t", "C-t")
	rows := strings.Split(p.WaitFor(contains("notes.md · new", "+three")), "\n")
	if !slices.ContainsFunc(rows, func(row string) bool {
		return strings.Contains(row, "parser.py · +2 −0") && strings.Contains(row, "│")
	}) {
		t.Fatalf("the file list isn't beside the diff:\n%s", strings.Join(rows, "\n"))
	}
	p.Press("Escape", "Down")
	p.WaitFor(showsButNot([]string{"+notes"}, "+three"))
	p.Press("Escape", "Down")
	if !strings.Contains(p.Text(), "+notes") {
		t.Fatalf("Down in the diff left the file:\n%s", p.Text())
	}
	p.Press("Escape", "Up", "Up", "Up")
	p.WaitFor(showsButNot([]string{"+three"}, "+notes"))
	p.clickRow(yOfRowWith(t, p.Rows(), "notes.md · new"))
	p.WaitFor(showsButNot([]string{"+notes"}, "+three"))
	p.Press("C-b")
	p.clickTheArrow(p.WaitFor(showsButNot(nil, "notes.md · new")))
	p.WaitFor(contains("notes.md · new"))
	// A pane as narrow as a phone's has no room for the list beside the diff, so the ◀ shows it in place.
	p.Resize(45, testHeight)
	p.clickTheArrow(p.WaitFor(showsButNot([]string{"+notes"}, "notes.md · new")))
	p.WaitFor(showsButNot([]string{"notes.md · new"}, "+notes"))
}

func TestACommentOnSeveralDiffLinesNamesThemFromTheFirstAndShowsUnderIt(t *testing.T) {
	p := paneWithChanges(t)
	p.Press("Down", "Down", "Down", "S-Down")
	p.Type("both?")
	p.Press("Enter")
	checkCommentUnder(t, strings.Split(p.WaitFor(contains("▶ both?")), "\n"), "▶ both?", "+two")
	p.inboxIs(`@file parser.py:2-3 ("two") both?` + "\n")
}

func TestACommentOnTheChangesShowsOnlyInTheChangesTab(t *testing.T) {
	p := paneWithChanges(t)
	p.Type("why three?")
	p.Press("Enter")
	p.WaitFor(contains("▶ why three?"))
	p.Press("C-t")
	if text := p.WaitFor(showsButNot(nil, "Since review")); strings.Contains(text, "why three?") {
		t.Fatalf("the comment shows in the Later tab:\n%s", text)
	}
}

// paneOnTheCommits is a pane on a session with changes, its Changes tab open on the session's commits;
// it returns the session's commit too.
func paneOnTheCommits(t *testing.T) (*testPane, string) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	_, sessionCommit := p.sessionWithChanges("Add the parser")
	p.Open()
	p.Press("C-t", "C-t", "C-s", "C-s")
	p.WaitFor(contains(sessionCommit, "Add the parser"))
	return p, sessionCommit
}

func TestEnterOpensACommitWhoseLinesTakeCommentsAndEscGoesBack(t *testing.T) {
	p, sessionCommit := paneOnTheCommits(t)
	p.Press("Down")
	p.Press("Enter")
	p.WaitFor(contains("Commit "+sessionCommit, "+two"))
	p.Press("Down", "Down", "Down", "Down", "Down")
	p.Type("why two?")
	p.Press("Enter")
	checkCommentUnder(t, strings.Split(p.WaitFor(contains("▶ why two?")), "\n"), "▶ why two?", "+two")
	if inbox := p.Read(p.SessionFile(".inbox")); !regexp.MustCompile(`^@commit ` + sessionCommit + `\w* parser.py:2 \("two"\) why two\?\n$`).MatchString(inbox) {
		t.Fatalf("the inbox holds %q", inbox)
	}
	p.Press("Escape")
	p.WaitFor(contains("Commits in 1 repo"))
}

func TestAnOpenedCommitListsItsFilesUnderItsMessageAndACommentOnOneNamesTheFile(t *testing.T) {
	p, sessionCommit := paneOnTheCommits(t)
	p.Press("Down", "Enter")
	rows := strings.Split(p.WaitFor(contains("• parser.py · +1 −0")), "\n")
	if yOfRowWith(t, rows, "• parser.py") > yOfRowWith(t, rows, "+two") {
		t.Fatalf("the files are under the diff:\n%s", strings.Join(rows, "\n"))
	}
	p.Press("Down")
	p.Type("why this file?")
	p.Press("Enter")
	p.WaitFor(contains("▶ why this file?"))
	if inbox := p.Read(p.SessionFile(".inbox")); !regexp.MustCompile(`^@commit ` + sessionCommit + `\w* parser.py why this file\?\n$`).MatchString(inbox) {
		t.Fatalf("the inbox holds %q", inbox)
	}
}

func TestACommitOpenedStaysOpenWhenACommandLeavesTheTabAndComesBack(t *testing.T) {
	p, _ := paneOnTheCommits(t)
	p.Press("Down", "Enter")
	p.WaitFor(contains("• parser.py · +1 −0"))
	for _, command := range []string{"/plan", "/changes"} {
		p.Type(command)
		p.Press("Enter")
	}
	p.WaitFor(contains("• parser.py · +1 −0", "Esc back to the list"))
}

func TestTheCommitGraphBoldsEachIdsPrefixAndRightShowsItsFilesWithColouredCounts(t *testing.T) {
	p, sessionCommit := paneOnTheCommits(t)
	p.WaitFor(contains("Commits in 1 repo"))
	if prefix := sessionCommit[:4]; p.AttrOf(yOfRowWith(t, p.Rows(), prefix), prefix)&Bold == 0 {
		t.Fatalf("the id's prefix %s isn't bold", prefix)
	}
	p.Press("Down", "Right")
	p.WaitFor(contains("parser.py · +1 −0"))
	row := yOfRowWith(t, p.Rows(), "parser.py")
	if foreground(p.AttrOf(row, "+1")) != 2 || foreground(p.AttrOf(row, "−0")) != 1 {
		t.Fatalf("the counts aren't green and red on %q", p.Rows()[row])
	}
	p.Press("Left")
	p.WaitFor(showsButNot(nil, "parser.py · +1 −0"))
}

func TestAClickSelectsALineOfTheChangesAndASecondClickOpensItsCommit(t *testing.T) {
	p, sessionCommit := paneOnTheCommits(t)
	row := yOfRowWith(t, p.Rows(), "Add the parser")
	p.clickRow(row)
	p.WaitFor(func(string) bool { return p.highlights("Add the parser") })
	p.clickRow(row)
	p.WaitFor(contains("Commit " + sessionCommit))
}

func TestCtrlRFromTheFileListGoesToTheInputLine(t *testing.T) {
	p := paneWithChanges(t)
	p.Press("C-b")
	p.WaitFor(contains("notes.md · new"))
	p.Press("C-r")
	p.Type("plain request")
	p.Press("Enter")
	p.inboxIs("@file parser.py plain request\n")
}

func TestSlashReviewAllMarksEveryFileReviewed(t *testing.T) {
	p := paneWithChanges(t)
	p.Type("/review-all")
	p.Press("Enter")
	p.Press("C-b")
	p.WaitFor(func(text string) bool {
		return strings.Contains(text, "✓ parser.py · reviewed") && matching(`✓ +notes\.md · reviewed`)(text)
	})
}

func TestWithReviewInStatusOnCommentsOnTheChangesShowUnderReviewInTheStatus(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.sessionWithChanges("Add the parser")
	p.Write(p.SessionFile(".inbox"), `@file parser.py:3 ("three") why three?`+"\n")
	p.Open()
	if strings.Contains(p.Text(), "why three?") {
		t.Fatalf("the comment shows in the status:\n%s", p.Text())
	}
	p.Type("/review-in-status")
	p.Press("Enter")
	rows := strings.Split(p.WaitFor(contains("Review", "why three?")), "\n")
	place := slices.IndexFunc(rows, func(row string) bool { return strings.TrimSpace(row) == "parser.py" })
	if place < 0 || !strings.Contains(rows[place+1], `:3 ("three") why three?`) {
		t.Fatalf("the comment isn't under its file:\n%s", strings.Join(rows, "\n"))
	}
}

func TestSlashSplitPutsTheFileListBesideTheDiffAndTakesItAway(t *testing.T) {
	p := paneWithChanges(t)
	p.WaitFor(showsButNot([]string{"+three"}, "notes.md · new"))
	p.Type("/split")
	p.Press("Enter")
	p.WaitFor(contains("+three", "notes.md · new"))
	p.Type("/split")
	p.Press("Enter")
	p.WaitFor(showsButNot([]string{"+three"}, "notes.md · new"))
}

func TestSideBySidePutsRemovedLinesBesideTheOnesThatReplacedThem(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(2, "")
	repo, _ := p.sessionWithChanges("Add the parser")
	p.Write(filepath.Join(repo, "parser.py"), "one\nTWO\nthree\n")
	t.Setenv("PITWALL_DIFF", "narrow")
	p.Open()
	p.Press("C-t", "C-t")
	p.WaitFor(contains("+TWO"))
	p.Type("/side-by-side")
	p.Press("Enter")
	rows := strings.Split(p.WaitFor(contains("│ +TWO")), "\n")
	if !slices.ContainsFunc(rows, func(row string) bool { return strings.Count(row, "one") == 2 }) {
		t.Fatalf("no row has the line on both sides:\n%s", strings.Join(rows, "\n"))
	}
	if y := yOfRowWith(t, rows, "+TWO"); foreground(p.AttrOf(y, "+TWO")) != 2 {
		t.Fatalf("+TWO isn't green on %q", rows[y])
	}
	p.Press("Down", "Down", "Down")
	p.Type("why upper?")
	p.Press("Enter")
	p.WaitFor(contains("▶ why upper?"))
	p.inboxIs(`@file parser.py:2 ("TWO") why upper?` + "\n")
}

func TestUpFromTheFirstLineSelectsTheTabsAndLeftAndRightPickOne(t *testing.T) {
	p := paneWithChanges(t)
	p.Press("Up")
	p.WaitFor(func(string) bool { return p.tabDrawnSelected("Changes") })
	if ys := p.highlightedYs(); slices.ContainsFunc(ys, func(y int) bool { return y > 0 }) {
		t.Fatalf("a line below the tabs is still selected:\n%s", p.Text())
	}
	p.Press("Left")
	p.WaitFor(contains("opens a new draft"))
	p.Press("Right", "Down")
	p.WaitFor(func(text string) bool { return strings.Contains(text, "+three") && !p.tabDrawnSelected("Changes") })
	p.Press("Down")
	if !strings.Contains(p.Text(), "+three") {
		t.Fatalf("Down left the diff:\n%s", p.Text())
	}
}

func TestCtrlShiftTGoesToThePreviousTab(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.WaitFor(contains("Step 0"))
	p.Press("C-t")
	p.WaitFor(func(screen string) bool { return !strings.Contains(screen, "Step 0") })
	p.Press("C-S-t")
	p.WaitFor(contains("Step 0"))
}

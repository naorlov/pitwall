package main

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"pitwall/internal/artifacts"
	"pitwall/internal/changes"
	"pitwall/internal/plans"
	"pitwall/internal/state"
)

const testStatus = `# Goal
Ship the parser

# Waiting on you
- Which format?
  - JSON
  - YAML

# Steps
- [x] Read the spec
- [x] Write the lexer
- [>] Write the parser
- [ ] Write the tests
`

// sessionInRepo is a session started in a new git repo, with testStatus as its status.
func sessionInRepo(t *testing.T, id string) (statusFile, repo string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("KIMI_CODE_SESSION_ID", "")
	repo = t.TempDir()
	git(t, repo, "init", "-q", "-b", "main")
	statusFile, err := state.CreateSessionFolder(id, repo, testStatus)
	if err != nil {
		t.Fatal(err)
	}
	return statusFile, repo
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	command.Dir = dir
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, output)
	}
}

// runPitwall runs pitwall with the arguments, stdin given, and gives its exit code and what it printed.
func runPitwall(t *testing.T, stdin string, args ...string) (int, string) {
	t.Helper()
	in, err := os.CreateTemp(t.TempDir(), "stdin")
	if err != nil {
		t.Fatal(err)
	}
	in.WriteString(stdin)
	in.Seek(0, 0)
	out, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	savedIn, savedOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = in, out
	code := run(args)
	os.Stdin, os.Stdout = savedIn, savedOut
	out.Seek(0, 0)
	printed, _ := io.ReadAll(out)
	return code, string(printed)
}

func readJSON[T any](t *testing.T, args ...string) T {
	t.Helper()
	code, printed := runPitwall(t, "", args...)
	var read T
	if err := json.Unmarshal([]byte(printed), &read); code != 0 || err != nil {
		t.Fatalf("pitwall %v exited %d: %v\n%s", args, code, err, printed)
	}
	return read
}

func writeTestFile(t *testing.T, path, text string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func inbox(statusFile string) string {
	text, _ := os.ReadFile(state.SessionFile(statusFile, "inbox"))
	return string(text)
}

func TestStatusJSONNumbersTheItemsAsThePaneDoesAndAQueuedRequestIsExpandedByThem(t *testing.T) {
	statusFile, _ := sessionInRepo(t, "zz-test-status")
	read := readJSON[statusJSON](t, "status", "--json", "--session", "zz-test-status")
	var shown []string
	for _, line := range read.Lines {
		shown = append(shown, line.Kind+" "+strings.TrimSpace(line.Text)+" @"+strconv.Itoa(line.Number))
	}
	want := []string{"goal Ship the parser @1", "blank  @0", "waitingHeading ? WAITING ON YOU @0", "question • Which format? @2",
		"option ◦ JSON @3", "option ◦ YAML @4", "blank  @0", "fold ✓ 1 done: Read the spec @0",
		"step ✓ Write the lexer @5", "step ▶ Write the parser @6", "step ○ Write the tests @7"}
	if strings.Join(shown, "\n") != strings.Join(want, "\n") {
		t.Fatalf("lines:\n%s", strings.Join(shown, "\n"))
	}
	if read.Progress != "2/4 ◼ Write the parser" || len(read.Questions) != 1 || len(read.Questions[0].Options) != 2 {
		t.Fatalf("progress %q, questions %+v", read.Progress, read.Questions)
	}

	fold := read.Lines[7].FoldKey
	opened := readJSON[statusJSON](t, "status", "--json", "--session", "zz-test-status", "--open", fold)
	if line := opened.Lines[8]; line.Number != 6 || !strings.Contains(line.Text, "Write the lexer") {
		t.Fatalf("with the fold opened, line 8 is %+v", line)
	}
	if code, _ := runPitwall(t, "@6 first, and @2 YAML", "queue", "--session", "zz-test-status", "--open", fold); code != 0 {
		t.Fatalf("queue exited %d", code)
	}
	if got, want := inbox(statusFile), `@6 ("Write the lexer") first, and @2 ("Which format?") YAML`+"\n"; got != want {
		t.Fatalf("the inbox holds %q, not %q", got, want)
	}
	if read := readJSON[statusJSON](t, "status", "--json", "--session", "zz-test-status"); len(read.Queued) != 1 {
		t.Fatalf("queued: %q", read.Queued)
	}
}

func TestPlansJSONNumbersTheLinesThatTakeCommentsAndApprovingMovesThePlan(t *testing.T) {
	statusFile, _ := sessionInRepo(t, "zz-test-plans")
	plan := filepath.Join(plans.PlansDir(statusFile), "cache.md")
	writeTestFile(t, plan, "# Cache\n\nKeep it in memory,\nas a map.\n\n## Open questions\n- [ ] How big?\n")
	read := readJSON[[]planJSON](t, "plans", "--json", "--session", "zz-test-plans")
	if len(read) != 1 || read[0].State != "under-review" || read[0].OpenQuestions != 1 {
		t.Fatalf("plans: %+v", read)
	}
	// The goal, the question and its two options are @1 to @4.
	// A paragraph wrapped over two lines is one line to comment on.
	var lines []string
	for _, line := range read[0].CommentableLines {
		lines = append(lines, strconv.Itoa(line.LineNumber)+"-"+strconv.Itoa(line.LastLineNumber)+" "+line.Text+" @"+strconv.Itoa(line.Number))
	}
	if want := "1-1 # Cache @5\n3-4 Keep it in memory, as a map. @6\n6-6 ## Open questions @7\n7-7 - [ ] How big? @8"; strings.Join(lines, "\n") != want {
		t.Fatalf("lines:\n%s", strings.Join(lines, "\n"))
	}

	if code, _ := runPitwall(t, "why memory?", "queue", "--session", "zz-test-plans", plan+":3"); code != 0 {
		t.Fatalf("queue exited %d", code)
	}
	if code, _ := runPitwall(t, "and on disk?", "queue", "--session", "zz-test-plans", plan+":4"); code != 0 {
		t.Fatalf("queue exited %d", code)
	}
	read = readJSON[[]planJSON](t, "plans", "--json", "--session", "zz-test-plans")
	if rounds := read[0].Rounds; len(rounds) != 2 || rounds[0].State != "answering" || rounds[1].State != "waiting" || rounds[0].Line != "Keep it in memory, as a map." {
		t.Fatalf("rounds: %+v", rounds)
	}
	os.Remove(state.SessionFile(statusFile, "inbox"))

	if code, _ := runPitwall(t, "", "plan", "approve", "--session", "zz-test-plans", "--note", "start with @1", "cache"); code != 0 {
		t.Fatalf("plan approve exited %d", code)
	}
	decided := filepath.Join(plans.PlansDir(statusFile), "1-cache.approved.md")
	want := `@plan-comment cache 2: @6 ("Keep it in memory, as a map.") and on disk?` + "\n" +
		"The plan `cache` is approved: implement it, handing the work off as the instructions say, so you stay free for requests. It is now in " + decided + `. start with @1 ("Ship the parser")` + "\n"
	if got := inbox(statusFile); got != want {
		t.Fatalf("the inbox holds %q, not %q", got, want)
	}
	read = readJSON[[]planJSON](t, "plans", "--json", "--session", "zz-test-plans")
	if len(read) != 1 || read[0].State != "approved" || read[0].DecidedNumber != 1 || read[0].File != decided || len(read[0].CommentableLines) != 0 || len(read[0].Rounds) != 2 {
		t.Fatalf("decided: %+v", read)
	}
	if code, _ := runPitwall(t, "", "plan", "reject", "--session", "zz-test-plans", "cache"); code != 1 {
		t.Fatalf("deciding a plan no longer under review exited %d", code)
	}
}

func TestStashingAPlanPutsItInTheLaterListOfTheRepo(t *testing.T) {
	statusFile, repo := sessionInRepo(t, "zz-test-stash")
	t.Chdir(repo)
	writeTestFile(t, filepath.Join(plans.PlansDir(statusFile), "cache.md"), "# Cache\n")
	if code, _ := runPitwall(t, "", "plan", "stash", "--session", "zz-test-stash", "--note", "after the release", "cache"); code != 0 {
		t.Fatalf("plan stash exited %d", code)
	}
	if code, _ := runPitwall(t, "Try a ring buffer\nwith 64 slots\n", "later", "add"); code != 0 {
		t.Fatalf("later add exited %d", code)
	}
	ideas := readJSON[[]ideaJSON](t, "later", "--json")
	if len(ideas) != 2 {
		t.Fatalf("ideas: %+v", ideas)
	}
	titles := ideas[0].Title + " | " + ideas[1].Title
	if !strings.Contains(titles, "Plan: Cache · not reviewed") || !strings.Contains(titles, "Try a ring buffer") {
		t.Fatalf("ideas: %+v", ideas)
	}
	for _, idea := range ideas {
		if strings.HasPrefix(idea.Title, "Plan:") != (idea.StashedPlan != "") {
			t.Fatalf("idea %+v", idea)
		}
	}
	if !strings.HasPrefix(inbox(statusFile), "The plan `cache` is set aside for later") {
		t.Fatalf("the inbox holds %q", inbox(statusFile))
	}
}

func TestArtifactsJSONGivesTheLinesChangedSinceTheReviewByTheirLineInTheText(t *testing.T) {
	statusFile, _ := sessionInRepo(t, "zz-test-artifacts")
	artifact := filepath.Join(artifacts.Dir(statusFile), "merge.md")
	writeTestFile(t, artifact, "# Merge\n\n- [ ] ai-01\n- [ ] ai-02\n")
	artifacts.MarkReviewed(artifact, "# Merge\n\n- [ ] ai-01\n")
	read := readJSON[[]artifactJSON](t, "artifacts", "--json", "--session", "zz-test-artifacts")
	if len(read) != 1 || read[0].Name != "merge" || read[0].Archived || read[0].ReviewedText == nil {
		t.Fatalf("artifacts: %+v", read)
	}
	want := []lineChangeJSON{{Kind: "added", New: "- [ ] ai-02", LineNumber: 4}}
	if changes := read[0].ChangesSinceReviewed; len(changes) != 1 || changes[0] != want[0] {
		t.Fatalf("changes: %+v", changes)
	}

	// Archived, it takes no comments, and its changes still name their lines.
	if _, err := artifacts.ToggleArchived(artifact); err != nil {
		t.Fatal(err)
	}
	read = readJSON[[]artifactJSON](t, "artifacts", "--json", "--session", "zz-test-artifacts")
	if len(read) != 1 || !read[0].Archived || len(read[0].CommentableLines) != 0 || len(read[0].ChangesSinceReviewed) != 1 || read[0].ChangesSinceReviewed[0] != want[0] {
		t.Fatalf("archived: %+v", read)
	}
}

func TestRepliesJSONMarksTheRepliesDismissed(t *testing.T) {
	statusFile, _ := sessionInRepo(t, "zz-test-replies")
	writeTestFile(t, state.SessionFile(statusFile, "replies.md"), "## Why slow?\n\nThe disk.\n\n## Why red?\n\nA failing test.\n")
	if code, _ := runPitwall(t, "", "replies", "dismiss", "--session", "zz-test-replies", "Why slow?"); code != 0 {
		t.Fatalf("replies dismiss exited %d", code)
	}
	replies := readJSON[[]replyJSON](t, "replies", "--json", "--session", "zz-test-replies")
	if len(replies) != 2 || !replies[0].Dismissed || replies[1].Dismissed || replies[1].Text != "A failing test." {
		t.Fatalf("replies: %+v", replies)
	}
}

func TestChangesJSONGivesTheFilesTheSessionChangedWithTheirDiffs(t *testing.T) {
	_, repo := sessionInRepo(t, "zz-test-changes")
	writeTestFile(t, filepath.Join(repo, "parser.py"), "one\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "Before the session")
	writeTestFile(t, filepath.Join(repo, "parser.py"), "one\ntwo\n")
	record, _ := json.Marshal(map[string]any{"cwd": repo, "timestamp": "2026-12-13T10:00:00Z", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_use", "name": "Edit", "input": map[string]any{"file_path": filepath.Join(repo, "parser.py")}},
	}}})
	writeTestFile(t, filepath.Join(os.Getenv("HOME"), ".claude", "projects", "p", "zz-test-changes.jsonl"), string(record)+"\n")
	read := readJSON[changesJSON](t, "changes", "--json", "--session", "zz-test-changes", "--scope", "uncommitted")
	if len(read.Repos) != 1 || len(read.Repos[0].Files) != 1 || read.SessionWorkingDirectory != repo {
		t.Fatalf("changes: %+v", read)
	}
	file := read.Repos[0].Files[0]
	if file.Path != "parser.py" || file.Counts != "+1"+" "+"−0" && !strings.HasPrefix(file.Counts, "+1") || !strings.Contains(file.Diff, "+two") {
		t.Fatalf("file: %+v", file)
	}
	if code, _ := runPitwall(t, "", "changes", "--json", "--session", "zz-test-changes", "--scope", "everything"); code != 1 {
		t.Fatalf("an unknown scope exited %d", code)
	}
}

func TestSessionsJSONListsTheDirectorysSessions(t *testing.T) {
	_, repo := sessionInRepo(t, "zz-test-sessions")
	t.Chdir(repo)
	if sessions := readJSON[[]sessionJSON](t, "sessions", "--json"); sessions == nil {
		t.Fatal("no list")
	}
	if code, _ := runPitwall(t, "", "sessions", "--json", "--nope"); code != 2 {
		t.Fatalf("an unknown flag exited %d", code)
	}
}

func TestRevisionsJSONOffersWhatTheMenuDoesAndRangeChangesTheRangeThePaneShows(t *testing.T) {
	statusFile, repo := sessionInRepo(t, "zz-test-range")
	writeTestFile(t, filepath.Join(repo, "parser.py"), "one\n")
	git(t, repo, "add", ".")
	git(t, repo, "commit", "-q", "-m", "First")
	git(t, repo, "branch", "feature")
	git(t, repo, "tag", "v1")
	writeTestFile(t, filepath.Join(repo, "parser.py"), "one\ntwo\n")
	record, _ := json.Marshal(map[string]any{"cwd": repo, "timestamp": "2026-12-13T10:00:00Z", "message": map[string]any{"content": []any{
		map[string]any{"type": "tool_use", "name": "Edit", "input": map[string]any{"file_path": filepath.Join(repo, "parser.py")}},
	}}})
	writeTestFile(t, filepath.Join(os.Getenv("HOME"), ".claude", "projects", "p", "zz-test-range.jsonl"), string(record)+"\n")
	// Ranges are kept by the root git names, which on macOS is the temp dir with its symlinks resolved.
	root := strings.TrimSpace(changes.Git(repo, "rev-parse", "--show-toplevel"))

	offered := readJSON[[]revisionJSON](t, "revisions", "--json", "--side", "source", repo)
	names := []string{}
	for _, revision := range offered {
		names = append(names, revision.Name)
	}
	if len(names) < 4 || names[0] != changes.WorkingCopy || !slices.Contains(names, "feature") || !slices.Contains(names, "main") || !slices.Contains(names, "v1") {
		t.Fatalf("revisions offered for the source: %v", names)
	}
	if base := readJSON[[]revisionJSON](t, "revisions", "--json", repo); base[0].Name == changes.WorkingCopy {
		t.Fatalf("the base was offered the files on disk: %v", base)
	}

	rangeIn := func(args ...string) changes.ChosenRange {
		t.Helper()
		if code, _ := runPitwall(t, "", append(append([]string{"range", "--session", "zz-test-range"}, args...), repo)...); code != 0 {
			t.Fatalf("pitwall range %v exited %d", args, code)
		}
		return changes.ReadChosenRanges(statusFile)[root]
	}
	if chosen := rangeIn("--base", "feature", "--exact"); chosen != (changes.ChosenRange{Base: "feature", Exact: true}) {
		t.Fatalf("after --base feature --exact: %+v", chosen)
	}
	if chosen := rangeIn("--fork", "--swap"); chosen != (changes.ChosenRange{Base: "HEAD", Source: "feature"}) {
		t.Fatalf("after --fork --swap: %+v", chosen)
	}
	read := readJSON[changesJSON](t, "changes", "--json", "--session", "zz-test-range", "--scope", "branch")
	if len(read.Repos) != 1 || read.Repos[0].BranchRange == nil || !read.Repos[0].BranchRange.Chosen || read.Repos[0].BranchRange.Source != "feature" {
		t.Fatalf("changes --json after the range was chosen: %+v", read)
	}
	if _, kept := changes.ReadChosenRanges(statusFile)[root]; rangeIn("--default") != (changes.ChosenRange{}) || !kept {
		t.Fatal("--default didn't go back to the defaults")
	}
	if _, kept := changes.ReadChosenRanges(statusFile)[root]; kept {
		t.Fatal("the defaults were kept as a chosen range")
	}
	if code, _ := runPitwall(t, "", "range", "--session", "zz-test-range", "--exact", "--fork", repo); code != 2 {
		t.Fatalf("--exact with --fork exited %d", code)
	}
}

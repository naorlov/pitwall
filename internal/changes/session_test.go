package changes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestASessionsChangesAreItsUncommittedFilesItsCommitsAndWhatChangedSinceItStarted(t *testing.T) {
	f := newFixture(t)
	repo, start, sessionCommit := sessionWithChanges(t, f, "Add the parser")
	session := NewSession("test", false, f.dirs)
	now := time.Now()
	repos := session.Read(f.statusFile, now)
	if len(repos) != 1 || repos[0].Root != repo.root {
		t.Fatalf("repos = %+v", repos)
	}
	got := repos[0]
	// scratch.txt is untracked too, but the session never wrote it.
	wantUncommitted := []ChangedFile{{"parser.py", "1", "0"}, {"tests/notes.md", "new", ""}}
	if !reflect.DeepEqual(got.Uncommitted, wantUncommitted) {
		t.Errorf("uncommitted = %+v", got.Uncommitted)
	}
	wantCommits := []Commit{{sessionCommit, "Add the parser", []ChangedFile{{"parser.py", "1", "0"}}}}
	if !reflect.DeepEqual(got.Commits, wantCommits) {
		t.Errorf("commits = %+v", got.Commits)
	}
	parser, notes := fileNamed(t, got.FilesSinceReview, "parser.py"), fileNamed(t, got.FilesSinceReview, "tests/notes.md")
	if *parser != (ScopedFile{Root: repo.root, Path: "parser.py", Added: "2", Removed: "0", Base: start}) {
		t.Errorf("parser.py = %+v", *parser)
	}
	if *notes != (ScopedFile{Root: repo.root, Path: "tests/notes.md", Added: "new", Removed: "", Base: ""}) {
		t.Errorf("notes.md = %+v", *notes)
	}
	snapshot := session.Snapshot()
	if !snapshot.HasRead || snapshot.Generation != 1 || snapshot.FirstCwd != repo.root || snapshot.LatestCwd != repo.root || snapshot.StartCommits[repo.root] != start {
		t.Errorf("snapshot = %+v", snapshot)
	}
	if snapshot.BranchRanges[repo.root] != (BranchRange{BaseRef: "main", BaseCommit: repo.head()}) {
		t.Errorf("branch base = %+v", snapshot.BranchRanges[repo.root])
	}

	// Read again within the second, it reads nothing.
	repo.write("parser.py", "changed\n")
	session.Read(f.statusFile, now.Add(500*time.Millisecond))
	if session.Snapshot().Generation != 1 {
		t.Error("read again within a second")
	}
	session.Read(f.statusFile, now.Add(time.Second))
	if session.Snapshot().Generation != 2 {
		t.Error("not read again after a second")
	}
}

func TestRefreshReadsInTheBackgroundAndMarkStaleLetsItReadAgainAtOnce(t *testing.T) {
	f := newFixture(t)
	sessionWithChanges(t, f, "Add the parser")
	session := NewSession("test", false, f.dirs)
	waitForGeneration := func(generation int) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); session.Snapshot().Generation < generation; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("generation stayed %d", session.Snapshot().Generation)
			}
		}
	}
	session.Refresh(f.statusFile)
	waitForGeneration(1)
	if len(session.Snapshot().Repos) != 1 {
		t.Fatalf("repos = %+v", session.Snapshot().Repos)
	}
	session.Refresh(f.statusFile)
	time.Sleep(200 * time.Millisecond)
	if session.Snapshot().Generation != 1 {
		t.Fatal("read again within a second")
	}
	for deadline := time.Now().Add(10 * time.Second); session.Snapshot().Generation < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never read again after MarkStale")
		}
		session.MarkStale()
		session.Refresh(f.statusFile)
	}
}

func TestShownPathIsFromTheSessionsDirectoryElseFromHome(t *testing.T) {
	f := newFixture(t)
	repo, _, _ := sessionWithChanges(t, f, "Add the parser")
	session := NewSession("test", false, f.dirs)
	if got := session.ShownPath(repo.path("parser.py")); got != "~/repo/parser.py" {
		t.Errorf("before a read, ShownPath = %q", got)
	}
	session.Read(f.statusFile, time.Now())
	for path, want := range map[string]string{
		repo.path("tests/notes.md"):            "tests/notes.md",
		repo.root:                              ".",
		filepath.Join(f.home, "other", "x.go"): "~/other/x.go",
		"/elsewhere/y.go":                      "/elsewhere/y.go",
	} {
		if got := session.ShownPath(path); got != want {
			t.Errorf("ShownPath(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestTheWorkingDirectorysRepoCountsAndTheViewersOwnFilesDoNot(t *testing.T) {
	f := newFixture(t)
	// The state dir inside a repo of its own, as ~/.claude often is.
	stateRepo := newRepo(t, filepath.Join(f.home, "state-repo"), "main")
	stateRepo.write("kept.txt", "one\n")
	stateRepo.commit("Before the session")
	f.dirs.State = stateRepo.path("pitwall")
	f.statusFile = filepath.Join(f.dirs.State, "test.md")
	writeFile(t, f.statusFile, "# Goal\n")
	repo := newRepo(t, filepath.Join(f.home, "repo"), "main")
	repo.write("kept.txt", "one\n")
	f.writeStarts(t, map[string]string{repo.root: repo.commit("Before the session")})
	repo.write("kept.txt", "one\ntwo\n")
	repo.commit("Edited through Bash")
	bash := map[string]any{"type": "tool_use", "name": "Bash", "input": map[string]any{"command": "sed -i s/x/y/ kept.txt"}}
	f.writeTranscript(t,
		map[string]any{"cwd": repo.root, "timestamp": "2026-12-07T10:00:00Z", "message": map[string]any{"content": []any{bash}}},
		map[string]any{"timestamp": "2026-12-07T10:01:00Z", "message": map[string]any{"content": []any{toolUse("Write", f.statusFile)}}},
	)
	repos := NewSession("test", false, f.dirs).Read(f.statusFile, time.Now())
	if len(repos) != 1 || repos[0].Root != repo.root || len(repos[0].Commits) != 1 || repos[0].Commits[0].Subject != "Edited through Bash" {
		t.Fatalf("repos = %+v", repos)
	}
}

func TestARepoFirstTouchedStartsFromHeadAsItWasThenFromTheReflog(t *testing.T) {
	f := newFixture(t)
	repo := newRepo(t, filepath.Join(f.home, "repo"), "main")
	repo.write("a.txt", "one\n")
	before := repo.commit("Before the session", "GIT_COMMITTER_DATE=2026-12-07T09:00:00Z", "GIT_AUTHOR_DATE=2026-12-07T09:00:00Z")
	repo.write("a.txt", "two\n")
	repo.commit("In the session", "GIT_COMMITTER_DATE=2026-12-07T11:00:00Z", "GIT_AUTHOR_DATE=2026-12-07T11:00:00Z")
	f.writeTranscript(t, map[string]any{
		"cwd": f.home, "timestamp": "2026-12-07T10:00:00Z",
		"message": map[string]any{"content": []any{toolUse("Edit", repo.path("a.txt"))}},
	})
	repos := NewSession("test", false, f.dirs).Read(f.statusFile, time.Now())
	if len(repos) != 1 || len(repos[0].Commits) != 1 || repos[0].Commits[0].Subject != "In the session" {
		t.Fatalf("repos = %+v", repos)
	}
	if starts := readStarts(t, f); starts[repo.root] != before {
		t.Errorf(".repos = %v, want %s", starts, before)
	}

	// Once kept, the start holds as history moves on.
	repo.write("a.txt", "three\n")
	repo.commit("Later")
	f.writeTranscript(t, map[string]any{
		"cwd": f.home, "timestamp": "2026-12-07T12:00:00Z",
		"message": map[string]any{"content": []any{toolUse("Edit", repo.path("a.txt"))}},
	})
	if repos := NewSession("test", false, f.dirs).Read(f.statusFile, time.Now()); len(repos[0].Commits) != 2 {
		t.Errorf("commits = %+v", repos[0].Commits)
	}
}

func readStarts(t *testing.T, f fixture) map[string]string {
	t.Helper()
	starts := map[string]string{}
	text, err := os.ReadFile(withSuffix(f.statusFile, ".repos"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(text, &starts); err != nil {
		t.Fatal(err)
	}
	return starts
}

func TestATranscriptMovedByCdIsFoundAgainAndLatestCwdFollowsTheSession(t *testing.T) {
	f := newFixture(t)
	repo, _, _ := sessionWithChanges(t, f, "Add the parser")
	session := NewSession("test", false, f.dirs)
	now := time.Now()
	session.Read(f.statusFile, now)
	moved := filepath.Join(f.dirs.ClaudeProjects, "q", "test.jsonl")
	writeFile(t, moved, "")
	original := filepath.Join(f.dirs.ClaudeProjects, "p", "test.jsonl")
	text, _ := os.ReadFile(original)
	os.Remove(original)
	elsewhere := filepath.Join(f.home, "elsewhere")
	writeFile(t, moved, string(text)+`{"cwd":"`+elsewhere+`","timestamp":"2026-12-07T11:00:00Z","message":{"content":[]}}`+"\n")
	session.Read(f.statusFile, now.Add(time.Second))
	session.Read(f.statusFile, now.Add(2*time.Second))
	snapshot := session.Snapshot()
	if snapshot.FirstCwd != repo.root || snapshot.LatestCwd != elsewhere {
		t.Errorf("cwd = %q, latest = %q", snapshot.FirstCwd, snapshot.LatestCwd)
	}
}

func TestLatestCwdIgnoresADirectoryInsideTheStateDir(t *testing.T) {
	f := newFixture(t)
	repo, _, _ := sessionWithChanges(t, f, "Add the parser")
	plans := filepath.Join(f.dirs.State, "home", "plans")
	transcript := filepath.Join(f.dirs.ClaudeProjects, "p", "test.jsonl")
	text, _ := os.ReadFile(transcript)
	writeFile(t, transcript, string(text)+`{"cwd":"`+plans+`","timestamp":"2026-12-07T11:00:00Z","message":{"content":[]}}`+"\n")
	session := NewSession("test", false, f.dirs)
	session.Read(f.statusFile, time.Now())
	if latest := session.Snapshot().LatestCwd; latest != repo.root {
		t.Errorf("latest = %q", latest)
	}
}

func TestAKimiSessionsEditsComeFromItsWireTranscript(t *testing.T) {
	f := newFixture(t)
	const sessionID = "session_c092e50a-bff7-4cda-a354-68b0439cf84d"
	work := newRepo(t, filepath.Join(f.home, "work"), "main")
	work.write("notes.txt", "REPLACE-ME line\n")
	work.commit("Before the session")
	work.write("notes.txt", "EDITED line\n")
	work.write("marked.txt", "hello")
	work.write("unrelated.txt", "not written by the session\n")
	wire, err := os.ReadFile(filepath.Join("..", "..", "tests", "fixtures", "kimi-code-2.9.1", "wire.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	sessionDir := filepath.Join(f.dirs.KimiHome, "sessions", "wd_work_0", sessionID)
	writeFile(t, filepath.Join(sessionDir, "agents", "main", "wire.jsonl"),
		strings.NewReplacer("{work}", work.root, "{state}", f.dirs.State, "{home}", f.home).Replace(string(wire)))
	writeJSONLines(t, filepath.Join(f.dirs.KimiHome, "session_index.jsonl"),
		map[string]any{"sessionId": "session_other", "sessionDir": filepath.Join(f.home, "nowhere")},
		map[string]any{"sessionId": sessionID, "sessionDir": sessionDir, "workDir": work.root},
	)
	writeJSONLines(t, filepath.Join(sessionDir, "state.json"), map[string]any{"id": sessionID, "title": "t", "cwd": work.root, "createdAt": 1796700000000})
	statusFile := filepath.Join(f.dirs.State, sessionID+".md")
	session := NewSession(sessionID, true, f.dirs)
	repos := session.Read(statusFile, time.Now())
	if len(repos) != 1 || repos[0].Root != work.root {
		t.Fatalf("repos = %+v", repos)
	}
	want := []ChangedFile{{"notes.txt", "1", "1"}, {"marked.txt", "new", ""}}
	if !reflect.DeepEqual(repos[0].Uncommitted, want) {
		t.Errorf("uncommitted = %+v", repos[0].Uncommitted)
	}
	if got := session.firstTouched; !reflect.DeepEqual(got, map[string]string{
		work.path("notes.txt"):  "2026-12-08T10:00:16.189000+00:00",
		work.path("marked.txt"): "2026-12-08T10:00:38.721000+00:00",
	}) {
		t.Errorf("first touched = %v", got)
	}
	if snapshot := session.Snapshot(); snapshot.FirstCwd != work.root || snapshot.LatestCwd != work.root || session.startedAt != "2026-12-08T03:20:00+00:00" {
		t.Errorf("cwd = %q, latest = %q, started at %q", snapshot.FirstCwd, snapshot.LatestCwd, session.startedAt)
	}
}

func TestReviewedFilesShowOnlyWhatChangedSinceTheirReview(t *testing.T) {
	f := newFixture(t)
	repo, _, _ := sessionWithChanges(t, f, "Add the parser")
	session := NewSession("test", false, f.dirs)
	now := time.Now()
	files := session.Read(f.statusFile, now)[0].FilesSinceReview
	blobs := StoreFileBlobs(files)
	if len(blobs) != 2 || blobs[FileKey{repo.root, "parser.py"}] != StoreFileBlob(repo.root, "parser.py") {
		t.Fatalf("blobs = %v", blobs)
	}
	if err := MarkReviewed(f.statusFile, map[FileKey]string{{repo.root, "parser.py"}: blobs[FileKey{repo.root, "parser.py"}]}); err != nil {
		t.Fatal(err)
	}
	if got := ReviewedVersions(f.statusFile); len(got) != 1 || got[repo.root+"\tparser.py"] == "" {
		t.Errorf("reviewed = %v", got)
	}
	parser := fileNamed(t, session.Read(f.statusFile, now.Add(time.Second))[0].FilesSinceReview, "parser.py")
	if !parser.Reviewed || !parser.EverReviewed || parser.Added != "0" || parser.Removed != "0" || parser.Base != blobs[parser.Key()] {
		t.Errorf("reviewed parser.py = %+v", *parser)
	}
	if document := FileDiffDocument(parser, FileDiff(parser, ScopeSinceReview), session.ShownPath, 0, ""); !strings.HasSuffix(document.Text, "No changes since your review.") {
		t.Errorf("document = %q", document.Text)
	}

	repo.write("parser.py", "one\ntwo\nthree\nfour\n")
	repos := session.Read(f.statusFile, now.Add(2*time.Second))
	parser = fileNamed(t, repos[0].FilesSinceReview, "parser.py")
	if parser.Reviewed || !parser.EverReviewed || parser.Added != "1" || parser.Removed != "0" {
		t.Errorf("parser.py edited after its review = %+v", *parser)
	}
	diff := FileDiff(parser, ScopeSinceReview)
	if !strings.Contains(diff, "+four") || strings.Contains(diff, "+three") {
		t.Errorf("diff since review = %q", diff)
	}
	// The branch scope marks it changed since its review too.
	if branchParser := fileNamed(t, repos[0].BranchFiles, "parser.py"); branchParser.Reviewed || !branchParser.EverReviewed {
		t.Errorf("branch parser.py = %+v", *branchParser)
	}
}

func TestTheBranchScopeFallsBackToMasterAndAChosenBaseNamesAnotherRef(t *testing.T) {
	f := newFixture(t)
	repo, _, _ := sessionWithChanges(t, f, "Add the parser")
	repo.git("checkout", "-q", "-b", "feature")
	repo.git("branch", "-q", "-D", "main")
	repo.git("branch", "master", strings.TrimSpace(repo.git("rev-list", "--max-parents=0", "HEAD")))
	session := NewSession("test", false, f.dirs)
	now := time.Now()
	branchTitle := func(at time.Duration) (string, []*ScopedFile) {
		t.Helper()
		repos := session.Read(f.statusFile, now.Add(at))
		snapshot := session.Snapshot()
		var files []*ScopedFile
		if len(repos) > 0 {
			files = FilesInScope(repos, ScopeBranch)
		}
		return HeaderLine(ScopeBranch, files, 1, 0, nil, BranchScopeTitle(snapshot.BranchRanges)), files
	}
	// A line committed in the session and one not yet, and the new file, whose lines aren't counted.
	line, files := branchTitle(0)
	if line != "Since master · 2 files ·"+Glue+"+2"+Glue+"−0 · Esc back to the status" {
		t.Errorf("status line = %q", line)
	}
	if diff := FileDiff(fileNamed(t, files, "parser.py"), ScopeBranch); !strings.Contains(diff, "+two") || !strings.Contains(diff, "+three") {
		t.Errorf("branch diff = %q", diff)
	}
	chooseBase := func(base string) {
		t.Helper()
		if err := ChangeChosenRange(f.statusFile, repo.root, func(r *ChosenRange) { r.Base = base }); err != nil {
			t.Fatal(err)
		}
	}
	chooseBase("main")
	if line, _ := branchTitle(time.Second); !strings.HasPrefix(line, "No main in repo · 0 files") {
		t.Errorf("status line = %q", line)
	}
	if text := EmptyScopeText(ScopeBranch, false, session.Snapshot().BranchRanges); text != "No repo has a base to compare with; /base names one." {
		t.Errorf("empty scope text = %q", text)
	}
	chooseBase("HEAD")
	line, files = branchTitle(2 * time.Second)
	if line != "HEAD..working-copy · 2 files ·"+Glue+"+1"+Glue+"−0 · Esc back to the status" {
		t.Errorf("status line = %q", line)
	}
	if diff := FileDiff(fileNamed(t, files, "parser.py"), ScopeBranch); strings.Contains(diff, "+two") || !strings.Contains(diff, "+three") {
		t.Errorf("branch diff = %q", diff)
	}
	chooseBase("")
	if line, _ := branchTitle(3 * time.Second); !strings.HasPrefix(line, "Since master") || len(ReadChosenRanges(f.statusFile)) != 0 {
		t.Errorf("status line = %q, ranges %v", line, ReadChosenRanges(f.statusFile))
	}
}

func TestTheBranchScopeComparesWithMainFirst(t *testing.T) {
	f := newFixture(t)
	repo, _, _ := sessionWithChanges(t, f, "Add the parser")
	repo.git("branch", "master")
	repo.git("checkout", "-q", "-b", "feature")
	session := NewSession("test", false, f.dirs)
	session.Read(f.statusFile, time.Now())
	if title := BranchScopeTitle(session.Snapshot().BranchRanges); title != "Since main" {
		t.Errorf("title = %q", title)
	}
}

func TestGitStatusPathsListsEveryPathAndARenamedFileByItsNewPath(t *testing.T) {
	status := "# branch.oid 1234\x00# branch.head main\x00" +
		"1 .M N... 100644 100644 100644 aaaa aaaa a file.go\x00" +
		"2 R. N... 100644 100644 100644 bbbb bbbb R100 new name.go\x00old name.go\x00" +
		"u UU N... 100644 100644 100644 100644 cccc dddd eeee both.go\x00" +
		"? scratch.txt\x00"
	want := []string{"a file.go", "new name.go", "both.go", "scratch.txt"}
	if got := gitStatusPaths(status); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestARenamedFileIsDiffedAsTheOldFileRemovedAndTheNewOneAdded(t *testing.T) {
	f := newFixture(t)
	repo := newRepo(t, filepath.Join(f.home, "repo"), "main")
	repo.write("old.txt", "one\n")
	repo.write("kept.txt", "two\n")
	start := repo.commit("Before the session")
	repo.git("checkout", "-q", "-b", "feature")
	repo.git("mv", "old.txt", "new.txt")
	commit := repo.commit("Rename")
	repo.git("mv", "kept.txt", "staged.txt")
	f.writeStarts(t, map[string]string{repo.root: start})
	f.writeTranscript(t, map[string]any{"cwd": repo.root, "timestamp": "2026-12-07T10:00:00Z"})
	session := NewSession("test", false, f.dirs)
	repos := session.Read(f.statusFile, time.Now())
	committed := map[string]string{"new.txt": "+one", "old.txt": "-one"}
	staged := map[string]string{"staged.txt": "+two", "kept.txt": "-two"}
	for scope, diffs := range map[Scope][]map[string]string{
		ScopeSinceReview: {committed, staged}, ScopeBranch: {committed, staged}, ScopeUncommitted: {staged},
	} {
		files := FilesInScope(repos, scope)
		for _, want := range diffs {
			for path, line := range want {
				if diff := FileDiff(fileNamed(t, files, path), scope); !strings.Contains(diff, "\n"+line+"\n") {
					t.Errorf("%s's diff in the %s scope = %q", path, scope, diff)
				}
			}
		}
	}
	for opened, headings := range map[string][]string{commit: {"## new.txt", "## old.txt"}, "": {"## staged.txt", "## kept.txt"}} {
		document := DiffDocument(repo.root, opened, session.ShownPath)
		for _, heading := range headings {
			if !strings.Contains(document.Text, "\n"+heading+"\n") {
				t.Errorf("document lacks %q:\n%s", heading, document.Text)
			}
		}
	}
}

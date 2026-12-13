package state

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestProjectNameOfRemoteNamesEveryAddressOfARepoAlike(t *testing.T) {
	for _, url := range []string{
		"git@github.com:team/app.git",
		"https://github.com/team/app",
		"https://user@GitHub.com/team/app.git/",
		"ssh://git@github.com:22/team/app.git",
	} {
		if got := ProjectNameOfRemote(url); got != "github.com-team-app" {
			t.Errorf("ProjectNameOfRemote(%q) = %q", url, got)
		}
	}
	if got := ProjectNameOfRemote("ssh://desktop/home/someone/src/app"); got != "desktop-home-someone-src-app" {
		t.Errorf("an ssh remote with a path: %q", got)
	}
	if got := ProjectNameOfRemote("/srv/git/notes.git"); got != "-srv-git-notes" {
		t.Errorf("a local remote: %q", got)
	}
}

func TestRemoteHostPathWritesEveryAddressOfARepoAsHostColonPath(t *testing.T) {
	for url, want := range map[string]string{
		"git@github.com:team/app.git":           "github.com:team/app",
		"https://github.com/team/app.git":       "github.com:team/app",
		"https://user@GitHub.com/team/app.git/": "github.com:team/app",
		"ssh://git@github.com:22/team/app.git":  "github.com:team/app",
		"ssh://desktop/home/someone/src/app":    "desktop:home/someone/src/app",
		"/srv/git/notes.git":                    "/srv/git/notes",
	} {
		if got := RemoteHostPath(url); got != want {
			t.Errorf("RemoteHostPath(%q) = %q, want %q", url, got, want)
		}
	}
}

func TestTheHomeNamesTheSameProjectOnEveryMachine(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := ProjectNameOfPath(home); got != "home" {
		t.Errorf("the home itself: %q", got)
	}
	if got := ProjectNameOfPath(filepath.Join(home, "Work", "notes")); got != "home-Work-notes" {
		t.Errorf("a directory under it: %q", got)
	}
	if got := ProjectNameOfPath("/opt/tools"); got != "-opt-tools" {
		t.Errorf("a directory outside it: %q", got)
	}
	for path, want := range map[string]string{
		"/Users/someone/Personal/notes": "~/Personal/notes",
		"/home/someone/src/app":         "~/src/app",
		"/var/home/someone/x":           "~/x",
		"/root":                         "~",
		`C:\Users\someone\src\app`:      "~/src/app",
		"/mnt/c/Users/someone/src":      "/mnt/c/Users/someone/src",
		filepath.Join(home, "notes"):    "~/notes",
	} {
		if got := TildePath(path); got != want {
			t.Errorf("TildePath(%q) = %q, want %q", path, got, want)
		}
	}
	if got := LocalPath("~/src/app"); got != filepath.Join(home, "src", "app") {
		t.Errorf("LocalPath: %q", got)
	}
}

func TestAJJWorkspaceSharesItsRepoMainWorkspacesProject(t *testing.T) {
	if _, err := exec.LookPath("jj"); err != nil {
		t.Skip("no jj")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("JJ_CONFIG", filepath.Join(home, "jj.toml"))
	os.WriteFile(filepath.Join(home, "jj.toml"), []byte("[user]\nname = \"t\"\nemail = \"t@example.com\"\n"), 0o644)
	main := filepath.Join(home, "Personal", "app")
	os.MkdirAll(main, 0o755)
	run(t, home, "jj", "git", "init", "--colocate", main)
	run(t, main, "git", "remote", "add", "origin", "git@github.com:someone/app.git")
	run(t, main, "jj", "workspace", "add", filepath.Join(home, "Personal", "app-feature"))
	for _, dir := range []string{main, filepath.Join(main, "sub"), filepath.Join(home, "Personal", "app-feature")} {
		os.MkdirAll(dir, 0o755)
		if got := ProjectName(dir); got != "github.com-someone-app" {
			t.Errorf("ProjectName(%s) = %q", dir, got)
		}
	}
}

func TestARepoWithoutOriginIsNamedByItsMainWorktreesPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	repo := filepath.Join(home, "Personal", "notes")
	run(t, home, "git", "init", "-q", repo)
	os.MkdirAll(filepath.Join(repo, "deep"), 0o755)
	if got := ProjectName(filepath.Join(repo, "deep")); got != "home-Personal-notes" {
		t.Errorf("ProjectName = %q", got)
	}
}

func TestProjectDirFollowsAMovedProject(t *testing.T) {
	state := t.TempDir()
	os.MkdirAll(filepath.Join(state, "old"), 0o755)
	os.WriteFile(filepath.Join(state, "old", MovedToFile), []byte("new\n"), 0o644)
	if got := ProjectDirIn(state, "old"); got != filepath.Join(state, "new") {
		t.Errorf("ProjectDirIn = %q", got)
	}
}

func TestASessionIsFoundByItsIDInWhicheverProjectItsFolderIs(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	statusFile, err := CreateSessionFolder("abc", home, "# Goal\n")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(home, "state", "pitwall", "home", "abc", StatusFileName); statusFile != want {
		t.Errorf("CreateSessionFolder = %q, want %q", statusFile, want)
	}
	if got := StatusFile("abc"); got != statusFile {
		t.Errorf("StatusFile = %q", got)
	}
	if got := SessionFile(statusFile, "inbox"); got != filepath.Join(filepath.Dir(statusFile), "inbox") {
		t.Errorf("SessionFile = %q", got)
	}
	if got := StatusFileOf(SessionFile(statusFile, "inbox"), "inbox"); got != statusFile {
		t.Errorf("StatusFileOf = %q", got)
	}
	if SessionIDOf(statusFile) != "abc" || StartDir(statusFile) != home {
		t.Errorf("SessionIDOf = %q, StartDir = %q", SessionIDOf(statusFile), StartDir(statusFile))
	}
	if record := ReadProjectRecord(ProjectDirOf(statusFile)); record.NamedFrom != "~" || len(record.Checkouts[Hostname()]) != 1 {
		t.Errorf("project record: %+v", record)
	}
	moved := filepath.Join(home, "state", "pitwall", "elsewhere", "abc")
	os.MkdirAll(filepath.Dir(moved), 0o755)
	os.Rename(filepath.Dir(statusFile), moved)
	os.Symlink(moved, filepath.Dir(statusFile))
	if got := SessionDir("abc"); got != moved {
		t.Errorf("after a move, SessionDir = %q, want %q", got, moved)
	}
}

func TestASessionFolderThePaneMadeFirstGetsAStatusFileAndKeepsItsInbox(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	inbox := filepath.Join(home, "state", "pitwall", "home", "abc", "inbox")
	os.MkdirAll(filepath.Dir(inbox), 0o755)
	os.WriteFile(inbox, []byte("typed before the hook ran\n"), 0o644)
	statusFile, err := CreateSessionFolder("abc", home, "# Goal\n")
	if err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(statusFile); string(text) != "# Goal\n" || StartDir(statusFile) != home {
		t.Errorf("status %q, start dir %q", text, StartDir(statusFile))
	}
	if text, _ := os.ReadFile(inbox); string(text) != "typed before the hook ran\n" {
		t.Errorf("inbox %q", text)
	}
}

func TestAStatusFileFromBeforeSessionFoldersKeepsItsName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("XDG_STATE_HOME", home)
	flat := filepath.Join(home, "pitwall", "old.md")
	os.MkdirAll(filepath.Dir(flat), 0o755)
	os.WriteFile(flat, nil, 0o644)
	if got := StatusFile("old"); got != flat {
		t.Errorf("StatusFile = %q", got)
	}
	if got := SessionFile(flat, "inbox"); got != filepath.Join(home, "pitwall", "old.inbox") {
		t.Errorf("SessionFile = %q", got)
	}
}

func run(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command(args[0], args[1:]...)
	command.Dir = dir
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
}

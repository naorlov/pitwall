package projects

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"pitwall/internal/state"
)

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// files are the files under dir, by their path in it, following no link.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var found []string
	filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			relative, _ := filepath.Rel(dir, path)
			found = append(found, relative)
		}
		return nil
	})
	return found
}

func TestASessionMovesWithThePlansAndArtifactsItOwnsAndLeavesALink(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	home, repo := state.ProjectDir("home"), state.ProjectDir("github.com-someone-app")
	statusFile := filepath.Join(home, "mine", "status.md")
	write(t, statusFile, "# Goal\n")
	write(t, filepath.Join(home, "plans", "cache.md"), "# Cache\n")
	write(t, filepath.Join(home, "plans", "cache.owner"), "mine\n")
	write(t, filepath.Join(home, "plans", "cache.rounds.json"), "{}\n")
	write(t, filepath.Join(home, "plans", "1-old.approved.md"), "# Old\n")
	write(t, filepath.Join(home, "plans", "1-old.approved.owner"), "mine\n")
	write(t, filepath.Join(home, "plans", "2-theirs.approved.md"), "# Theirs\n")
	write(t, filepath.Join(home, "plans", "2-theirs.approved.owner"), "other\n")
	write(t, filepath.Join(home, "artifacts", "merge.md"), "# Merge\n")
	write(t, filepath.Join(home, "artifacts", "merge.owner"), "mine\n")
	write(t, filepath.Join(home, "artifacts", "merge.versions", "1.md"), "# Merge\n")
	write(t, filepath.Join(repo, "plans", "cache.md"), "# Their cache\n")
	write(t, filepath.Join(repo, "plans", "4-x.rejected.md"), "# X\n")

	moved, moves, err := MoveSession(statusFile, repo)
	if err != nil {
		t.Fatal(err)
	}
	if moved != filepath.Join(repo, "mine", "status.md") || read(t, moved) != "# Goal\n" || state.SessionDir("mine") != filepath.Dir(moved) {
		t.Fatalf("the session is at %s", moved)
	}
	if target, err := os.Readlink(filepath.Join(home, "mine")); err != nil || target != filepath.Dir(moved) {
		t.Errorf("the link left behind: %q, %v", target, err)
	}
	if got := files(t, repo); !slices.Equal(got, []string{
		"artifacts/merge.md", "artifacts/merge.owner", "artifacts/merge.versions/1.md",
		"mine/status.md",
		"plans/4-x.rejected.md", "plans/5-old.approved.md", "plans/5-old.approved.owner",
		"plans/cache-2.md", "plans/cache-2.owner", "plans/cache-2.rounds.json", "plans/cache.md",
	}) {
		t.Errorf("the project it moved to holds %q", got)
	}
	if got := files(t, filepath.Join(home, "plans")); !slices.Equal(got, []string{"2-theirs.approved.md", "2-theirs.approved.owner"}) {
		t.Errorf("another session's plan moved too, or the session's stayed: %q", got)
	}
	if moves[filepath.Join(home, "plans", "cache.md")] != filepath.Join(repo, "plans", "cache-2.md") {
		t.Errorf("the moves: %v", moves)
	}
}

func TestAProjectMovesIntoAnotherWhollyAndLeavesOnlyWhereItWent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	gitlab, github := state.ProjectDir("gitlab.com-team-app"), state.ProjectDir("github.com-team-app")
	write(t, filepath.Join(gitlab, "s1", "status.md"), "# Goal\n")
	write(t, filepath.Join(gitlab, "plans", "1-api.approved.md"), "# API\n")
	write(t, filepath.Join(gitlab, "plans", "2-ui.approved.md"), "# UI\n")
	write(t, filepath.Join(gitlab, "plans", "ui.md"), "# UI again\n")
	write(t, filepath.Join(gitlab, "plans", "archive", "3-db.approved.md"), "# DB\n")
	write(t, filepath.Join(gitlab, "plans", "3-db.approved.answered"), "1\n")
	write(t, filepath.Join(gitlab, "artifacts", "archive", "runbook.md"), "# Runbook\n")
	write(t, filepath.Join(gitlab, "artifacts", "runbook.answered"), "1\n")
	write(t, filepath.Join(gitlab, "later", "2026-12-01-100000.md"), "See "+filepath.Join(gitlab, "plans", "2-ui.approved.md")+"\n")
	write(t, filepath.Join(gitlab, "later", "2026-12-01-100000.plan", "plan.md"), "# Stashed\n")
	write(t, filepath.Join(gitlab, "later", "dropped", "2026-11-01-100000.md"), "Dropped\n")
	state.WriteProjectRecord(gitlab, state.ProjectRecord{NamedFrom: "git@gitlab.com:team/app.git", Checkouts: map[string][]string{"desktop": {"~/Work/app"}}})
	write(t, filepath.Join(github, "s2", "status.md"), "# Goal\n")
	write(t, filepath.Join(github, "plans", "1-ui.approved.md"), "# Their UI\n")
	write(t, filepath.Join(github, "later", "2026-12-01-100000.md"), "Theirs\n")
	state.WriteProjectRecord(github, state.ProjectRecord{NamedFrom: "git@github.com:team/app.git", Checkouts: map[string][]string{"mac": {"~/src/app"}}})

	if _, err := MoveProject(gitlab, github); err != nil {
		t.Fatal(err)
	}
	if got := files(t, github); !slices.Equal(got, []string{
		"artifacts/archive/runbook.md", "artifacts/runbook.answered",
		"later/2026-12-01-100000-2.md", "later/2026-12-01-100000-2.plan/plan.md", "later/2026-12-01-100000.md",
		"later/dropped/2026-11-01-100000.md",
		"plans/1-ui.approved.md", "plans/2-api.approved.md", "plans/3-ui-3.approved.md", "plans/4-db.approved.answered",
		"plans/archive/4-db.approved.md", "plans/ui-2.md",
		"project.json", "s1/status.md", "s2/status.md",
	}) {
		t.Errorf("the merged project holds %q", got)
	}
	if got := read(t, filepath.Join(github, "later", "2026-12-01-100000-2.md")); got != "See "+filepath.Join(github, "plans", "3-ui-3.approved.md")+"\n" {
		t.Errorf("the idea naming a moved plan reads %q", got)
	}
	record := state.ReadProjectRecord(github)
	if record.NamedFrom != "git@github.com:team/app.git" || len(record.Checkouts) != 2 {
		t.Errorf("the merged record: %+v", record)
	}
	if got := files(t, gitlab); !slices.Equal(got, []string{"moved-to", "s1"}) || strings.TrimSpace(read(t, filepath.Join(gitlab, "moved-to"))) != "github.com-team-app" {
		t.Errorf("the project moved keeps %q", got)
	}
	if _, err := os.Readlink(filepath.Join(gitlab, "s1")); err != nil {
		t.Errorf("no link where the session's folder was: %v", err)
	}
	if state.ProjectDir("gitlab.com-team-app") != github {
		t.Error("the project moved doesn't lead to the one it moved into")
	}
}

func TestAProjectIsNamedByItsNameARemotesURLOrACheckoutsPath(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	repo := filepath.Join(os.Getenv("HOME"), "src", "app")
	os.MkdirAll(repo, 0o755)
	for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "remote", "add", "origin", "https://gitlab.com/team/app.git"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	for arg, want := range map[string]string{
		"github.com-team-app":         "github.com-team-app",
		"git@github.com:team/app.git": "github.com-team-app",
		"https://github.com/team/app": "github.com-team-app",
		"~/src/app":                   "gitlab.com-team-app",
		filepath.Join(repo, "."):      "gitlab.com-team-app",
	} {
		if got, err := ProjectNameFromArg(arg); err != nil || got != want {
			t.Errorf("ProjectNameFromArg(%q) = %q, %v", arg, got, err)
		}
	}
	if _, err := ProjectNameFromArg("~/src/missing"); err == nil {
		t.Error("a checkout that isn't there names a project")
	}
}

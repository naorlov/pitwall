package install

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// normalised reads JSON files back in setup's format, so a file a user wrote compactly compares
// with what uninstall writes.
func normalised(t *testing.T, files map[string]entry) map[string]entry {
	t.Helper()
	for path, file := range files {
		if strings.HasSuffix(path, ".json") && file.mode.IsRegular() {
			value, err := parseJSON([]byte(file.text))
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			file.text = string(formatJSON(value)) + "\n"
			files[path] = file
		}
	}
	return files
}

func installOfKind(t *testing.T, root string, kind Kind) Install {
	t.Helper()
	switch kind {
	case Homebrew:
		install := HomebrewInstall(filepath.Join(root, "homebrew"))
		return fakeInstall(t, install.Dir, Homebrew)
	case AUR:
		return fakeInstall(t, filepath.Join(root, "usr", "share", "pitwall"), AUR)
	case NPM:
		return fakeInstall(t, filepath.Join(root, "npm", "lib", "node_modules", "@naorlov", "pitwall-linux-x64"), NPM)
	}
	return fakeInstall(t, filepath.Join(root, "share", "pitwall"), kind)
}

// Setup, then uninstall, leaves every file in the home as it was, for each install kind.
func TestUninstallUndoesSetup(t *testing.T) {
	for _, kind := range []Kind{Clone, Release, Homebrew, AUR, NPM} {
		for name, files := range homeFixtures {
			t.Run(string(kind)+"/"+name, func(t *testing.T) {
				root := t.TempDir()
				install := installOfKind(t, root, kind)
				if kind == Clone {
					gitInit(t, install.Dir)
				}
				home := testHome(t, root, "claude", "kimi", "pi")
				writeFiles(t, home, files)
				before := normalised(t, snapshot(t, home))
				if name == "an old install's hooks and copied section" {
					// The old install's hooks go too.
					before[".claude/settings.json"] = entry{0o600, "{}\n"}
				}
				if name == "agents' files of their own" {
					// So does the copy of the instructions an old install left between the markers.
					before[".pi/agent/AGENTS.md"] = entry{0o600, "# pi rules\n\nafter\n"}
				}
				if _, err := Setup(install, Options{}); err != nil {
					t.Fatal(err)
				}
				// The plugins' marketplace, as claude would record it.
				writeFiles(t, home, map[string]string{".claude/plugins/known_marketplaces.json": `{"pitwall": {"installLocation": "` + install.Dir + `"}}`})
				report, err := Uninstall(install, UninstallOptions{KeepBinary: kind != Clone && kind != Release})
				if err != nil {
					t.Fatal(err)
				}
				os.Remove(filepath.Join(home, ".claude", "plugins", "known_marketplaces.json"))
				os.Remove(filepath.Join(home, ".claude", "plugins"))
				after := normalised(t, snapshot(t, home))
				// Setup makes these folders, as install.sh did, and uninstall leaves them.
				for _, dir := range []string{".claude", ".claude/bin", ".local/state", ".local/state/pitwall", ".kimi-code", ".pi", ".pi/agent"} {
					if _, ok := before[dir]; !ok {
						delete(after, dir)
					}
				}
				diffSnapshots(t, before, after)
				if exists(install.Dir) != (kind != Clone && kind != Release) {
					t.Errorf("%s left %s: %v", kind, install.Dir, exists(install.Dir))
				}
				if len(report.BackedUp) == 0 || !strings.HasPrefix(report.Backups, filepath.Join(home, ".local", "share", "pitwall-backups")) {
					t.Errorf("backups %s %q", report.Backups, report.BackedUp)
				}
				for _, copy := range report.BackedUp {
					if _, err := os.Lstat(copy); err != nil {
						t.Error(err)
					}
				}
				log, _ := os.ReadFile(filepath.Join(root, "agents.log"))
				for _, want := range []string{"claude plugin marketplace remove pitwall", "pi remove " + install.Dir} {
					if !strings.Contains(string(log), want) {
						t.Errorf("agents ran\n%s\nwithout %s", log, want)
					}
				}
			})
		}
	}
}

func gitInit(t *testing.T, dir string) {
	t.Helper()
	os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module pitwall\n"), 0o644)
	remote := dir + "-remote.git"
	for _, args := range [][]string{
		{"init", "-q", "--bare", remote},
		{"-C", dir, "init", "-q", "-b", "main"},
		{"-C", dir, "add", "."},
		{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "commit", "-qm", "c"},
		{"-C", dir, "remote", "add", "origin", remote},
		{"-C", dir, "push", "-q", "-u", "origin", "main"},
	} {
		if output, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
}

func TestUninstallKeepsAClonesOwnWorkAndOtherLinks(t *testing.T) {
	root := t.TempDir()
	install := installOfKind(t, root, Clone)
	gitInit(t, install.Dir)
	home := testHome(t, root)
	os.WriteFile(filepath.Join(install.Dir, "instructions.md"), []byte("changed\n"), 0o644)
	other := fakeInstall(t, filepath.Join(root, "other"), Clone)
	os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o755)
	os.Symlink(other.Binary, filepath.Join(home, ".local", "bin", "pitwall"))
	if _, err := Setup(install, Options{}); err != nil {
		t.Fatal(err)
	}
	report, err := Uninstall(install, UninstallOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !exists(install.Dir) || !strings.Contains(strings.Join(report.Notes, "\n"), "changes not committed") {
		t.Errorf("clone removed, or no reason given: %q", report.Notes)
	}
	if target, _ := os.Readlink(filepath.Join(home, ".local", "bin", "pitwall")); target != other.Binary {
		t.Errorf("the link into another pitwall became %q", target)
	}
	if exists(filepath.Join(home, ".claude", "bin", "pitwall")) {
		t.Error("~/.claude/bin/pitwall stayed")
	}
}

func TestUninstallDryRunChangesNothing(t *testing.T) {
	root := t.TempDir()
	install := installOfKind(t, root, Release)
	home := testHome(t, root, "claude", "kimi", "pi")
	writeFiles(t, home, homeFixtures["a status line of their own"])
	if _, err := Setup(install, Options{}); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, home)
	os.Remove(filepath.Join(root, "agents.log"))
	report, err := Uninstall(install, UninstallOptions{Options: Options{DryRun: true}, Purge: true})
	if err != nil {
		t.Fatal(err)
	}
	diffSnapshots(t, before, snapshot(t, home))
	if len(report.Changes) == 0 || report.Backups != "" || exists(filepath.Join(root, "agents.log")) || !exists(install.Dir) || ReadRecord() == nil {
		t.Errorf("dry run: %+v", report)
	}
}

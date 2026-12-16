package install

import (
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fakeAgents puts claude, kimi and pi on a PATH of their own, each logging its arguments.
func fakeAgents(t *testing.T, dir string, names ...string) string {
	t.Helper()
	bin := filepath.Join(dir, "fake-bin")
	os.MkdirAll(bin, 0o755)
	versions := map[string]string{"claude": "2.1.0 (Claude Code)", "kimi": "kimi, version 2.9.1", "pi": "1.10.0"}
	for _, name := range names {
		script := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo '" + versions[name] + "'; exit 0; fi\necho \"" + name + " $*\" >> " + filepath.Join(dir, "agents.log") + "\n"
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return bin
}

// fakeInstall makes an install folder in the repo's layout, with a binary that is a shell script.
func fakeInstall(t *testing.T, dir string, kind Kind) Install {
	t.Helper()
	for path, text := range map[string]string{
		"instructions.md":        "## Live session status\n\nWatch the status.\n",
		"build/pitwall":          "#!/bin/sh\necho pitwall\n",
		"build/garage":           "#!/bin/sh\necho garage\n",
		"bin/pitwall-inbox-wait": "#!/bin/sh\n",
		"package.json":           "{}\n",
	} {
		os.MkdirAll(filepath.Join(dir, filepath.Dir(path)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, path), []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return Install{Kind: kind, Dir: dir, Binary: filepath.Join(dir, "build", "pitwall")}
}

// testHome points HOME at a new folder with PATH holding only the fake agents and the system's
// tools, and gives the folder.
func testHome(t *testing.T, root string, agentNames ...string) string {
	t.Helper()
	home := filepath.Join(root, "home")
	os.MkdirAll(filepath.Join(home, ".local", "bin"), 0o755)
	for _, name := range []string{"XDG_STATE_HOME", "XDG_DATA_HOME", "KIMI_CODE_HOME", "PI_CODING_AGENT_DIR", "PITWALL_CLONE_DIR"} {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", strings.Join([]string{fakeAgents(t, root, agentNames...), filepath.Join(home, ".local", "bin"), "/usr/bin", "/bin"}, ":"))
	return home
}

// runInstallScript runs the last install.sh that set the agents up itself, in Python, as clone
// installs ran it before releases, from the point after it clones and builds, on the install folder.
func runInstallScript(t *testing.T, install Install) string {
	t.Helper()
	script, err := os.ReadFile("testdata/install-with-python-setup.sh")
	if err != nil {
		t.Fatal(err)
	}
	text := string(script)
	start := strings.Index(text, "if [ -d \"$dir/.git\" ]")
	build := strings.Index(text, "(cd \"$dir\" && go build")
	end := build + strings.Index(text[build:], "\n") + 1
	text = text[:start] + text[end:]
	command := exec.Command("sh", "-c", text+"\npython3 - <<'EOF'"+addNewerHooksScript+"EOF\n")
	command.Env = append(os.Environ(), "PITWALL_CLONE_DIR="+install.Dir)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("install.sh: %v\n%s", err, output)
	}
	return string(output)
}

// addNewerHooksScript adds to settings.json the hooks setup gained after install.sh 0.4.27, as
// that script adds its own.
const addNewerHooksScript = `
import json
from pathlib import Path
path = Path.home() / ".claude" / "settings.json"
settings = json.loads(path.read_text())
groups = settings.setdefault("hooks", {}).setdefault("StopFailure", [])
if not any(hook.get("command") == "~/.claude/bin/pitwall gate" for group in groups for hook in group.get("hooks", [])):
    groups.append({"hooks": [{"type": "command", "command": "~/.claude/bin/pitwall gate"}]})
path.write_text(json.dumps(settings, indent=2) + "\n")
`

type entry struct {
	mode fs.FileMode
	text string
}

// snapshot is every file under dir, by path, with links as their targets, but setup's record and
// the fake agents' log.
func snapshot(t *testing.T, dir string) map[string]entry {
	t.Helper()
	files := map[string]entry{}
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		relative, _ := filepath.Rel(dir, path)
		switch relative {
		case ".local/share/pitwall-setup.json", ".local/share/pitwall-backups":
			return fs.SkipDir
		case ".local/share":
			return nil
		}
		info, _ := os.Lstat(path)
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(path)
			files[relative] = entry{fs.ModeSymlink, target}
		case info.IsDir():
			files[relative] = entry{fs.ModeDir, ""}
		default:
			data, _ := os.ReadFile(path)
			files[relative] = entry{info.Mode().Perm(), string(data)}
		}
		return nil
	})
	return files
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	if err := os.CopyFS(to, os.DirFS(from)); err != nil {
		t.Fatal(err)
	}
	// CopyFS follows links and drops modes; put them back.
	filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		relative, _ := filepath.Rel(from, path)
		if d.Type()&fs.ModeSymlink != 0 {
			target, _ := os.Readlink(path)
			os.RemoveAll(filepath.Join(to, relative))
			os.Symlink(target, filepath.Join(to, relative))
		} else if info, err := d.Info(); err == nil {
			os.Chmod(filepath.Join(to, relative), info.Mode().Perm())
		}
		return nil
	})
}

func diffSnapshots(t *testing.T, want, got map[string]entry) {
	t.Helper()
	for _, path := range slices.Sorted(maps.Keys(want)) {
		if got[path] != want[path] {
			t.Errorf("%s:\nwant %v %q\ngot  %v %q", path, want[path].mode, want[path].text, got[path].mode, got[path].text)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("%s: not expected, got %q", path, got[path].text)
		}
	}
}

func writeFiles(t *testing.T, home string, files map[string]string) {
	t.Helper()
	for path, text := range files {
		path = filepath.Join(home, path)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if target, ok := strings.CutPrefix(text, "->"); ok {
			if err := os.Symlink(target, path); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// Homes as users have them before setup runs.
var homeFixtures = map[string]map[string]string{
	"blank": {},
	"settings of their own": {
		".claude/settings.json": `{"model": "opus", "permissions": {"allow": ["Bash(ls:*)"]}, "hooks": {"Stop": [{"hooks": [{"type": "command", "command": "notify-send done"}]}]}}`,
		".claude/CLAUDE.md":     "# Mine\n\nBe brief.",
	},
	"a status line of their own": {
		".claude/settings.json": `{"statusLine": {"type": "command", "command": "printf '%s' \"$(wc -c) bytes\" — ok", "padding": 1}}`,
	},
	"an old install's hooks and copied section": {
		".claude/settings.json": `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "~/.claude/hooks/pitwall-gate.py"}]}], "SessionStart": [{"hooks": [{"type": "command", "command": "~/.claude/hooks/pitwall-start.sh"}]}]}}`,
		".claude/CLAUDE.md":     "# Mine\n\n## Live session status\n\nWhen the user asks…\n",
	},
	"agents' files of their own": {
		".kimi-code/config.toml":  "default_model = \"kimi\"\n\n[providers.\"managed:kimi-code\"]\ntype = \"kimi\"\nbase_url = \"https://api.kimi.ai/coding/v1\"",
		".kimi-code/AGENTS.md":    "# Kimi rules\n\n\n",
		".pi/agent/AGENTS.md":     "# pi rules\n<!-- pitwall -->\nold copy\n<!-- /pitwall -->\nafter\n",
		".pi/agent/settings.json": `{"theme": "dark"}`,
	},
	"pi with its own Kimi base URL and providers": {
		".kimi-code/config.toml":  "[providers.\"managed:kimi-code\"]\nbase_url = \"https://api.kimi.ai/coding/v1\"\n",
		".pi/agent/models.json":   `{"providers": {"kimi-coding": {"baseUrl": "https://example.test/v1"}, "fake": {"api": "openai-completions"}}}`,
		".pi/agent/settings.json": `{"defaultProvider": "anthropic", "theme": "dark"}`,
	},
	"pi with other providers but no Kimi base URL": {
		".kimi-code/config.toml": "[providers.\"managed:kimi-code\"]\nbase_url = \"https://api.kimi.ai/coding/v1\"\n",
		".pi/agent/models.json":  `{"providers": {"fake": {"api": "openai-completions"}}}`,
	},
	"links to another clone": {
		".kimi-code/AGENTS.md": "->/elsewhere/status-pane/instructions.md",
		".pi/agent/AGENTS.md":  "->/elsewhere/pitwall/instructions.md",
		".claude/CLAUDE.md":    "@~/Personal/status-pane/instructions.md\n",
	},
}

// Setup in Go leaves each home exactly as today's install.sh does, run once and run again.
func TestSetupMatchesInstallScript(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil || exec.Command(python, "-c", "import tomllib").Run() != nil {
		t.Skip("no python3 of 3.11 or later, which install.sh's setup needs for tomllib")
	}
	for name, files := range homeFixtures {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			install := fakeInstall(t, filepath.Join(root, "share", "pitwall"), Clone)
			home := testHome(t, root, "claude", "kimi", "pi")
			// testHome's PATH has only the system's python3, which on macOS is too old.
			if err := os.Symlink(python, filepath.Join(root, "fake-bin", "python3")); err != nil {
				t.Fatal(err)
			}
			writeFiles(t, home, files)
			before := filepath.Join(root, "before")
			copyTree(t, home, before)

			runInstallScript(t, install)
			want := snapshot(t, home)
			wantLog, _ := os.ReadFile(filepath.Join(root, "agents.log"))
			os.RemoveAll(home)
			os.Remove(filepath.Join(root, "agents.log"))
			copyTree(t, before, home)

			if _, err := Setup(install, Options{}); err != nil {
				t.Fatal(err)
			}
			diffSnapshots(t, want, snapshot(t, home))
			gotLog, _ := os.ReadFile(filepath.Join(root, "agents.log"))
			if string(gotLog) != string(wantLog) {
				t.Errorf("agents ran\n%s\nwant\n%s", gotLog, wantLog)
			}

			// A second run changes nothing in either.
			runInstallScript(t, install)
			again := snapshot(t, home)
			if _, err := Setup(install, Options{}); err != nil {
				t.Fatal(err)
			}
			diffSnapshots(t, again, snapshot(t, home))
		})
	}
}

func TestSetupDryRunChangesNothing(t *testing.T) {
	root := t.TempDir()
	install := fakeInstall(t, filepath.Join(root, "share", "pitwall"), Release)
	home := testHome(t, root, "claude", "kimi", "pi")
	writeFiles(t, home, homeFixtures["settings of their own"])
	before := snapshot(t, home)
	report, err := Setup(install, Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	diffSnapshots(t, before, snapshot(t, home))
	if len(report.Changes) == 0 || ReadRecord() != nil {
		t.Fatalf("changes %q, record %v", report.Changes, ReadRecord())
	}
}

func TestSetupLinksGarageOnlyWhenItIsBuilt(t *testing.T) {
	root := t.TempDir()
	install := fakeInstall(t, filepath.Join(root, "share", "pitwall"), Clone)
	os.Remove(filepath.Join(install.Dir, "build", "garage"))
	home := testHome(t, root, "claude")
	if _, err := Setup(install, Options{}); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{".claude/bin", ".local/bin"} {
		if _, err := os.Lstat(filepath.Join(home, dir, "garage")); err == nil {
			t.Errorf("%s/garage is linked to a garage that isn't built", dir)
		}
		if _, err := os.Stat(filepath.Join(home, dir, "pitwall")); err != nil {
			t.Errorf("%s/pitwall: %v", dir, err)
		}
	}
}

func TestSetupSaysWhenPiIsTooOld(t *testing.T) {
	root := t.TempDir()
	install := fakeInstall(t, filepath.Join(root, "share", "pitwall"), Clone)
	testHome(t, root, "pi")
	old := "#!/bin/sh\nif [ \"$1\" = --version ]; then echo 0.83.0; fi\n"
	if err := os.WriteFile(filepath.Join(root, "fake-bin", "pi"), []byte(old), 0o755); err != nil {
		t.Fatal(err)
	}
	report, err := Setup(install, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if notes := strings.Join(report.Notes, "\n"); !strings.Contains(notes, "needs pi 0.87.0 or newer") {
		t.Errorf("setup notes don't say pi 0.83.0 is too old: %q", notes)
	}
}

func TestShellQuoteRoundTrips(t *testing.T) {
	for _, text := range []string{"", "plain", "it's", `a "b" $c`, "x — y", "~/bin/x --flag"} {
		got, ok := shellUnquote(shellQuote(text))
		if !ok || got != text {
			t.Errorf("%q came back %q %v via %s", text, got, ok, shellQuote(text))
		}
	}
}

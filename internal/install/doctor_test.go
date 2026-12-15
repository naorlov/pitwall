package install

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func setVersion(t *testing.T, version string) {
	t.Helper()
	old := Version
	Version = version
	t.Cleanup(func() { Version = old })
}

func TestCheckSetupState(t *testing.T) {
	root := t.TempDir()
	install := fakeInstall(t, filepath.Join(root, "share", "pitwall"), Release)
	home := testHome(t, root)
	setVersion(t, "0.4.27")
	check := func(want SetupState) []string {
		t.Helper()
		got, parts := CheckSetupState(install)
		if got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
		return parts
	}

	// Right after brew install: no record and no hooks.
	check(NeverSetUp)
	// Set up by install.sh before there was a record: nothing to ask.
	runInstallScriptIfPython(t, install)
	check(SetUp)

	if _, err := Setup(install, Options{}); err != nil {
		t.Fatal(err)
	}
	check(SetUp)
	setVersion(t, "0.4.28")
	check(Upgraded)
	Setup(install, Options{})
	check(SetUp)

	record := ReadRecord()
	record.Parts = slices.DeleteFunc(record.Parts, func(part string) bool { return part == "pi" })
	writeRecord(record)
	if parts := check(NewParts); !slices.Equal(parts, []string{"pi"}) {
		t.Errorf("new parts %q", parts)
	}
	Setup(install, Options{})

	os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte("{}\n"), 0o644)
	check(HooksGone)
	DeclineHooks()
	check(SetUp)

	// Another install's record is that install's business.
	Setup(install, Options{})
	other := fakeInstall(t, filepath.Join(root, "other"), Clone)
	os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte("{}\n"), 0o644)
	if got, _ := CheckSetupState(other); got != SetUp {
		t.Errorf("another install: %q", got)
	}
	if got, _ := CheckSetupState(Install{Kind: Unknown}); got != SetUp {
		t.Errorf("go run: %q", got)
	}
}

func runInstallScriptIfPython(t *testing.T, install Install) {
	t.Helper()
	if !onPath("python3") {
		writeFiles(t, home(), map[string]string{".claude/settings.json": `{"hooks": {"Stop": [{"hooks": [{"type": "command", "command": "~/.claude/bin/pitwall gate"}]}], "PreToolUse": [{"hooks": [{"type": "command", "command": "~/.claude/bin/pitwall gate"}]}], "PostToolUse": [{"hooks": [{"type": "command", "command": "~/.claude/bin/pitwall gate"}]}], "SessionStart": [{"hooks": [{"type": "command", "command": "~/.claude/bin/pitwall start"}]}]}}`})
		return
	}
	runInstallScript(t, install)
}

func problemChecks(problems []Problem) []string {
	var checks []string
	for _, problem := range problems {
		checks = append(checks, problem.Check)
	}
	return checks
}

// doctor finds each way a home can be broken, and setup, which --fix runs, repairs each.
func TestDoctorFindsEachBreakageAndFixRepairsIt(t *testing.T) {
	root := t.TempDir()
	install := fakeInstall(t, filepath.Join(root, "share", "pitwall"), Release)
	home := testHome(t, root, "claude", "kimi", "pi")
	setVersion(t, "0.4.27")
	if problems := Doctor(install); len(problems) == 0 {
		t.Fatal("a home never set up has no problems")
	}
	if _, err := Setup(install, Options{}); err != nil {
		t.Fatal(err)
	}
	// What claude and pi record of the plugins and the package they install.
	writeFiles(t, home, map[string]string{
		".claude/plugins/known_marketplaces.json": `{"pitwall": {"installLocation": "` + install.Dir + `"}}`,
		".claude/plugins/installed_plugins.json":  `{"plugins": {"pitwall-inbox@pitwall": [], "pitwall-request-view@pitwall": []}}`,
	})
	piSettings := filepath.Join(home, ".pi", "agent", "settings.json")
	data, _ := os.ReadFile(piSettings)
	os.WriteFile(piSettings, []byte(strings.Replace(string(data), "{", `{"packages": ["`+install.Dir+`"],`, 1)), 0o644)
	if problems := Doctor(install); len(problems) != 0 {
		t.Fatalf("a home set up has problems: %+v", problems)
	}

	for check, breakIt := range map[string]func(){
		"links": func() { os.Remove(filepath.Join(home, ".claude", "bin", "pitwall")) },
		"claude-hooks": func() {
			editFile(t, filepath.Join(home, ".claude", "settings.json"), "~/.claude/bin/pitwall start", "true")
		},
		"claude-status-line": func() { editFile(t, filepath.Join(home, ".claude", "settings.json"), "pitwall statusline", "true") },
		"claude-md":          func() { os.WriteFile(filepath.Join(home, ".claude", "CLAUDE.md"), []byte("# Mine\n"), 0o644) },
		"kimi":               func() { os.Remove(filepath.Join(home, ".kimi-code", "AGENTS.md")) },
		"pi":                 func() { os.Remove(filepath.Join(home, ".pi", "agent", "AGENTS.md")) },
	} {
		breakIt()
		if checks := problemChecks(Doctor(install)); !slices.Contains(checks, check) {
			t.Errorf("broken %s, doctor found %q", check, checks)
		}
		if _, err := Setup(install, Options{}); err != nil {
			t.Fatal(err)
		}
		if problems := Doctor(install); len(problems) != 0 {
			t.Errorf("fixed %s, doctor still finds %+v", check, problems)
		}
	}
	setVersion(t, "0.4.28")
	if checks := problemChecks(Doctor(install)); !slices.Equal(checks, []string{"setup-record"}) {
		t.Errorf("after an upgrade, doctor found %q", checks)
	}
}

func editFile(t *testing.T, path, old, new string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(path, []byte(strings.ReplaceAll(string(data), old, new)), 0o644)
}

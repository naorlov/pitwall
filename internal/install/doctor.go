package install

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"pitwall/internal/agents"
)

// SetupState is what the check of an interactive run of pitwall, one with a terminal, finds to do about setup.
type SetupState string

const (
	// SetUp is nothing to do.
	SetUp SetupState = ""
	// NeverSetUp is an install setup never ran for, as right after brew install: ask once.
	NeverSetUp SetupState = "never-set-up"
	// Upgraded is an install set up by an older version, as after brew upgrade: set up again
	// without asking, since setup only rewrites what it wrote.
	Upgraded SetupState = "upgraded"
	// NewParts is a release whose setup sets up something new: ask, listing it.
	NewParts SetupState = "new-parts"
	// HooksGone is an install whose hooks were taken out by hand: say so and ask.
	HooksGone SetupState = "hooks-gone"
)

// CheckSetupState compares the setup record with this binary and checks the hooks are still in
// settings.json. Another install's record, such as a clone's while a build of a second clone runs,
// is that install's business.
func CheckSetupState(current Install) (SetupState, []string) {
	if current.Kind == Unknown {
		return SetUp, nil
	}
	record := ReadRecord()
	hooks := len(missingHooks()) == 0
	switch {
	case record == nil && !hooks:
		return NeverSetUp, nil
	case record == nil || record.Install.Dir != current.Dir:
		return SetUp, nil
	case !hooks && !record.HooksDeclined:
		return HooksGone, nil
	case !hooks:
		return SetUp, nil
	}
	if added := slices.DeleteFunc(slices.Clone(SetupParts), func(part string) bool { return slices.Contains(record.Parts, part) }); len(added) > 0 {
		return NewParts, added
	}
	if CompareVersions(record.Version, VersionString()) < 0 {
		return Upgraded, nil
	}
	return SetUp, nil
}

// missingHooks are the hooks setup writes that settings.json lacks.
func missingHooks() []string {
	settings, _, err := readJSONObject(claudeSettingsPath())
	if err != nil {
		return []string{"all of them: settings.json can't be read"}
	}
	var missing []string
	hooks, _ := settings.object("hooks")
	for _, want := range claudeHooks {
		found := false
		if hooks != nil {
			groups, _ := hooks.values[want.event].([]any)
			for _, value := range groups {
				group, _ := value.(*orderedObject)
				if group == nil {
					continue
				}
				list, _ := group.values["hooks"].([]any)
				found = found || slices.ContainsFunc(list, func(value any) bool {
					hook, ok := value.(*orderedObject)
					return ok && hook.str("command") == want.command
				})
			}
		}
		if !found {
			missing = append(missing, want.event)
		}
	}
	return missing
}

// Problem is something wrong with the install, and the command that fixes it.
type Problem struct {
	Check   string `json:"check"`
	Problem string `json:"problem"`
	Fix     string `json:"fix"`
}

const fixBySetup = "pitwall doctor --fix"

// Doctor checks the install: the links, Claude Code's hooks, status line, CLAUDE.md import and
// plugins, Kimi Code's and pi's config, and the setup record.
func Doctor(current Install) []Problem {
	var problems []Problem
	add := func(check, fix, format string, args ...any) {
		problems = append(problems, Problem{check, fmt.Sprintf(format, args...), fix})
	}
	if current.Kind == Unknown {
		add("install", "install pitwall as its README says", "this binary, %s, belongs to no install", current.Binary)
		return problems
	}
	claudeBin := filepath.Join(home(), ".claude", "bin")
	for _, file := range linkedFiles(current) {
		link := filepath.Join(claudeBin, filepath.Base(file))
		if !sameFile(link, file) {
			add("links", fixBySetup, "%s doesn't lead to %s", link, file)
		}
	}
	if !onPath("pitwall") {
		add("links", "add ~/.claude/bin to PATH, or run "+fixBySetup, "pitwall isn't on the PATH")
	}
	if missing := missingHooks(); len(missing) > 0 {
		add("claude-hooks", fixBySetup, "~/.claude/settings.json lacks pitwall's hooks: %s", strings.Join(missing, ", "))
	}
	if settings, _, err := readJSONObject(claudeSettingsPath()); err == nil {
		line, _ := settings.object("statusLine")
		if line == nil || !strings.Contains(line.str("command"), "pitwall statusline") {
			add("claude-status-line", fixBySetup, "Claude Code's status line doesn't run pitwall statusline, so the pane shows no rate limits")
		}
	}
	if text, _ := os.ReadFile(claudeMDPath()); !instructionsImport.Match(text) && !copiedSection.Match(text) && !strings.Contains(string(text), "@"+current.Instructions()) {
		add("claude-md", fixBySetup, "~/.claude/CLAUDE.md doesn't import pitwall's instructions")
	}
	if onPath("claude") {
		if location := marketplaceLocation(); location != current.Dir {
			add("claude-plugins", fixBySetup, "Claude Code's pitwall marketplace is %q, not %s", location, current.Dir)
		}
		installed, _ := os.ReadFile(filepath.Join(home(), ".claude", "plugins", "installed_plugins.json"))
		for _, plugin := range []string{"pitwall-inbox@pitwall", "pitwall-request-view@pitwall"} {
			if !strings.Contains(string(installed), `"`+plugin+`"`) {
				add("claude-plugins", fixBySetup, "Claude Code's plugin %s isn't installed", plugin)
			}
		}
	}
	if onPath("kimi") {
		if config, _ := os.ReadFile(kimiConfigPath()); !strings.Contains(string(config), "'"+current.Binary+"' gate") {
			add("kimi", fixBySetup, "%s doesn't run this pitwall's hooks", kimiConfigPath())
		}
		problems = append(problems, agentsFileProblems("kimi", filepath.Join(agents.KimiDir(), "AGENTS.md"), current)...)
	}
	if onPath("pi") {
		if !piHasPackage(current.Dir) {
			add("pi", fixBySetup, "pi's settings.json doesn't install the pitwall package from %s", current.Dir)
		}
		problems = append(problems, agentsFileProblems("pi", filepath.Join(agents.PiAgentDir(), "AGENTS.md"), current)...)
	}
	switch record := ReadRecord(); {
	case record == nil:
		add("setup-record", "pitwall setup", "setup has no record of running, at %s", RecordPath())
	case record.Install.Dir != current.Dir:
		add("setup-record", "pitwall setup, if this install is the one to use", "setup last pointed things at %s, another install", record.Install.Dir)
	case CompareVersions(record.Version, VersionString()) < 0:
		add("setup-record", fixBySetup, "setup last ran as pitwall %s, before this version", record.Version)
	}
	return problems
}

func agentsFileProblems(check, path string, current Install) []Problem {
	if sameFile(path, current.Instructions()) {
		return nil
	}
	if text, err := os.ReadFile(path); err == nil && markedBlock.Match(text) {
		return nil
	}
	return []Problem{{check, fmt.Sprintf("%s neither links to pitwall's instructions nor holds them", path), fixBySetup}}
}

// piHasPackage says whether pi's settings install a package from dir, which pi records relative to
// its own folder.
func piHasPackage(dir string) bool {
	settings, _, err := readJSONObject(filepath.Join(agents.PiAgentDir(), "settings.json"))
	if err != nil {
		return false
	}
	packages, _ := settings.values["packages"].([]any)
	for _, value := range packages {
		source, _ := value.(string)
		if !filepath.IsAbs(source) {
			source = filepath.Join(agents.PiAgentDir(), source)
		}
		if filepath.Clean(source) == dir || sameFile(source, dir) {
			return true
		}
	}
	return false
}

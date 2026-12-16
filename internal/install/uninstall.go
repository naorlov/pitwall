package install

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/state"
)

// The hook commands setup writes, and those earlier installs wrote.
var pitwallHookCommands = []string{gateCommand, startCommand, "~/.claude/hooks/pitwall-gate.py", "~/.claude/hooks/pitwall-start.sh"}

type UninstallOptions struct {
	Options
	// KeepBinary leaves the install, and its links on the PATH, for a package manager to remove.
	KeepBinary bool
	// Purge removes the state dir too, which the caller has had the user agree to.
	Purge bool
}

type UninstallReport struct {
	Report
	// Backups is the folder the config files' copies went to, and BackedUp the copies in it.
	Backups  string   `json:"backups,omitempty"`
	BackedUp []string `json:"backed_up,omitempty"`
}

type uninstall struct {
	UninstallOptions
	installs []Install
	undo     UndoRecord
	recorded bool
	report   UninstallReport
	stamp    string
}

// Uninstall undoes what setup did, for the install and the one the setup record names: the hooks,
// the status line, the CLAUDE.md import, Kimi Code's and pi's config, the AGENTS.md links and
// blocks, the plugins and the links. It copies each config file into a backup folder before it
// edits it. It keeps the state dir unless Purge, and a clone with work of its own.
func Uninstall(current Install, options UninstallOptions) (UninstallReport, error) {
	u := &uninstall{UninstallOptions: options, stamp: time.Now().Format("2006-01-02T15-04-05")}
	if current.Dir != "" {
		u.installs = append(u.installs, current)
	}
	if record := ReadRecord(); record != nil {
		u.undo, u.recorded = record.Undo, true
		if record.Install.Dir != "" && record.Install.Dir != current.Dir {
			u.installs = append(u.installs, record.Install)
		}
	}
	for _, step := range []func() error{u.claudeSettings, u.claudeMD, u.claudePlugins, u.kimi, u.pi, u.links, u.installFolders} {
		if err := step(); err != nil {
			return u.report, err
		}
	}
	if !u.DryRun {
		os.Remove(RecordPath())
	}
	if u.Purge {
		u.report.change("remove the state dir, %s", state.Dir())
		if !u.DryRun {
			if err := os.RemoveAll(state.Dir()); err != nil {
				return u.report, err
			}
		}
	}
	return u.report, nil
}

// backup copies the file, or the link, as it is into the backup folder, under the path it came from.
func (u *uninstall) backup(path string) error {
	u.report.Backups = filepath.Join(DataDir(), "pitwall-backups", u.stamp)
	copyPath := filepath.Join(u.report.Backups, strings.TrimPrefix(path, string(filepath.Separator)))
	if err := os.MkdirAll(filepath.Dir(copyPath), 0o700); err != nil {
		return err
	}
	u.report.BackedUp = append(u.report.BackedUp, copyPath)
	if target, err := os.Readlink(path); err == nil {
		return os.Symlink(target, copyPath)
	}
	from, err := os.Open(path)
	if err != nil {
		return err
	}
	defer from.Close()
	to, err := os.OpenFile(copyPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = io.Copy(to, from)
	return errors.Join(err, to.Close())
}

// edit writes text to the file, after a backup; remove removes it instead.
func (u *uninstall) edit(path, text string, remove bool, what string) error {
	u.report.change("%s: %s", path, what)
	if u.DryRun {
		return nil
	}
	if err := u.backup(path); err != nil {
		return err
	}
	if remove {
		return os.Remove(path)
	}
	return os.WriteFile(path, []byte(text), 0o644)
}

// editJSON rewrites the file's object with change, which says whether it changed it; a file setup
// made and that holds nothing else goes.
func (u *uninstall) editJSON(path string, change func(*orderedObject) bool, what string) error {
	o, found, err := readJSONObject(path)
	if err != nil || !found || !change(o) {
		return nil
	}
	empty := len(o.keys) == 0 && u.undo.wasCreated(path)
	return u.edit(path, string(append(formatJSON(o), '\n')), empty, what)
}

func (u *uninstall) claudeSettings() error {
	path := claudeSettingsPath()
	return u.editJSON(path, func(settings *orderedObject) bool {
		changed := false
		if hooks, ok := settings.object("hooks"); ok {
			for _, event := range slices.Clone(hooks.keys) {
				groups, ok := hooks.values[event].([]any)
				if !ok {
					continue
				}
				removedHere := false
				groups = slices.DeleteFunc(groups, func(value any) bool {
					group, ok := value.(*orderedObject)
					if !ok {
						return false
					}
					list, ok := group.values["hooks"].([]any)
					if !ok {
						return false
					}
					kept := slices.DeleteFunc(slices.Clone(list), func(value any) bool {
						hook, ok := value.(*orderedObject)
						return ok && slices.Contains(pitwallHookCommands, hook.str("command"))
					})
					if len(kept) == len(list) {
						return false
					}
					removedHere = true
					group.set("hooks", kept)
					return len(kept) == 0
				})
				if !removedHere {
					continue
				}
				changed = true
				hooks.set(event, groups)
				if len(groups) == 0 {
					hooks.remove(event)
				}
			}
			if changed && len(hooks.keys) == 0 {
				settings.remove("hooks")
			}
		}
		if line, ok := settings.object("statusLine"); ok {
			command := line.str("command")
			if wrapped, ok := strings.CutPrefix(command, statusLineCommand+" -- "); ok {
				if inner, ok := shellUnquote(wrapped); ok {
					line.set("command", inner)
					changed = true
				} else {
					u.report.note("%s: pitwall's status line wraps a command it can't read back; set statusLine by hand", path)
				}
			} else if command == statusLineCommand {
				if !u.recorded || u.undo.addedKey(path, "statusLine") {
					settings.remove("statusLine")
				} else {
					line.remove("command")
				}
				changed = true
			}
		}
		return changed
	}, "take out pitwall's hooks and status line")
}

func (u *uninstall) claudeMD() error {
	path := claudeMDPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	text := string(data)
	for _, install := range u.installs {
		for _, line := range importLines(install) {
			// Setup appends a blank line and the import.
			if rest, ok := strings.CutSuffix(text, "\n"+line+"\n"); ok {
				text = rest
			}
			text = strings.ReplaceAll(text, "\n"+line+"\n", "\n")
			text = strings.TrimPrefix(text, line+"\n")
		}
	}
	if text == string(data) {
		return nil
	}
	return u.edit(path, text, text == "" && u.undo.wasCreated(path), "take out the import of pitwall's instructions")
}

func (u *uninstall) owned(path string) bool {
	return slices.ContainsFunc(u.installs, func(install Install) bool { return install.Owns(path) })
}

func (u *uninstall) claudePlugins() error {
	if !onPath("claude") {
		return nil
	}
	location := marketplaceLocation()
	if location == "" {
		return nil
	}
	if !slices.ContainsFunc(u.installs, func(install Install) bool { return install.Dir == location }) {
		u.report.note("Claude Code's pitwall plugins come from %s, another pitwall, so they stay", location)
		return nil
	}
	for _, args := range [][]string{
		{"plugin", "uninstall", "pitwall-inbox@pitwall"},
		{"plugin", "uninstall", "pitwall-request-view@pitwall"},
		{"plugin", "marketplace", "remove", "pitwall"},
	} {
		if err := u.runCommand(&u.report.Report, "claude", args...); err != nil {
			u.report.note("%v", err)
		}
	}
	return nil
}

func (u *uninstall) kimi() error {
	if err := u.agentsFile(filepath.Join(agents.KimiDir(), "AGENTS.md")); err != nil {
		return err
	}
	path := kimiConfigPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	text := string(data)
	for _, install := range u.installs {
		block := kimiBlock(install.Binary)
		if u.undo.OriginalEndings[path] == "\n" && strings.Contains(text, "\n"+block) {
			block = "\n" + block
		}
		text = strings.Replace(text, block, "", 1)
	}
	if text == string(data) {
		if strings.Contains(text, "pitwall' gate") || strings.Contains(text, "pitwall-gate.py") {
			u.report.note("%s has pitwall hooks setup didn't write; take them out by hand", path)
		}
		return nil
	}
	return u.edit(path, text, text == "" && u.undo.wasCreated(path), "take out pitwall's hooks")
}

var markedBlockAtEnd = regexp.MustCompile(`(?s)\n\n<!-- pitwall -->.*?<!-- /pitwall -->\n$`)

// agentsFile takes pitwall's instructions out of an AGENTS.md: a link into the install goes, or
// becomes the link it replaced, and a marked copy is cut out.
func (u *uninstall) agentsFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return nil
	}
	if info.Mode()&os.ModeSymlink != 0 {
		if !u.owned(path) {
			return nil
		}
		old, replaced := u.undo.Links[path]
		if !replaced || old == "" {
			return u.edit(path, "", true, "remove the link to pitwall's instructions")
		}
		u.report.change("%s: link it to %s again", path, old)
		if u.DryRun {
			return nil
		}
		if err := u.backup(path); err != nil {
			return err
		}
		os.Remove(path)
		return os.Symlink(old, path)
	}
	data, err := os.ReadFile(path)
	if err != nil || !markedBlock.Match(data) {
		return nil
	}
	text := string(data)
	if markedBlockAtEnd.MatchString(text) {
		text = markedBlockAtEnd.ReplaceAllLiteralString(text, "") + cmp.Or(u.undo.OriginalEndings[path], "\n")
	} else {
		text = markedBlock.ReplaceAllLiteralString(text, "")
	}
	return u.edit(path, text, strings.TrimSpace(text) == "" && u.undo.wasCreated(path), "take out pitwall's instructions")
}

func (u *uninstall) pi() error {
	piDir := agents.PiAgentDir()
	if err := u.agentsFile(filepath.Join(piDir, "AGENTS.md")); err != nil {
		return err
	}
	if onPath("pi") {
		for _, install := range u.installs {
			if err := u.runCommand(&u.report.Report, "pi", "remove", install.Dir); err != nil {
				u.report.note("%v", err)
			}
		}
	}
	for _, name := range []string{"models.json", "settings.json"} {
		path := filepath.Join(piDir, name)
		keys := slices.Clone(u.undo.Keys[path])
		if len(keys) == 0 {
			continue
		}
		slices.SortFunc(keys, func(a, b []string) int { return cmp.Compare(len(b), len(a)) })
		if err := u.editJSON(path, func(o *orderedObject) bool {
			changed := false
			for _, key := range keys {
				parent := o
				for _, step := range key[:len(key)-1] {
					if parent, _ = parent.object(step); parent == nil {
						break
					}
				}
				if parent == nil {
					continue
				}
				last := key[len(key)-1]
				value, ok := parent.get(last)
				if child, isObject := value.(*orderedObject); ok && (!isObject || len(child.keys) == 0) {
					parent.remove(last)
					changed = true
				}
			}
			return changed
		}, "take out what pitwall's setup added"); err != nil {
			return err
		}
	}
	return nil
}

// linkDirs are where setup links pitwall: ~/.claude/bin, and the PATH's folders install.sh picks from.
func linkDirs() []string {
	return []string{filepath.Join(home(), ".claude", "bin"), "/usr/local/bin", filepath.Join(home(), ".local", "bin"), filepath.Join(home(), "bin")}
}

// links removes the links into the install, and only those: one into another pitwall stays.
func (u *uninstall) links() error {
	for i, dir := range linkDirs() {
		if i > 0 && u.KeepBinary {
			break
		}
		for _, name := range []string{"pitwall", "garage", "pitwall-inbox-wait"} {
			path := filepath.Join(dir, name)
			if info, err := os.Lstat(path); err != nil || info.Mode()&os.ModeSymlink == 0 || !u.owned(path) {
				continue
			}
			if old := u.undo.Links[path]; old != "" {
				u.report.change("link %s to %s again", path, old)
				if !u.DryRun {
					os.Remove(path)
					if err := os.Symlink(old, path); err != nil {
						return err
					}
				}
				continue
			}
			u.report.change("remove the link %s", path)
			if !u.DryRun {
				if err := os.Remove(path); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// installFolders removes the installs pitwall keeps itself and those moved aside, but a clone with
// work of its own; a package manager's install is its to remove.
func (u *uninstall) installFolders() error {
	if u.KeepBinary {
		return nil
	}
	remove := func(dir string) error {
		u.report.change("remove %s", dir)
		if u.DryRun {
			return nil
		}
		return os.RemoveAll(dir)
	}
	asideFrom := []string{DefaultDir()}
	for _, install := range u.installs {
		asideFrom = append(asideFrom, install.Dir)
		switch install.Kind {
		case Clone:
			if why := UnpushedWork(install.Dir); why != "" {
				u.report.note("%s stays: %s", install.Dir, why)
				continue
			}
			fallthrough
		case Release:
			if err := remove(install.Dir); err != nil {
				return err
			}
		case Homebrew:
			u.report.note("Remove the binary with: brew uninstall pitwall")
		case AUR:
			u.report.note("Remove the binary with: sudo pacman -R %s", aurPackage)
		case NPM:
			u.report.note("Remove the binary with: npm uninstall -g %s", npmPackage)
		}
	}
	slices.Sort(asideFrom)
	for _, dir := range slices.Compact(asideFrom) {
		for _, aside := range MovedAsideDirs(dir) {
			if err := remove(aside); err != nil {
				return err
			}
		}
	}
	return nil
}

// StateDirContents lists the state dir's top level, for --purge to ask about.
func StateDirContents() []string {
	entries, _ := os.ReadDir(state.Dir())
	var lines []string
	for _, entry := range entries {
		count := 0
		filepath.WalkDir(filepath.Join(state.Dir(), entry.Name()), func(_ string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				count++
			}
			return nil
		})
		lines = append(lines, fmt.Sprintf("%s (%d files)", entry.Name(), count))
	}
	return lines
}

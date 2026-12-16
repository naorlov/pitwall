package install

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"pitwall/internal/agents"
	"pitwall/internal/state"
)

// What setup writes, as install.sh wrote it. The hook commands go through ~/.claude/bin, so they
// stay the same whichever install the link there points at.
const (
	gateCommand       = "~/.claude/bin/pitwall gate"
	startCommand      = "~/.claude/bin/pitwall start"
	statusLineCommand = "~/.claude/bin/pitwall statusline"
	kimiBlockComment  = "\n# pitwall's hooks, and the rules that let its status writes run without asking. Added by its install.sh.\n"
	// The versions the tests' fixtures were recorded from: Kimi Code's session files are
	// undocumented, and pi's extension API changes often.
	kimiTestedVersion = "2.9.1"
	kimiOldestVersion = "2.9.0"
	piTestedVersion   = "1.10.0"
	// The first pi with agent_before_settle, the hook the gate uses to keep a turn from ending.
	piOldestVersion = "0.87.0"
)

// The hook commands an earlier install added, which ran scripts that now only start the binary.
var replacedHookCommands = map[string]string{
	"~/.claude/hooks/pitwall-gate.py":  gateCommand,
	"~/.claude/hooks/pitwall-start.sh": startCommand,
}

var claudeHooks = []struct{ event, matcher, command string }{
	{"Stop", "", gateCommand},
	{"PreToolUse", "", gateCommand},
	{"PostToolUse", "Write|Edit", gateCommand},
	{"SessionStart", "", startCommand},
	// Since 0.4.27: a turn ended on an API error, for resuming once a usage limit resets. No matcher:
	// Claude Code doesn't document which error type a usage limit ends a turn with.
	{"StopFailure", "", gateCommand},
}

// Options say how setup, uninstall and the commands around them run.
type Options struct {
	// DryRun changes nothing, and lists what would change.
	DryRun bool
	// Out takes what the agents' own commands print and the notes setup gives; nil discards them.
	Out io.Writer
}

func (o Options) out() io.Writer {
	if o.Out == nil {
		return io.Discard
	}
	return o.Out
}

// Report is what a command did, or with DryRun would do.
type Report struct {
	Changes []string `json:"changes"`
	Notes   []string `json:"notes"`
}

func (r *Report) change(format string, args ...any) {
	r.Changes = append(r.Changes, fmt.Sprintf(format, args...))
}

func (r *Report) note(format string, args ...any) {
	r.Notes = append(r.Notes, fmt.Sprintf(format, args...))
}

type setup struct {
	Options
	install Install
	// previous is the install the last setup pointed things at, when it was another.
	previous *Install
	undo     UndoRecord
	report   Report
}

// Setup points the agents' config at the install: the links in ~/.claude/bin and on the PATH, Claude
// Code's hooks, status line, CLAUDE.md import and plugins, and Kimi Code's and pi's config. It
// changes only what isn't set up yet, as install.sh did, and repoints what an earlier setup pointed
// at another install.
func Setup(install Install, options Options) (Report, error) {
	s := &setup{Options: options, install: install}
	if record := ReadRecord(); record != nil {
		s.undo = record.Undo
		if record.Install.Dir != install.Dir || record.Install.Binary != install.Binary {
			s.previous = &record.Install
		}
	}
	steps := []func() error{s.links, s.claudeSettings, s.claudeMD, s.claudePlugins, s.kimi, s.pi}
	for _, step := range steps {
		if err := step(); err != nil {
			return s.report, err
		}
	}
	if flat, _ := filepath.Glob(filepath.Join(state.Dir(), "*.md")); len(flat) > 0 {
		s.report.note("The state dir still has files laid out as before session folders: stop every pitwall pane and agent session, then run: pitwall migrate")
	}
	if s.DryRun {
		return s.report, nil
	}
	return s.report, writeRecord(&Record{Version: VersionString(), Install: install, Parts: SetupParts, Undo: s.undo})
}

// SetupChanges are the changes setup would make now, for a prompt to list.
func SetupChanges(install Install) []string {
	report, _ := Setup(install, Options{DryRun: true})
	return report.Changes
}

// pathBinDir is the first of the places install.sh links into that is on the PATH and writable.
func pathBinDir() string {
	path := filepath.SplitList(os.Getenv("PATH"))
	for _, candidate := range []string{"/usr/local/bin", filepath.Join(home(), ".local", "bin"), filepath.Join(home(), "bin")} {
		if slices.Contains(path, candidate) && writable(candidate) {
			return candidate
		}
	}
	return ""
}

func writable(dir string) bool {
	file, err := os.CreateTemp(dir, ".pitwall-write-test-")
	if err != nil {
		return false
	}
	file.Close()
	os.Remove(file.Name())
	return true
}

// linkedFiles are what setup links onto the PATH: pitwall, garage where the install has it built,
// and pitwall-inbox-wait.
func linkedFiles(install Install) []string {
	files := []string{install.Binary}
	if garage := filepath.Join(install.Dir, "build", "garage"); exists(garage) {
		files = append(files, garage)
	}
	return append(files, filepath.Join(install.Dir, "bin", "pitwall-inbox-wait"))
}

func (s *setup) links() error {
	claudeBin := filepath.Join(home(), ".claude", "bin")
	if !s.DryRun {
		if err := os.MkdirAll(claudeBin, 0o755); err != nil {
			return err
		}
		os.MkdirAll(state.Dir(), 0o755)
	}
	if err := s.linkInto(claudeBin, linkedFiles(s.install)...); err != nil {
		return err
	}
	// A package manager puts its install on the PATH itself.
	if s.install.Kind != Clone && s.install.Kind != Release {
		return nil
	}
	if binDir := pathBinDir(); binDir != "" {
		return s.linkInto(binDir, linkedFiles(s.install)...)
	}
	s.report.note("No writable directory on PATH among /usr/local/bin, ~/.local/bin and ~/bin; run pitwall as ~/.claude/bin/pitwall, or add ~/.claude/bin to PATH.")
	return nil
}

// linkInto links each file into dir, unless what is there already resolves to that file, so a
// relative link, such as one a dotfiles repo tracks, isn't rewritten as absolute.
func (s *setup) linkInto(dir string, files ...string) error {
	for _, file := range files {
		destination := filepath.Join(dir, filepath.Base(file))
		if sameFile(destination, file) {
			continue
		}
		s.report.change("link %s to %s", destination, file)
		if old, err := os.Readlink(destination); err == nil && (s.previous == nil || !s.previous.Owns(destination)) {
			s.undo.link(destination, old)
		}
		if s.DryRun {
			continue
		}
		os.Remove(destination)
		if err := os.Symlink(file, destination); err != nil {
			return err
		}
	}
	return nil
}

func sameFile(a, b string) bool {
	infoA, errA := os.Stat(a)
	infoB, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(infoA, infoB)
}

// writeFile writes the file, or with DryRun lists it, when its content changes; a new file is noted
// for uninstall to remove.
func (s *setup) writeFile(path string, data []byte, what string) error {
	current, err := os.ReadFile(path)
	if err == nil && bytes.Equal(current, data) {
		return nil
	}
	if err != nil {
		s.undo.created(path)
	}
	s.report.change("%s: %s", path, what)
	if s.DryRun {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// readJSONObject reads the file's JSON object, or a new one when there is no file.
func readJSONObject(path string) (*orderedObject, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return newOrderedObject(), false, nil
	}
	if err != nil {
		return nil, false, err
	}
	value, err := parseJSON(data)
	if err != nil {
		return nil, true, fmt.Errorf("%s: %w", path, err)
	}
	o, ok := value.(*orderedObject)
	if !ok {
		return nil, true, fmt.Errorf("%s isn't a JSON object", path)
	}
	return o, true, nil
}

func claudeSettingsPath() string { return filepath.Join(home(), ".claude", "settings.json") }

func (s *setup) claudeSettings() error {
	path := claudeSettingsPath()
	settings, _, err := readJSONObject(path)
	if err != nil {
		return err
	}
	hooks, err := childObject(settings, "hooks", func() {})
	if err != nil {
		return err
	}
	for _, want := range claudeHooks {
		value, ok := hooks.get(want.event)
		if !ok {
			value = []any{}
			hooks.set(want.event, value)
		}
		groups, ok := value.([]any)
		if !ok {
			return fmt.Errorf("%s: hooks.%s isn't a list", path, want.event)
		}
		found := false
		for _, group := range groups {
			group, ok := group.(*orderedObject)
			if !ok {
				continue
			}
			list, _ := group.get("hooks")
			hookList, _ := list.([]any)
			for _, hook := range hookList {
				hook, ok := hook.(*orderedObject)
				if !ok {
					continue
				}
				command, _ := hook.get("command")
				if text, ok := command.(string); ok {
					if replacement, ok := replacedHookCommands[text]; ok {
						command = replacement
					}
				}
				hook.set("command", command)
				found = found || command == want.command
			}
		}
		if !found {
			group := newOrderedObject()
			if want.matcher != "" {
				group.set("matcher", want.matcher)
			}
			hook := newOrderedObject()
			hook.set("type", "command")
			hook.set("command", want.command)
			group.set("hooks", []any{hook})
			hooks.set(want.event, append(groups, group))
		}
	}
	// Claude Code hands its rate limits only to the status line command, so pitwall's takes them
	// for the pane, wrapping a status line already set so it still shows.
	current, _ := settings.get("statusLine")
	if falsy(current) {
		current = newOrderedObject()
	}
	line, ok := current.(*orderedObject)
	if !ok {
		return fmt.Errorf("%s: statusLine isn't an object", path)
	}
	command, _ := line.get("command")
	if falsy(command) {
		if _, had := settings.get("statusLine"); !had {
			s.undo.key(path, "statusLine")
		}
		updated := newOrderedObject()
		for _, key := range line.keys {
			updated.set(key, line.values[key])
		}
		updated.set("type", "command")
		updated.set("command", statusLineCommand)
		settings.set("statusLine", updated)
	} else if kind, ok := line.get("type"); !ok || kind == "command" {
		text, ok := command.(string)
		if !ok {
			return fmt.Errorf("%s: statusLine.command isn't a string", path)
		}
		if !strings.Contains(text, "pitwall statusline") {
			line.set("command", statusLineCommand+" -- "+shellQuote(text))
		}
	}
	return s.writeFile(path, append(formatJSON(settings), '\n'), "pitwall's hooks and status line")
}

// childObject is the object at key, made when there is none, as Python's setdefault does.
func childObject(parent *orderedObject, key string, made func()) (*orderedObject, error) {
	value, ok := parent.get(key)
	if !ok {
		child := newOrderedObject()
		parent.set(key, child)
		made()
		return child, nil
	}
	child, ok := value.(*orderedObject)
	if !ok {
		return nil, fmt.Errorf("%s isn't an object", key)
	}
	return child, nil
}

// falsy is what Python takes as false: no value, null, false, 0, "" and an empty list or object.
func falsy(value any) bool {
	switch value := value.(type) {
	case nil:
		return true
	case bool:
		return !value
	case string:
		return value == ""
	case []any:
		return len(value) == 0
	case *orderedObject:
		return len(value.keys) == 0
	case interface{ String() string }:
		return strings.Trim(value.String(), "0.-+eE") == ""
	}
	return false
}

var shellSafe = regexp.MustCompile(`^[\w@%+=:,./-]+$`)

// shellQuote quotes text for sh as Python's shlex.quote does.
func shellQuote(text string) string {
	if text == "" {
		return "''"
	}
	if shellSafe.MatchString(text) && isASCII(text) {
		return text
	}
	return "'" + strings.ReplaceAll(text, "'", `'"'"'`) + "'"
}

func isASCII(text string) bool {
	for i := 0; i < len(text); i++ {
		if text[i] >= 0x80 {
			return false
		}
	}
	return true
}

// shellUnquote reads back one word shellQuote wrote, or any word of sh's quoting.
func shellUnquote(word string) (string, bool) {
	var out strings.Builder
	for i := 0; i < len(word); i++ {
		switch c := word[i]; c {
		case '\'':
			end := strings.IndexByte(word[i+1:], '\'')
			if end < 0 {
				return "", false
			}
			out.WriteString(word[i+1 : i+1+end])
			i += end + 1
		case '"':
			i++
			for ; i < len(word) && word[i] != '"'; i++ {
				if word[i] == '\\' && i+1 < len(word) && strings.IndexByte("$`\"\\\n", word[i+1]) >= 0 {
					i++
				}
				out.WriteByte(word[i])
			}
			if i >= len(word) {
				return "", false
			}
		case '\\':
			if i+1 < len(word) {
				i++
				out.WriteByte(word[i])
			}
		case ' ', '\t', '\n':
			return "", false
		default:
			out.WriteByte(c)
		}
	}
	return out.String(), true
}

func claudeMDPath() string { return filepath.Join(home(), ".claude", "CLAUDE.md") }

// An import of any clone's instructions.md, written with ~ or another path: the repo was named
// status-pane, and a clone may still be.
var (
	instructionsImport = regexp.MustCompile(`(?m)^@.*(pitwall|status-pane).*/instructions\.md$`)
	copiedSection      = regexp.MustCompile(`(?m)^## Live session status`)
)

// claudeMD imports the instructions in CLAUDE.md, which Claude Code reads an @<path> line in as, so
// updating the install updates them. It adds none when CLAUDE.md already imports a clone's, or
// still has the section an earlier install copied in, so the rules aren't loaded twice.
func (s *setup) claudeMD() error {
	path := claudeMDPath()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	text := string(data)
	line := "@" + s.install.Instructions()
	if s.previous != nil {
		for _, old := range importLines(*s.previous) {
			text = strings.ReplaceAll(text, "\n"+old+"\n", "\n"+line+"\n")
			if rest, ok := strings.CutPrefix(text, old+"\n"); ok {
				text = line + "\n" + rest
			}
		}
	}
	if !instructionsImport.MatchString(text) && !copiedSection.MatchString(text) && !slices.Contains(strings.Split(text, "\n"), line) {
		text += "\n" + line + "\n"
	}
	if text == string(data) {
		return nil
	}
	return s.writeFile(path, []byte(text), "import pitwall's instructions")
}

// importLines are the lines that import the install's instructions in CLAUDE.md.
func importLines(install Install) []string {
	return []string{"@" + install.Instructions(), "@" + tilde(install.Instructions())}
}

func (s *setup) run(name string, args ...string) error {
	s.report.change("run %s %s", name, strings.Join(args, " "))
	if s.DryRun {
		return nil
	}
	command := exec.Command(name, args...)
	command.Stderr = s.out()
	return command.Run()
}

func onPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func (s *setup) claudePlugins() error {
	if !onPath("claude") {
		s.report.note("Claude Code not found; install the plugins later with: claude plugin install pitwall-inbox@pitwall pitwall-request-view@pitwall")
		return nil
	}
	if s.previous != nil && marketplaceLocation() == s.previous.Dir {
		// The marketplace keeps the folder it was added from, so it is added again from the new one.
		s.run("claude", "plugin", "marketplace", "remove", "pitwall")
	}
	if !s.DryRun {
		exec.Command("claude", "plugin", "marketplace", "add", s.install.Dir).Run()
	} else {
		s.report.change("run claude plugin marketplace add %s", s.install.Dir)
	}
	for _, plugin := range []string{"pitwall-inbox@pitwall", "pitwall-request-view@pitwall"} {
		if err := s.run("claude", "plugin", "install", plugin); err != nil {
			return fmt.Errorf("claude plugin install %s: %w", plugin, err)
		}
	}
	return nil
}

// marketplaceLocation is the folder Claude Code's pitwall marketplace was added from; "" when there
// is none.
func marketplaceLocation() string {
	known, _, err := readJSONObject(filepath.Join(home(), ".claude", "plugins", "known_marketplaces.json"))
	if err != nil {
		return ""
	}
	marketplace, ok := known.object("pitwall")
	if !ok {
		return ""
	}
	return marketplace.str("installLocation")
}

func (s *setup) commandVersion(name string) string {
	output, _ := exec.Command(name, "--version").Output()
	return string(output)
}

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)`)

// foundVersion is the first version in text, as install.sh's version checks found it.
func foundVersion(text string) string { return versionPattern.FindString(text) }

func kimiConfigPath() string { return filepath.Join(agents.KimiDir(), "config.toml") }

// kimiBlock is what setup adds to Kimi Code's config.toml for the binary.
func kimiBlock(binary string) string {
	gate, start := fmt.Sprintf("'%s' gate --agent kimi", binary), fmt.Sprintf("'%s' start --agent kimi", binary)
	block := kimiBlockComment
	for _, hook := range []struct{ event, matcher, command string }{
		{"SessionStart", "startup", start}, {"Stop", "", gate}, {"PostToolUse", "^(Write|Edit)$", gate}, {"PreToolUse", "", gate},
	} {
		block += fmt.Sprintf("[[hooks]]\nevent = \"%s\"\n", hook.event)
		if hook.matcher != "" {
			block += fmt.Sprintf("matcher = \"%s\"\n", hook.matcher)
		}
		block += fmt.Sprintf("command = \"%s\"\n\n", hook.command)
	}
	for _, tool := range []string{"Write", "Edit"} {
		block += fmt.Sprintf("[[permission.rules]]\ndecision = \"allow\"\npattern = \"%s(%s/**)\"\n\n", tool, state.Dir())
	}
	return block
}

func (s *setup) kimi() error {
	if !onPath("kimi") {
		return nil
	}
	if version := foundVersion(s.commandVersion("kimi")); version != "" {
		if CompareVersions(version, kimiOldestVersion) < 0 {
			s.report.note("pitwall needs Kimi Code %s or newer; update it with: npm install -g @moonshot-ai/kimi-code", kimiOldestVersion)
		} else if CompareVersions(version, kimiTestedVersion) > 0 {
			s.report.note("pitwall was tested with Kimi Code %s; if the pane stops following Kimi sessions, a newer version changed the files it reads.", kimiTestedVersion)
		}
	}
	path := kimiConfigPath()
	data, err := os.ReadFile(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	text := string(data)
	if s.previous != nil && s.previous.Binary != s.install.Binary && strings.Contains(text, "'"+s.previous.Binary+"' ") {
		repointed := strings.ReplaceAll(text, "'"+s.previous.Binary+"' ", "'"+s.install.Binary+"' ")
		if err := s.writeFile(path, []byte(repointed), "point pitwall's hooks at "+s.install.Binary); err != nil {
			return err
		}
		text = repointed
	}
	// An earlier install's hooks ran hooks/pitwall-gate.py, which now only starts the binary.
	if !strings.Contains(text, "pitwall-gate.py") && !strings.Contains(text, "pitwall' gate") {
		addition := kimiBlock(s.install.Binary)
		if text != "" && !strings.HasSuffix(text, "\n") {
			addition = "\n" + addition
			s.undo.recordEnding(path, "\n")
		}
		if err := s.appendKimiConfig(path, addition, missing); err != nil {
			return err
		}
		s.report.note("Kimi Code sessions started from now on run pitwall's hooks.")
	}
	return s.linkInstructions(filepath.Join(agents.KimiDir(), "AGENTS.md"))
}

// appendKimiConfig appends to config.toml, which holds the API key, so it keeps its mode.
func (s *setup) appendKimiConfig(path, addition string, created bool) error {
	if created {
		s.undo.created(path)
	}
	s.report.change("%s: add pitwall's hooks", path)
	if s.DryRun {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = file.WriteString(addition)
	return errors.Join(err, file.Close())
}

var markedBlock = regexp.MustCompile(`(?s)<!-- pitwall -->.*?<!-- /pitwall -->`)

func markedInstructions(install Install) (string, error) {
	text, err := os.ReadFile(install.Instructions())
	if err != nil {
		return "", err
	}
	return "<!-- pitwall -->\n" + strings.TrimSpace(string(text)) + "\n<!-- /pitwall -->", nil
}

// linkInstructions makes the AGENTS.md Kimi Code and pi read, which has no imports, a link to the
// instructions when it can be, and otherwise keeps a copy between markers that every setup rewrites.
func (s *setup) linkInstructions(path string) error {
	info, statErr := os.Stat(path)
	linkInfo, lstatErr := os.Lstat(path)
	isLink := lstatErr == nil && linkInfo.Mode()&os.ModeSymlink != 0
	if statErr != nil || isLink && filepath.Base(linkTarget(path)) == "instructions.md" {
		target := s.install.Instructions()
		if isLink {
			old, _ := os.Readlink(path)
			if old == target {
				return nil
			}
			if s.previous == nil || !s.previous.Owns(path) {
				s.undo.link(path, old)
			}
		} else if lstatErr != nil {
			s.undo.link(path, "")
		}
		s.report.change("link %s to %s", path, target)
		if s.DryRun {
			return nil
		}
		os.Remove(path)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		return os.Symlink(target, path)
	}
	if info.IsDir() {
		return fmt.Errorf("%s is a folder", path)
	}
	marked, err := markedInstructions(s.install)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	current := string(data)
	updated := markedBlock.ReplaceAllLiteralString(current, marked)
	if !markedBlock.MatchString(current) {
		kept := strings.TrimRight(current, "\n")
		s.undo.recordEnding(path, current[len(kept):])
		updated = kept + "\n\n" + marked + "\n"
	}
	return s.writeFile(path, []byte(updated), "pitwall's instructions between its markers")
}

// linkTarget is where the link at path leads in the end, as Python's resolve() finds it even when
// the end is missing.
func linkTarget(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	target, _ := os.Readlink(path)
	return target
}

// pi has no hook config: pitwall's extension asks the hooks, installed as a pi package from the
// install, so the extension and the binary it runs stay the same version.
func (s *setup) pi() error {
	if !onPath("pi") {
		return nil
	}
	if s.previous != nil && s.previous.Dir != s.install.Dir && s.previous.Dir != "" {
		s.run("pi", "remove", s.previous.Dir)
	}
	if err := s.run("pi", "install", s.install.Dir); err != nil {
		return fmt.Errorf("pi install %s: %w", s.install.Dir, err)
	}
	if version := foundVersion(s.commandVersion("pi")); version != "" {
		if CompareVersions(version, piOldestVersion) < 0 {
			s.report.note("pitwall needs pi %s or newer; update it with: npm install -g @earendil-works/pi-coding-agent", piOldestVersion)
		} else if CompareVersions(version, piTestedVersion) > 0 {
			s.report.note("pitwall was tested with pi %s; if pi sessions stop showing in the pane, a newer pi changed its extension API.", piTestedVersion)
		}
	}
	piDir := agents.PiAgentDir()
	// pi's kimi-coding provider uses the Kimi Code subscription, and signs in on kimi.com unless
	// told otherwise; Kimi Code's own config knows the account's region.
	if baseURL := kimiBaseURL(); baseURL != "" {
		path := filepath.Join(piDir, "models.json")
		if err := s.updateJSON(path, func(models *orderedObject) bool {
			providers, err := childObject(models, "providers", func() { s.undo.key(path, "providers") })
			if err != nil {
				return false
			}
			value, ok := providers.get("kimi-coding")
			if !ok {
				value = newOrderedObject()
				providers.set("kimi-coding", value)
				s.undo.key(path, "providers", "kimi-coding")
			}
			provider, ok := value.(*orderedObject)
			if !ok || !falsy(provider.values["baseUrl"]) {
				return false
			}
			provider.set("baseUrl", baseURL)
			s.undo.key(path, "providers", "kimi-coding", "baseUrl")
			return true
		}, "Kimi Code's region for pi's kimi-coding provider"); err != nil {
			return err
		}
	}
	path := filepath.Join(piDir, "settings.json")
	if err := s.updateJSON(path, func(settings *orderedObject) bool {
		if _, ok := settings.get("defaultProvider"); ok {
			return false
		}
		settings.set("defaultProvider", "kimi-coding")
		s.undo.key(path, "defaultProvider")
		return true
	}, "kimi-coding as pi's default provider"); err != nil {
		return err
	}
	if auth, _, err := readJSONObject(filepath.Join(piDir, "auth.json")); err != nil || !hasKey(auth, "kimi-coding") {
		s.report.note("pi runs on your Kimi Code subscription once signed in: run pi, then /login kimi-coding")
	}
	return s.linkInstructions(filepath.Join(piDir, "AGENTS.md"))
}

func hasKey(o *orderedObject, key string) bool {
	_, ok := o.get(key)
	return ok
}

// updateJSON applies change to the file's object, or to a new one when there is no file; a file
// that isn't a JSON object is left alone.
func (s *setup) updateJSON(path string, change func(*orderedObject) bool, what string) error {
	current, _, err := readJSONObject(path)
	if err != nil || !change(current) {
		return nil
	}
	return s.writeFile(path, append(formatJSON(current), '\n'), what)
}

// kimiBaseURL is base_url in Kimi Code's config.toml, in its [providers."managed:kimi-code"] table.
func kimiBaseURL() string {
	file, err := os.Open(kimiConfigPath())
	if err != nil {
		return ""
	}
	defer file.Close()
	inTable := false
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			inTable = line == `[providers."managed:kimi-code"]`
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if inTable && ok && strings.TrimSpace(key) == "base_url" {
			value = strings.TrimSpace(value)
			if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
				return value[1 : len(value)-1]
			}
		}
	}
	return ""
}

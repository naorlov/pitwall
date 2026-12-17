package ui

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"pitwall/internal/artifacts"
	"pitwall/internal/gdoc"
	"pitwall/internal/selfupdate"
	"pitwall/internal/state"
	"pitwall/internal/statesync"
)

// settingsView is what /settings opens over the tab: what runs in the background and how it went,
// and the choices the panes keep, each a line Enter acts on.
type settingsView struct {
	choice int
	// note is what the last action taken from the view said when it failed.
	note string
}

// settingsLine is a line of the view; Enter runs its command, or does, when it has one.
type settingsLine struct {
	text    string
	attr    Attr
	command string
	do      func()
}

func (l settingsLine) selectable() bool { return l.command != "" || l.do != nil }

// pitwallRanMsg ends a run of pitwall's own CLI the view started, such as a sync.
type pitwallRanMsg struct {
	args   []string
	output string
	err    error
}

// runPitwallBinary runs this binary with args, for what its CLI already does, such as a sync.
func runPitwallBinary(args ...string) (string, error) {
	binary, err := os.Executable()
	if err != nil {
		return "", err
	}
	output, err := exec.Command(binary, args...).CombinedOutput()
	return string(output), err
}

// runPitwall runs pitwall with args off the render loop, once the frame is drawn.
func (m *Model) runPitwall(args ...string) {
	run := m.RunPitwall
	if run == nil {
		run = runPitwallBinary
	}
	m.pendingCommands = append(m.pendingCommands, func() tea.Msg {
		output, err := run(args...)
		return pitwallRanMsg{args, output, err}
	})
}

func (m *Model) pitwallRan(msg pitwallRanMsg) {
	switch strings.Join(msg.args, " ") {
	case "sync":
		m.syncRunning = false
	case "sync settings on", "sync settings off":
		// The pane goes on in the file it turned to; one given its own file, as in tests, keeps it.
		dir := state.Dir()
		if msg.err == nil && (m.settingsFile == filepath.Join(dir, "settings.json") || m.settingsFile == filepath.Join(dir, "settings.local.json")) {
			m.settingsFile = defaultSettingsPath()
		}
	}
	if msg.err != nil && m.settingsView != nil {
		lines := strings.Split(strings.TrimSpace(msg.output), "\n")
		m.settingsView.note = cmp.Or(lines[len(lines)-1], msg.err.Error())
	}
}

// onOff is the word pitwall sync's subcommands take for a switch: on or off.
func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func (m *Model) openSettings() {
	m.settingsView = &settingsView{}
}

// pressInSettings handles the keys the view takes while the line is empty, and says whether it took the key.
func (m *Model) pressInSettings(key Key) bool {
	v := m.settingsView
	lines := m.settingsLines()
	var selectable []settingsLine
	for _, line := range lines {
		if line.selectable() {
			selectable = append(selectable, line)
		}
	}
	switch {
	case m.line.Draft != "":
		return false
	case key.Is("up", "down"):
		v.choice = min(max(v.choice+direction(key), 0), max(len(selectable)-1, 0))
	case key.Is("esc"):
		m.settingsView = nil
	case key.IsEnter():
		if v.choice >= len(selectable) {
			return true
		}
		v.note = ""
		if line := selectable[v.choice]; line.do != nil {
			line.do()
		} else {
			m.run(line.command)
		}
	default:
		return false
	}
	return true
}

func (m *Model) settingsLines() []settingsLine {
	var lines []settingsLine
	heading := func(text string, failed bool) {
		if len(lines) > 0 {
			lines = append(lines, settingsLine{})
		}
		attr := Bold
		if failed {
			attr |= Pair(ContradictedColor)
		}
		lines = append(lines, settingsLine{text: text, attr: attr})
	}
	info := func(text string, attr Attr) { lines = append(lines, settingsLine{text: text, attr: attr}) }
	action := func(text, command string) { lines = append(lines, settingsLine{text: text, command: command}) }
	now := m.now()
	ago := func(t time.Time) string { return FormatAge(now.Sub(t).Seconds()) + " ago" }
	red := Pair(ContradictedColor)

	home, _ := os.UserHomeDir()
	sync := statesync.ReadStatus(state.Dir(), home)
	failed := sync.Last.Error != "" && sync.Last.FailedAt.After(sync.Last.SyncedAt)
	heading("Sync", failed)
	if !sync.IsRepo {
		info("Not set up: pitwall sync init <remote>", Dim)
	} else {
		info("Remote "+cmp.Or(sync.Remote, "none"), Dim)
		switch {
		case m.syncRunning:
			action("Sync now · syncing…", "/sync-now")
		case sync.Last.SyncedAt.IsZero():
			action("Sync now · never synced", "/sync-now")
		default:
			action("Sync now · synced "+ago(sync.Last.SyncedAt), "/sync-now")
		}
		if sync.TimerOn {
			action("Timer: on, every two minutes", "/sync-timer")
		} else {
			action("Timer: off", "/sync-timer")
		}
		if sync.SettingsShared {
			action("Settings: shared with other machines", "/sync-settings")
		} else {
			action("Settings: kept on this machine", "/sync-settings")
		}
		if failed {
			info("Failed "+ago(sync.Last.FailedAt)+":", red)
			for line := range strings.Lines(strings.TrimSpace(sync.Last.Error)) {
				info(strings.TrimRight(line, "\n"), red)
			}
		}
	}
	if m.settingsView != nil && m.settingsView.note != "" {
		info(m.settingsView.note, red)
	}

	u := m.update
	check, checked := selfupdate.ReadLastCheck(u.clone)
	heading("Update check", checked && !check.OK)
	switch {
	case u.clone == "":
		info("Not built from a clone; nothing to check", Dim)
	case !m.updateCheckOn:
		info(state.TildePath(u.clone)+" · checks are off", Dim)
	case !checked:
		info(state.TildePath(u.clone)+" · not checked yet", Dim)
	default:
		info(state.TildePath(u.clone)+" · checked "+ago(check.At), Dim)
		switch s := check.Status; {
		case !check.OK:
			info("git can't say how it stands: no upstream?", red)
		case s.CanPull():
			info(newCommitsWords(s.Behind)+" · /update", 0)
		case s.Behind > 0 && s.Dirty:
			info(newCommitsWords(s.Behind)+", but changes not committed: /update only builds", 0)
		case s.Behind > 0:
			info(newCommitsWords(s.Behind)+", but commits of its own: /update only builds", 0)
		default:
			info("Up to date", 0)
		}
	}

	heading("Google Docs", false)
	docs, _ := filepath.Glob(filepath.Join(artifacts.Dir(m.path), "gdoc-*.gdoc"))
	if len(docs) == 0 {
		info("None in this project", Dim)
	}
	for _, stateFile := range docs {
		docState, err := gdoc.ReadState(strings.TrimSuffix(stateFile, ".gdoc") + ".md")
		if err != nil {
			continue
		}
		name := docState.Title
		if docState.TabTitle != "" {
			name += " › " + docState.TabTitle
		}
		switch {
		case docState.Error != "":
			info(name+" · not synced: "+docState.Error, red)
		case docState.CheckedAt.IsZero():
			info(name+" · not synced yet", Dim)
		default:
			info(name+" · synced "+ago(docState.CheckedAt), 0)
		}
	}

	heading("Widgets", false)
	if len(m.frame.widgets) == 0 {
		info("None in this session", Dim)
	}
	for _, w := range m.frame.widgets {
		widgetState := m.frame.widgetStates[w.Name]
		run := widgetState.Last
		switch {
		case widgetState.Running && run == nil:
			info(w.Name+" · running…", Dim)
		case run == nil:
			info(w.Name+" · not run yet", Dim)
		case run.TimedOut:
			info(w.Name+" · timed out "+ago(run.At), red)
		case run.ExitCode != 0:
			info(fmt.Sprintf("%s · failed %s, exit %d", w.Name, ago(run.At), run.ExitCode), red)
		case widgetState.Done:
			info(w.Name+" · done", 0)
		default:
			info(w.Name+" · ran "+ago(run.At), 0)
		}
	}

	heading("Choices", false)
	action("Rate limits worded as "+m.usageView, "/usage-view")
	action("Rate limits shown: "+m.usagePlace, "/usage-place")
	action("Project shown: "+m.projectPlace, "/project-place")
	updateCheck := "off"
	if m.updateCheckOn {
		updateCheck = "on"
	}
	lines = append(lines, settingsLine{text: "Look for new pitwall commits: " + updateCheck, do: m.toggleUpdateCheck})
	action("Auto-trust: "+m.autoTrust, "/auto-trust")
	return lines
}

// toggleUpdateCheck turns the pane's look for new commits of pitwall on or off, and saves that.
func (m *Model) toggleUpdateCheck() {
	m.updateCheckOn = !m.updateCheckOn
	on := m.updateCheckOn
	m.saveSetting(func(saved *settings) { saved.UpdateCheck = &on })
	if on {
		m.pendingCommands = append(m.pendingCommands, m.checkForUpdate())
	}
}

// settingsRows are the view in a box width wide and at most height tall, scrolled to the line chosen.
func (m *Model) settingsRows(width, height int) []BoxRow {
	inner := width - 4
	v := m.settingsView
	var body []BoxRow
	chosenRow, n := 0, 0
	for _, line := range m.settingsLines() {
		if line.text == "" {
			body = append(body, BoxRow{})
			continue
		}
		if !line.selectable() {
			for _, part := range Wrap(line.text, inner, "") {
				body = append(body, BoxRow{part, line.attr})
			}
			continue
		}
		mark, attr := "  ", Attr(0)
		if n == v.choice {
			mark, attr, chosenRow = "❯ ", Pair(ItemNumberColor)|Bold, len(body)
		}
		right := ""
		if line.command != "" && DisplayWidth(mark+line.text+"  "+line.command) <= inner {
			right = line.command
		}
		left := cutToWidth(mark+line.text, inner-DisplayWidth(right))
		body = append(body, BoxRow{leftJustify(left, inner-DisplayWidth(right)) + right, attr})
		n++
	}
	hint := []BoxRow{{}, {cutToWidth("↑↓ choose · Enter does it · Esc closes", inner), Dim}}
	if shown := height - 2 - len(hint); shown > 0 && len(body) > shown {
		first := min(max(chosenRow-shown/2, 0), len(body)-shown)
		body = body[first : first+shown]
	}
	return boxRows("Settings", append(body, hint...), width)
}

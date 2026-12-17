package ui

import (
	"cmp"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/changes"
	"pitwall/internal/childterm"
	"pitwall/internal/hooks"
	"pitwall/internal/state"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// NewWithAgent is the pane for the agent, claude, kimi or pi, pitwall started itself, as child, on the
// session of the status file at path: the pane follows that process, whichever session it moves to.
func NewWithAgent(path string, child *childterm.Child, agent string) *Model {
	m := newModel(path, agentProcess(agent, path, child))
	m.claude = child
	if m.sessionID() == agents.KimiPendingSessionID {
		m.tab = "Claude"
	}
	return m
}

// prependInbox moves the requests queued in from, typed before Kimi opened its session, into the
// session's inbox at to, ahead of any queued there since.
func prependInbox(from, to string) {
	queued, err := os.ReadFile(from)
	if err != nil || len(queued) == 0 {
		return
	}
	since, _ := os.ReadFile(to)
	// The pane may see Kimi's session before Kimi's start hook has made its folder.
	os.MkdirAll(filepath.Dir(to), 0o755)
	if os.WriteFile(to, append(queued, since...), 0o644) == nil {
		os.Remove(from)
	}
}

// StartedAgent is the agent the pane started and runs now, after any /agent; nil for none.
func (m *Model) StartedAgent() *childterm.Child { return m.claude }

func agentProcess(agent, path string, child *childterm.Child) agents.Process {
	sessionID := state.SessionIDOf(path)
	switch agent {
	case "kimi":
		return agents.KimiProcessOf(sessionID, child.PID())
	case "pi":
		return agents.PiProcessOf(sessionID, child.PID())
	}
	return agents.ClaudeProcessOf(sessionID, child.PID())
}

// AgentStarter starts agent, claude, kimi or pi, in dir, on a new session with resume "", else on the
// session resume names, ResumeLastSession for its last there; and returns it with the session it is on.
type AgentStarter func(agent, dir, resumeSessionID string) (*childterm.Child, string, error)

// ResumeLastSession, as the session to resume, is the directory's last.
const ResumeLastSession = "last"

type agentSwitch struct {
	agent           string
	resumeSessionID string
	// dir is where the agent starts, "" for the directory the old one was in.
	dir string
	// live is whether another process has the session to resume open.
	live bool
}

// switchAgent ends the agent the pane started and starts the one asked for in its place, in the
// directory the old one was in; the old session stays, to resume.
func (m *Model) switchAgent(to agentSwitch) {
	m.pendingSwitch = nil
	dir := cmp.Or(to.dir, m.workingDirectory())
	child, sessionID, err := m.StartAgent(to.agent, dir, to.resumeSessionID)
	if err != nil {
		m.switchError = err.Error()
		return
	}
	m.claude.End()
	m.claude, m.claudeSized, m.keysHandedToClaude, m.unsentRequests = child, false, false, nil
	path := state.StatusFile(sessionID)
	m.agent = agentProcess(to.agent, path, child)
	m.openSession(path)
	m.tab = "Claude"
}

// piCdOrRename does /cd and /rename for pi: its /name renames the session, and, having no command
// to change directory, it is started again in the new one on the same session.
func (m *Model) piCdOrRename(command, argument string) {
	if command == "/rename" {
		m.typeToClaude("/name " + argument)
		return
	}
	dir := argument
	if home, _ := os.UserHomeDir(); dir == "~" || strings.HasPrefix(dir, "~/") {
		dir = filepath.Join(home, strings.TrimPrefix(dir, "~"))
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(m.workingDirectory(), dir)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		m.switchError = "/cd: no directory " + dir
		return
	}
	m.askToSwitchAgent(agentSwitch{agent: "pi", resumeSessionID: m.sessionID(), dir: dir})
}

func homeDir() string {
	home, _ := os.UserHomeDir()
	return home
}

// workingDirectory is the directory the session last worked in, else the pane's.
func (m *Model) workingDirectory() string {
	if m.sessionReader.LatestCwd != "" {
		return m.sessionReader.LatestCwd
	}
	dir, _ := os.Getwd()
	return dir
}

func (m *Model) claudeExited() bool {
	if m.claude == nil {
		return false
	}
	select {
	case <-m.claude.Exited():
		return true
	default:
		return false
	}
}

// agentWaitingItem is the item under Waiting on you while the agent the pane started waits for a key.
func (m *Model) agentWaitingItem() string {
	agent := m.agent.AgentName()
	if m.trustAsked {
		return trustWords(agent)
	}
	return agent + " waits for a key in the " + agent + " tab: Ctrl+T shows it"
}

func trustWords(agent string) string {
	return agent + " asks whether to trust this folder: answer in the " + agent + " tab (Ctrl+T) or /trust"
}

// claudeWaiting is whether the agent the pane started waits for a key: its record says so, it asks
// whether to trust its folder, or it is a Kimi that hasn't opened its session yet, whose first prompt
// is answered on its own screen.
func (m *Model) claudeWaiting() bool {
	return m.claude != nil && (m.agent.State() == agents.StateWaiting || m.trustAsked || m.sessionID() == agents.KimiPendingSessionID)
}

// The question each agent asks before it works in a folder it hasn't been told to trust, Kimi Code's
// and Claude Code's, and the choice in it that trusts the folder.
var trustQuestions = []struct{ question, trustingChoice string }{
	{"Trust this project?", "Trust and continue"},
	{"Accessing workspace:", "Yes, I trust this folder"},
}

func screenRows(child *childterm.Child) []string {
	width, height := child.Size()
	rows := make([]string, height)
	for y := range height {
		var row strings.Builder
		for x := range width {
			if c := child.CellAt(x, y); c != nil {
				row.WriteString(c.Content)
			}
		}
		rows[y] = strings.TrimSpace(row.String())
	}
	return rows
}

// trustingChoice is the choice that trusts the folder in the trust question the agent's screen shows,
// or "" while it shows none.
func trustingChoice(rows []string) string {
	for _, asked := range trustQuestions {
		question := slices.ContainsFunc(rows, func(row string) bool { return strings.Contains(row, asked.question) })
		if question && slices.ContainsFunc(rows, func(row string) bool { return strings.Contains(row, asked.trustingChoice) }) {
			return asked.trustingChoice
		}
	}
	return ""
}

// /trust moves the agent's cursor one arrow key at a time, and presses Enter only once the cursor is on
// the choice that trusts the folder. After each key it waits for the cursor to move, or for
// trustKeyTimeout, before reading the screen again.
const (
	trustKeyTimeout = time.Second
	trustKeysAtMost = 3
)

type trustRun struct {
	keys int
	// The row the cursor was on when the last key went, and when that was.
	cursorRowAtLastKey int
	lastKeyAt          time.Time
}

// stepTrustRun takes /trust a key further, once the agent has drawn the last key's move.
func (m *Model) stepTrustRun() {
	run := m.trustRun
	if run == nil {
		return
	}
	rows := screenRows(m.claude)
	choice := trustingChoice(rows)
	if choice == "" {
		m.trustRun = nil
		return
	}
	cursor := slices.IndexFunc(rows, func(row string) bool { return strings.HasPrefix(row, "❯") })
	wanted := slices.IndexFunc(rows, func(row string) bool { return strings.Contains(row, choice) })
	if run.keys > 0 && cursor == run.cursorRowAtLastKey && m.now().Sub(run.lastKeyAt) < trustKeyTimeout {
		return
	}
	switch {
	case cursor >= 0 && cursor == wanted:
		m.claude.SendKey(uv.KeyPressEvent{Code: uv.KeyEnter})
		m.trustRun = nil
	case cursor < 0 || run.keys >= trustKeysAtMost:
		m.trustRun = nil
		m.trustError = "/trust couldn't reach “" + choice + "” in " + m.agent.AgentName() + "'s question and pressed no Enter"
	default:
		key := uv.KeyDown
		if wanted < cursor {
			key = uv.KeyUp
		}
		m.claude.SendKey(uv.KeyPressEvent{Code: key})
		run.keys, run.cursorRowAtLastKey, run.lastKeyAt = run.keys+1, cursor, m.now()
	}
}

// keysGoToClaude is whether keys go to Claude rather than the pane: in the Claude tab, while Claude
// waits for a key, while a Kimi the pane started has no session yet, or after Ctrl+K.
func (m *Model) keysGoToClaude() bool {
	return m.claude != nil && m.tab == "Claude" && (m.keysHandedToClaude || m.claudeWaiting())
}

// paneKeepsKey is whether a key stays with the pane while keys go to Claude: Ctrl+K, and while Claude
// only waits for a key, Ctrl+T to move on to another tab.
func (m *Model) paneKeepsKey(key string) bool {
	return key == "ctrl+k" || !m.keysHandedToClaude && (key == "ctrl+t" || key == "ctrl+shift+t")
}

// claudeNotice is what the top line says about the agent the pane started, or "".
func (m *Model) claudeNotice() string {
	agent := m.agent.AgentName()
	switch {
	case m.pendingSwitch != nil && m.pendingSwitch.live:
		if m.agent.State() == agents.StateBusy {
			return agent + " is working and that session is open elsewhere: Enter takes it up, Esc keeps " + agent
		}
		return "Open elsewhere: Enter takes it up, Esc keeps " + agent
	case m.pendingSwitch != nil:
		return agent + " is working: Enter ends it for " + agentNames[m.pendingSwitch.agent] + ", Esc keeps it"
	case m.switchError != "":
		return m.switchError
	case m.trustError != "":
		return m.trustError
	case m.pendingQuitKey != "":
		return m.pendingQuitKey + " again ends " + agent
	case m.keysGoToClaude() && m.keysHandedToClaude:
		return "Keys go to " + agent + ": Ctrl+K gives them back"
	case m.trustAsked:
		return agent + " asks whether to trust this folder: answer it, or /trust"
	case m.keysGoToClaude():
		return agent + " waits for a key: keys go to it"
	case m.claudeWaiting():
		return agent + " waits for a key: Ctrl+T shows it"
	}
	return ""
}

var agentNames = map[string]string{"claude": "Claude", "kimi": "Kimi", "pi": "pi"}

// askToSwitchAgent switches to the agent /agent named or the session /sessions picked, after asking
// while the one running is in the middle of a turn or another process has that session open.
func (m *Model) askToSwitchAgent(to agentSwitch) {
	if m.agent.State() == agents.StateBusy || to.live {
		m.pendingSwitch = &to
		return
	}
	m.switchAgent(to)
}

// typeQueuedRequests types the requests queued in the inbox into Claude's own input, as one pasted
// message, with what the inbox's other ways of delivering them add, and sends them. Claude Code queues
// a message typed while it works, so only a dialog holding the keys, or the user typing to Claude,
// holds them back. A Kimi the pane started takes them as the first prompt that opens its session, once
// its input shows, empty. No key goes to an agent asking whether to trust its folder: Claude Code's
// cursor starts on the choice that exits. pi's extension takes the requests itself.
func (m *Model) typeQueuedRequests() {
	if _, isPi := m.agent.(*agents.PiProcess); m.claude == nil || m.keysHandedToClaude || m.trustAsked || isPi {
		return
	}
	kimiInput, atKimisFirstPrompt := "", false
	if m.sessionID() == agents.KimiPendingSessionID {
		kimiInput, atKimisFirstPrompt = kimiInputLine(m.claude)
	}
	if claudeState := m.agent.State(); claudeState != agents.StateBusy && claudeState != agents.StateIdle && !atKimisFirstPrompt {
		return
	}
	if m.unsentRequests != nil {
		m.sendPastedRequests()
		return
	}
	if atKimisFirstPrompt && kimiInput != "" {
		return
	}
	if queued := state.TakeInbox(m.path); queued != "" {
		m.claude.Paste(hooks.InboxHeader + "\n" + queued)
		m.unsentRequests = &unsentRequests{pastedAt: m.now()}
	}
}

// Claude Code drops an Enter that comes while it is still taking in a paste, so Enter waits until the
// paste shows in its input, and is pressed again while the requests stay there.
const (
	pasteShowTimeout    = 2 * time.Second
	enterRepeatInterval = time.Second
	enterPressesAtMost  = 3
)

type unsentRequests struct {
	pastedAt, pressedAt time.Time
	presses             int
}

func (m *Model) sendPastedRequests() {
	r := m.unsentRequests
	shown := claudeInputShowsRequests(m.claude)
	if _, isKimi := m.agent.(*agents.KimiProcess); isKimi {
		shown = kimiInputShowsRequests(m.claude)
	}
	switch {
	case r.presses > 0 && !shown || r.presses >= enterPressesAtMost:
		m.unsentRequests = nil
		return
	case r.presses == 0 && !shown && m.now().Sub(r.pastedAt) < pasteShowTimeout:
		return
	case r.presses > 0 && m.now().Sub(r.pressedAt) < enterRepeatInterval:
		return
	}
	m.claude.SendKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	r.presses++
	r.pressedAt = m.now()
}

// claudeInputShowsRequests is whether Claude's input, its last row starting ❯, holds pasted requests:
// their first line, or the placeholder Claude Code puts in place of a long paste.
func claudeInputShowsRequests(claude *childterm.Child) bool {
	width, height := claude.Size()
	for y := height - 1; y >= 0; y-- {
		var row strings.Builder
		for x := range width {
			if c := claude.CellAt(x, y); c != nil {
				row.WriteString(c.Content)
			}
		}
		input, isInput := strings.CutPrefix(strings.TrimSpace(row.String()), "❯")
		if isInput {
			input = strings.TrimSpace(input)
			return input != "" && (strings.HasPrefix(hooks.InboxHeader, input) || strings.HasPrefix(input, "[Pasted text"))
		}
	}
	return false
}

// kimiInputShowsRequests is whether Kimi's input holds pasted requests: their first line, or the
// [paste #N …] Kimi Code puts in place of a long paste. Kimi marks the messages already sent with ❯, so
// Claude's check would find them there.
func kimiInputShowsRequests(kimi *childterm.Child) bool {
	input, found := kimiInputLine(kimi)
	return found && input != "" && (strings.HasPrefix(hooks.InboxHeader, input) || strings.HasPrefix(input, hooks.InboxHeader) || strings.HasPrefix(input, "[paste #"))
}

// kimiInputLine is the first line of Kimi's input, the lines between the last two rules of ─ on its
// screen, less its > prompt, and whether its screen shows an input. Kimi Code has drawn the rules both
// bare and as the top and bottom of a box of ╭╮│╰╯.
func kimiInputLine(kimi *childterm.Child) (string, bool) {
	rows := screenRows(kimi)
	var input string
	rules := 0
	for y := len(rows) - 1; y >= 0 && rules < 2; y-- {
		line := rows[y]
		switch {
		case line != "" && strings.Trim(line, "─╭╮╰╯") == "" && strings.Contains(line, "─"):
			rules++
		case rules == 1:
			if line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(strings.Trim(line, "│")), ">")); line != "" {
				input = line
			}
		}
	}
	return input, rules == 2
}

// claudeSize is the size of Claude's terminal inside a border rows high and the pane's width wide.
func (m *Model) claudeSize(rows int) (width, height int) {
	return max(m.width-2, 1), max(rows-2, 1)
}

// typeToClaude types text into Claude's own input, key by key as a user would, and sends it.
func (m *Model) typeToClaude(text string) {
	if m.claude != nil {
		for _, r := range text {
			m.claude.SendKey(uv.KeyPressEvent{Code: r, Text: string(r)})
		}
		m.claude.SendKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	}
}

// drawClaude draws Claude's screen in a border in rows of the frame from top, giving its terminal
// the size inside the border.
func (m *Model) drawClaude(f *frame, top, rows int) {
	width, height := m.claudeSize(rows)
	f.claudeHeight = height
	f.claudeScreen = image.Rect(1, top+1, 1+width, top+1+height)
	m.claudeSized = true
	m.claude.Resize(width, height)
	f.screen.AddStr(top, 0, "╭"+strings.Repeat("─", width)+"╮", Dim)
	label := changes.TildePath(m.sessionReader.LatestCwd)
	if project := m.projectLabel(); m.projectPlace == "agent-frame" && project != "" {
		label = strings.TrimPrefix(label+" · "+project, " · ")
	}
	if label != "" {
		room := width - 4
		if overflow := DisplayWidth(label) - room; overflow > 0 {
			label = ansi.TruncateLeft(label, overflow+1, "…")
		}
		f.screen.AddNStr(top, 2, " "+label+" ", width-2, Dim)
	}
	for y := range height {
		f.screen.AddStr(top+1+y, 0, "│", Dim)
		f.screen.AddStr(top+1+y, width+1, "│", Dim)
	}
	f.screen.AddStr(top+1+height, 0, "╰"+strings.Repeat("─", width)+"╯", Dim)
	back := m.claude.ScrollOffset()
	if back > 0 {
		f.screen.AddNStr(top+1+height, 2, " ↑ "+strconv.Itoa(back)+" lines ", width-2, Dim)
	}
	for y := range height {
		for x := 0; x < width; x++ {
			c := m.claude.ViewCellAt(x, y, back)
			if c == nil || c.Width == 0 {
				continue
			}
			sgr := ""
			if !c.Style.IsZero() {
				sgr = c.Style.String()
			}
			f.screen.SetCell(top+1+y, 1+x, cmp.Or(c.Content, " "), c.Width, sgr)
			f.screen.SetLink(top+1+y, 1+x, c.Width, c.Link.URL)
			x += c.Width - 1
		}
	}
}

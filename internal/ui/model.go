package ui

import (
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/sys/unix"

	"pitwall/internal/agents"
	"pitwall/internal/changes"
	"pitwall/internal/childterm"
	"pitwall/internal/gdoc"
	"pitwall/internal/ratelimits"
	"pitwall/internal/resume"
	"pitwall/internal/state"
	"pitwall/internal/statesync"
	"pitwall/internal/status"
	"pitwall/internal/widgets"
)

var Tabs = []string{"Status", "Replies", "Plan", "Artifacts", "Widgets", "Changes", "Later", "Claude"}

// shownTabs are the tabs in the tab bar: Replies only once the agent has replied to a question, or
// while it is open; Artifacts and Widgets likewise once the session has one; Claude only for the Claude the pane started.
func shownTabs(current string, f *frame, hasClaude bool) []string {
	return slices.DeleteFunc(slices.Clone(Tabs), func(tab string) bool {
		return tab == "Replies" && len(f.replies) == 0 && current != "Replies" ||
			tab == "Artifacts" && !f.hasArtifacts() && current != "Artifacts" || tab == "Widgets" && len(f.widgets) == 0 && current != "Widgets" ||
			tab == "Claude" && !hasClaude
	})
}

const tabDivider = "  │  "

// How often the pane reads the status again with no key pressed, as curses' timeout did.
const tickInterval = 500 * time.Millisecond

type tickMsg time.Time

// scrolledMsg draws one frame for the wheel steps queued since the last frame.
type scrolledMsg struct{}

func tick() tea.Cmd {
	return tea.Tick(tickInterval, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Model is the pane: what it shows and how, kept between frames; the frame works out the rest.
type Model struct {
	path  string
	agent agents.Process
	// Whether each session that owns an artifact of the project ran when last asked, and when that was.
	sessionsRunning map[string]sessionRunning
	// The Claude Code pitwall started itself, which ends with the pane; nil when it follows one started elsewhere.
	claude *childterm.Child
	// The Claude tab has been shown, and so given Claude's terminal its size.
	claudeSized bool
	// Ctrl+K handed every key to the Claude the pane started, until Ctrl+K again.
	keysHandedToClaude bool
	// Requests pasted into Claude's input that Enter hasn't yet been seen to send.
	unsentRequests *unsentRequests
	// The quit key (Ctrl+C or Ctrl+D) pressed last; the same key again ends the Claude the pane started.
	pendingQuitKey string
	// StartAgent starts the agent /agent switches to; pendingSwitch is that switch while the pane asks
	// first, the agent being in the middle of a turn, and switchError why the last one failed.
	StartAgent    AgentStarter
	pendingSwitch *agentSwitch
	switchError   string
	// The agent the pane started asks whether to trust its folder, as its screen read last frame;
	// trustRun is /trust on its way to the choice that trusts it, and trustError why it gave up.
	trustAsked bool
	trustRun   *trustRun
	trustError string
	// Where the pane answers that question by itself: one of autoTrustPlaces.
	autoTrust     string
	line          *InputLine
	sessionReader *agents.SessionTranscriptReader
	stepTimes     *StepTimes
	title         string

	width, height int
	scroll        int
	status        *status.Status
	statusMtime   time.Time
	// The status file as last read, for a copy of its lines as written.
	statusFileText string
	// OSC 52 writes waiting to go to the terminal.
	pendingClipboardWrites []string
	// The project's Google Docs, kept synced off the render loop, and a Doc's address /gdoc was given to open.
	gdocWatcher     *gdoc.Watcher
	pendingGdocOpen string
	// How the state dir's last sync went, as read when its file was last written then.
	lastSync      statesync.LastSync
	lastSyncMtime time.Time
	answerBox     *AnswerBox
	// Escape hides the answer box until the line is edited.
	answerBoxHidden bool
	openedFolds     map[string]bool
	// Steps whose substeps were folded (true) or opened (false) by hand, by status.StepFoldKey.
	stepFoldOverrides map[string]bool
	// Per tab: select mode, where ↑↓ move a selection and typing comments on it, or input mode,
	// where the line at the bottom has the cursor.
	selectingIn map[string]bool
	// Keeps the selected line in the middle while the text scrolls under it, rather than at the edge.
	centredScrolling bool
	reviewInStatus   bool
	notifyLevel      string
	// Drawn for `pitwall screen`: Enter sends nothing typed on the input line, neither request nor command.
	headless       bool
	notifiedStatus *status.Status
	notifiedState  string
	// The questions replied to at the last read, to notify of a new reply; nil before the first.
	notifiedReplies map[string]bool
	// The reset of the usage-limit wait last notified.
	notifiedResetAt time.Time
	// The key of the selected line in the status, kept by its text.
	selectedKey       string
	scrollToSelection bool
	tab               string
	// Whether ↑ from the first line moved the selection up to the tabs, where ←→ pick one.
	tabsFocused   bool
	commandChoice int
	// The revisions /base or /source offers in the menu, nil when neither is picking one.
	revisionPicker *revisionPicker
	// The revisions the menu offers after a typed /base or /source, kept while the line starts with it.
	inlineRevisionPicker *revisionPicker
	sessionPicker        *SessionPicker
	settingsView         *settingsView
	// syncRunning is a sync /sync-now started that hasn't ended.
	syncRunning bool
	// RunPitwall runs pitwall's own CLI, as /sync-now does; runPitwallBinary but in tests.
	RunPitwall func(args ...string) (string, error)
	// pendingCommands run once the frame is drawn.
	pendingCommands []tea.Cmd
	textBox         *TextBox
	opener          string
	pressedLink     *pressedLink
	pendingBell     bool
	// The title the terminal tab and the Rex pane were last named after.
	terminalTabTitle string
	// The clock the pane goes by, time.Now but in tests, which move it on.
	now      func() time.Time
	quitting bool
	// /update or SIGUSR1 asked for the binary to be built again, which runs once the frame is drawn.
	pendingBuild bool
	// /update asked for pitwall to be updated, which starts once the frame is drawn.
	pendingUpdate bool
	update        updateState
	// updateCheckOn is whether the pane looks for new commits of pitwall, as settings.json says.
	updateCheckOn bool
	// panesNotRestartedNote names the panes the last /update couldn't restart.
	panesNotRestartedNote string
	// What the pane shows, for the binary started again in its place by /update.
	reloadStateJSON string
	// The plans under review last frame, for a plan the agent has just written to be shown.
	plansWereUnderReview []string

	// The plan's text as last read, kept while an @ is being typed; nil outside the Plan tab.
	planText *string
	// The plan whose rounds, what each comment on it changed, the Plan tab shows in its place.
	roundsShownFor string
	// The plans before a rewrite opened in the rounds view, which are folded until then, by the line that folds them.
	openedPlansBeforeRewrite map[string]bool
	// The selected line of the text a tab other than Status shows, by its index among the lines that can be selected.
	selected int
	// Where Shift+↑↓ or Shift+click began to extend the selection, which runs from it to selected; nil for one line.
	selectionAnchor *selectionAnchor
	// The plan headings whose sections ← folded, by their text.
	foldedSections map[string]bool
	// The changes in the plan under review that Shift+← folded, by changeFoldKey.
	foldedChanges map[string]bool
	// The dismissed replies opened again by → in the Replies tab, by their headings.
	unfoldedDismissedReplies map[string]bool
	// The ticked list items opened by → in a plan or an artifact, which start folded, by their text.
	openedTickedItems map[string]bool
	// The plan picked from the list of the session's plans; "" shows the latest.
	chosenPlan string
	// A draft opened from + New plan whose first line isn't saved yet: it has no file until then.
	unsavedNewDraft string
	// The plan whose thoughts, the draft it was made from, are shown in its place.
	thoughtsShownFor string
	// The draft shown, or the Later tab's ideas, as the text being written in it.
	editor *MarkdownEditor
	// Whether the list of plans beside the plan has the focus, as the file list beside a diff can;
	// in the Artifacts tab, the list of artifacts.
	planListFocused bool
	// The artifact picked from the Artifacts tab's list; "" shows the one changed last.
	chosenArtifact string
	// Whether the Artifacts tab's list shows the archived artifacts under its Archived row.
	archivedArtifactsShown bool
	// Whether the Plan tab's list shows the archived plans under its Archived row.
	archivedPlansShown bool
	// The entry of the list beside the text that Shift+↑↓ started a selection from, "" with none; the
	// selection runs from it to the entry picked, for Ctrl+X to archive or bring back together.
	listSelectionAnchor string
	// The session's widgets' runs, and what they asked the pane to send; the box selected in the Widgets
	// tab, and the widget opened full size there, "" for the grid.
	widgetRunner   *widgets.Runner
	widgetEvents   *widgetEvents
	selectedWidget string
	openedWidget   string
	widgetSizes    map[string]widgetSize
	// unfoldedGdocs are the Google Docs, by id, whose tabs the Artifacts list shows under the Doc's entry.
	unfoldedGdocs map[string]bool
	// The artifact the Artifacts tab showed at the last frame, "" outside it: leaving it marks it seen.
	artifactLookedAt string
	// How many versions back from now the Artifacts tab shows the artifact, 0 as it is now; and which.
	artifactVersionsBack     int
	artifactVersionsBackFile string
	// The list beside the plan, the artifact or the diff, by tab, as /split or Ctrl+B last set it there and
	// as settingsFile keeps it; a tab without one leaves it to the width and PITWALL_DIFF.
	splitView    map[string]bool
	settingsFile string
	// How the rate-limit windows are worded and where they show, as settingsFile keeps them.
	usageView, usagePlace string
	// Where the session's project shows, as settingsFile keeps it.
	projectPlace string
	// The tab shown before this one, for a jump back; and the jumps made, as settingsFile keeps them.
	previousTab string
	tabJumps    int
	// A note in the footer until footerNoteUntil: the key that jumps to the tab just reached, or what a copy took.
	footerNote      string
	footerNoteUntil time.Time
	// Claude Code's rate limits as `pitwall statusline` last kept them for the session, and that file's mtime.
	claudeRateLimits      ratelimits.Reading
	claudeRateLimitsMtime time.Time
	// FetchKimiRateLimits reads a Kimi session's rate limits from Kimi's API; nil leaves them unshown.
	FetchKimiRateLimits func() (ratelimits.Reading, bool)
	// FetchPiKimiRateLimits reads them for a pi signed in to Kimi Code, with pi's own sign-in.
	FetchPiKimiRateLimits func() (ratelimits.Reading, bool)
	// The last of those fetched, set from the goroutine that fetched them, and when the last fetch began.
	kimiRateLimits     atomic.Pointer[ratelimits.Reading]
	kimiFetchStartedAt time.Time
	// A line to select once the text it is in is drawn.
	pendingSelectedLine string
	// Whether the selected line, a section or hunk just moved to, goes to the top, so what is under it shows.
	selectionToTop bool
	// Where the caret was when the view last followed it: the wheel may move the view off it until it moves.
	followedCaret editorCaret
	// The idea /stash has just made, for the Later tab to open with the caret on.
	ideaToShow string
	// Which of the Later list's ideas show their details, kept while the tab's editor is opened anew.
	ideaFolds *IdeaFolds
	// The project whose plan drafts stashed before the Later tab have been moved into its list.
	legacyDraftsMovedFor string
	changes              *changes.Session

	// The Changes tab: which changes it shows, the file whose diff is shown, and whether its file list has the focus.
	changesScope    changes.Scope
	currentFile     *changes.FileKey
	fileListFocused bool
	// A directory picked in the file list, which Ctrl+Y reviews whole; the diff shows its first file.
	currentDirectory *changes.FileKey
	// The directories and repos folded in the file list, whose files Ctrl+N and the next file to review skip.
	foldedInFileList map[changes.FileKey]bool
	// The commit opened from the changes, Commit "" for the uncommitted changes; and the line selected before it opened, to go back to.
	openedChange       *changes.OpenedChange
	selectedBeforeOpen int
	sideBySide         bool
	// A hunk to select once the next file's diff is drawn: 0 its first, -1 its last.
	pendingHunkIndex *int
	// The commits opened in the graph to show their files.
	openedCommits map[string]bool
	// When each file was reviewed in this pane, so it leaves Since review a while after.
	reviewedAt map[changes.FileKey]time.Time
	// The last diffs read: the shown file's, the graph, and each opened commit's with when it was read.
	fileDiff    *cachedFileDiff
	graphKey    *commitGraphKey
	graph       changes.CommitGraph
	openedDiffs map[changes.OpenedChange]openedDiff

	frame frame
	// A wheel step has scrolled since the last frame, which a scrolledMsg will draw.
	scrollFramePending bool
	profile            frameProfile
}

type cachedFileDiff struct {
	key      fileDiffKey
	document changes.Document
}

type fileDiffKey struct {
	scope      changes.Scope
	file       changes.FileKey
	generation int
	halfWidth  int
}

type commitGraphKey struct {
	generation int
	opened     string
}

type openedDiff struct {
	readAt   time.Time
	document changes.Document
}

type editorCaret struct {
	file         string
	line, column int
}

type pressedLink struct {
	url  string
	y, x int
}

func New(path string) *Model {
	return newModel(path, agents.NewProcess(state.SessionIDOf(path)))
}

func newModel(path string, agent agents.Process) *Model {
	notifyLevel := os.Getenv("PITWALL_NOTIFY")
	if indexOf(NotifyLevels, notifyLevel) < 0 {
		notifyLevel = "questions"
	}
	saved := readSettings(defaultSettingsPath())
	m := &Model{
		agent:                    agent,
		width:                    80,
		height:                   24,
		openedFolds:              map[string]bool{},
		stepFoldOverrides:        map[string]bool{},
		foldedSections:           map[string]bool{},
		foldedChanges:            map[string]bool{},
		unfoldedDismissedReplies: map[string]bool{},
		openedTickedItems:        map[string]bool{},
		openedPlansBeforeRewrite: map[string]bool{},
		changesScope:             changes.ScopeSinceReview,
		sideBySide:               os.Getenv("PITWALL_SIDE_BY_SIDE") == "on",
		openedCommits:            map[string]bool{},
		reviewedAt:               map[changes.FileKey]time.Time{},
		foldedInFileList:         map[changes.FileKey]bool{},
		openedDiffs:              map[changes.OpenedChange]openedDiff{},
		selectingIn:              map[string]bool{"Status": os.Getenv("PITWALL_SELECTION") == "on", "Replies": true, "Plan": true, "Artifacts": true, "Widgets": true, "Changes": true, "Later": true},
		centredScrolling:         os.Getenv("PITWALL_SCROLL") == "centre",
		reviewInStatus:           os.Getenv("PITWALL_REVIEW_IN_STATUS") == "on",
		notifyLevel:              notifyLevel,
		tab:                      "Status",
		splitView:                saved.SplitView,
		updateCheckOn:            saved.UpdateCheck == nil || *saved.UpdateCheck,
		update:                   newUpdateState(CloneDir()),
		usageView:                saved.UsageView,
		usagePlace:               saved.UsagePlace,
		projectPlace:             saved.ProjectPlace,
		autoTrust:                saved.AutoTrust,
		tabJumps:                 saved.TabJumps,
		settingsFile:             defaultSettingsPath(),
		opener:                   linkOpener(),
		now:                      time.Now,
	}
	m.openSession(path)
	m.restore()
	return m
}

func (m *Model) sessionID() string { return state.SessionIDOf(m.path) }

// openSession shows the session whose status file is path, from the top.
func (m *Model) openSession(path string) {
	m.path = path
	_, isKimi := m.agent.(*agents.KimiProcess)
	_, isPi := m.agent.(*agents.PiProcess)
	m.line, m.sessionReader, m.stepTimes = InputLineFor(path), &agents.SessionTranscriptReader{SessionID: m.sessionID(), IsKimi: isKimi, IsPi: isPi}, StepTimesFor(path)
	m.line.QueuePlanComment = m.queuePlanComment
	m.scroll, m.status, m.answerBox = 0, nil, nil
	m.planText, m.plansWereUnderReview, m.selected = nil, nil, 0
	if m.tab != "Later" && m.tab != "Claude" {
		m.tab = "Status"
	}
	m.claudeRateLimits, m.claudeRateLimitsMtime = ratelimits.Reading{}, time.Time{}
	m.changes = changes.NewSession(m.sessionID(), isKimi, changes.DefaultDirs())
	m.widgetRunner, m.openedWidget = nil, ""
	m.changes.Now = func() time.Time { return m.now() }
}

func (m *Model) Init() tea.Cmd {
	m.startGdocWatcher()
	m.render()
	return tea.Batch(tick(), m.scheduleUpdateCheck(firstUpdateCheckDelay))
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	m.profile.begin(msg, profileFile(m.path))
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tickMsg:
		// A closed terminal sends no hangup the pane can count on, so it would run on unseen.
		if TerminalHungUp() || m.claudeExited() {
			m.quitting = true
			return m, tea.Quit
		}
		m.render()
		return m, tea.Batch(tick(), m.bell(), m.nameTerminalTab(), m.writeClipboard())
	case tea.KeyPressMsg:
		msg = tea.KeyPressMsg(shortcutOnEnglishKey(uv.Key(msg)))
		if m.keysGoToClaude() && !m.paneKeepsKey(msg.String()) {
			m.claude.SendKey(uv.KeyPressEvent(msg))
		} else {
			m.press(KeyOf(msg))
		}
	case tea.PasteMsg:
		if m.keysGoToClaude() {
			m.claude.Paste(msg.Content)
			break
		}
		// In the text of a draft or the Later tab a pasted line break is Enter; in the input line,
		// where Enter sends, it is Shift+Enter, and a long paste goes in as a chip.
		content := strings.ReplaceAll(msg.Content, "\r\n", "\n")
		if !m.frame.typingInDraft {
			if content = strings.TrimRight(content, "\n"); IsLongPaste(content) {
				m.line.PasteAsChip(content)
				break
			}
		}
		for _, r := range content {
			switch {
			case r != '\n' && r != '\r':
				m.press(Key{Name: string(r), Text: string(r)})
			case m.frame.typingInDraft:
				m.press(Key{Name: "enter"})
			default:
				m.press(Key{Name: "shift+enter"})
			}
		}
	case tea.MouseWheelMsg:
		m.mouse(msg)
		// A wheel sends steps faster than a frame is made, so the frame waits for the steps already sent.
		if !m.scrollFramePending {
			m.scrollFramePending = true
			return m, func() tea.Msg { return scrolledMsg{} }
		}
		return m, nil
	case scrolledMsg:
		m.scrollFramePending = false
	case tea.MouseMsg:
		m.mouse(msg)
	case RebuildMsg:
		m.pendingBuild = true
	case updateCheckDueMsg, updateCheckedMsg, updateFailedMsg, updatedMsg:
		if cmd := m.handleUpdateMsg(msg); cmd != nil {
			m.render()
			return m, cmd
		}
	case gdocOpenedMsg:
		m.gdocOpened(msg)
	case pitwallRanMsg:
		m.pitwallRan(msg)
	case builtMsg:
		m.update.running = false
		if msg.errorLines == nil {
			m.reload()
		} else {
			m.textBox = &TextBox{"The new code fails to build", msg.errorLines}
		}
	}
	if m.quitting {
		return m, tea.Quit
	}
	m.render()
	var build tea.Cmd
	if m.pendingUpdate {
		m.pendingUpdate, build = false, m.startUpdate()
	}
	if m.pendingBuild {
		m.pendingBuild, build = false, rebuild
	}
	var openGdoc tea.Cmd
	if m.pendingGdocOpen != "" {
		openGdoc, m.pendingGdocOpen = m.openGdoc(m.pendingGdocOpen), ""
	}
	pending := m.pendingCommands
	m.pendingCommands = nil
	return m, tea.Batch(append([]tea.Cmd{m.bell(), m.nameTerminalTab(), build, m.writeClipboard(), openGdoc}, pending...)...)
}

// TerminalHungUp is whether the terminal on stdin has hung up, its other end closed; a read would
// then end at once, though the terminal still answers tcgetattr.
func TerminalHungUp() bool {
	fds := []unix.PollFd{{Fd: int32(os.Stdin.Fd()), Events: unix.POLLIN}}
	n, err := unix.Poll(fds, 0)
	return err == nil && n > 0 && fds[0].Revents&unix.POLLHUP != 0
}

func (m *Model) writeClipboard() tea.Cmd {
	if m.claude != nil {
		for _, body := range m.claude.TakeClipboardWrites() {
			m.pendingClipboardWrites = append(m.pendingClipboardWrites, osc52Sequences(body)...)
		}
	}
	var writes []tea.Cmd
	for _, sequence := range m.pendingClipboardWrites {
		writes = append(writes, tea.Raw(sequence))
	}
	m.pendingClipboardWrites = nil
	return tea.Sequence(writes...)
}

func (m *Model) bell() tea.Cmd {
	if !m.pendingBell {
		return nil
	}
	m.pendingBell = false
	return tea.Raw("\a")
}

// nameTerminalTab names the terminal tab after the session when its title changes. Bubble Tea
// sends the title as the window's, OSC 2, but iTerm2 names a tab after the icon name, OSC 1, so
// that goes too. Rex names a tab and a pane by labels of its own, which rex sets off the render loop.
func (m *Model) nameTerminalTab() tea.Cmd {
	if m.title == "" || m.title == m.terminalTabTitle {
		return nil
	}
	title := m.title
	m.terminalTabTitle = title
	return tea.Batch(tea.Raw(ansi.SetIconName(title)), func() tea.Msg {
		agents.LabelRexPaneAndTab(title)
		return nil
	})
}

// KeyOf is the key pressed, by Bubble Tea's name for it, with the text it types unless a modifier is held.
func KeyOf(msg tea.KeyPressMsg) Key {
	key := msg.Key()
	if key.Text != "" && key.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
		return Key{Name: msg.String(), Text: key.Text}
	}
	return Key{Name: msg.String()}
}

func (m *Model) View() tea.View {
	defer m.profile.write()
	endView := m.profile.part("view")
	view := tea.NewView(m.frame.screen.Render())
	endView()
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	// So that a terminal that can tells which English key a Ctrl or Alt shortcut was pressed on in another layout.
	view.KeyboardEnhancements.ReportAlternateKeys = true
	view.WindowTitle = m.title
	if m.frame.cursorShown {
		view.Cursor = tea.NewCursor(m.frame.screen.CursorX, m.frame.screen.CursorY)
	}
	return view
}

// readStatus reads the status file again, unless an @N is being typed, which would move the @N labels.
func (m *Model) readStatus(numbered bool) {
	if numbered && m.status != nil {
		return
	}
	info, err := os.Stat(m.path)
	if err != nil {
		m.status, m.statusMtime, m.statusFileText = nil, time.Time{}, ""
		return
	}
	text, err := os.ReadFile(m.path)
	if err != nil {
		return
	}
	parsed := status.Parse(string(text))
	if m.claudeWaiting() {
		parsed.WaitingOnYou = append([]string{m.agentWaitingItem()}, parsed.WaitingOnYou...)
	}
	if wait, ok := resume.Read(m.path); ok {
		markWaitingOnLimit(&parsed, wait)
	}
	parsed.ReadSubagentFiles(m.path)
	m.status, m.statusMtime, m.statusFileText = &parsed, info.ModTime(), string(text)
	m.stepTimes.Record(parsed, m.now())
}

func (m *Model) pauseFile() string { return state.SessionFile(m.path, "pause") }

func (m *Model) pauseState() string {
	switch {
	case fileExists(m.pauseFile()):
		return "pausing"
	case fileExists(state.SessionFile(m.path, "paused")):
		return "paused"
	}
	return ""
}

func (m *Model) setTab(tab string) {
	m.tab, m.openedChange = tab, nil
	m.selected, m.scroll, m.scrollToSelection = 0, 0, true
}

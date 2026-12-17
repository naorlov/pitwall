package ui

import (
	"cmp"
	"fmt"
	"image"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"pitwall/internal/agents"
	"pitwall/internal/artifacts"
	"pitwall/internal/changes"
	"pitwall/internal/gdoc"
	"pitwall/internal/handover"
	"pitwall/internal/later"
	"pitwall/internal/plans"
	"pitwall/internal/replies"
	"pitwall/internal/rounds"
	"pitwall/internal/state"
	"pitwall/internal/statesync"
	"pitwall/internal/status"
	"pitwall/internal/widgets"
)

var (
	changeReferencePattern = regexp.MustCompile(`^@(file|commit|uncommitted|repo) `)
	commandPrefixPattern   = regexp.MustCompile(`^/\S*$`)
	// A commit's file is part of the place only when a :line follows it.
	reviewPlacePattern = regexp.MustCompile(`^(@(?:file|uncommitted|repo) [^\s:]+|@commit \S+ [^\s:]+:|@commit \S+)(\S*) ?(.*)`)
)

// request is a request on its way to the agent, with how it is drawn: queued, or delivered and not yet acted on.
type request struct {
	text       string
	mark       string
	attr       Attr
	marginNote string
}

type tabSpan struct {
	start, end int
	tab        string
}

// frame is what the last drawing worked out, which the keys and clicks after it act on.
type frame struct {
	// The move offered above the view, nil when none is.
	offer *projectOffer
	// The rows of the Claude tab's body, which Claude's terminal is given.
	claudeHeight int
	// Where Claude's terminal is drawn, empty when it isn't; mouse events there go to it.
	claudeScreen  image.Rectangle
	screen        *Screen
	cursorShown   bool
	numbered      bool
	numberedItems []string
	openQuestions []status.Question
	render        RenderedStatus
	body          []Row
	sources       []int
	shown         []ShownRow
	headerRows    int
	bodyHeight    int
	tabSpans      []tabSpan
	// Where the Branch scope's range is in the header's second row: from start, the source from
	// sourceStart, 0 when the title names no source, to end.
	rangeTitle struct{ start, sourceStart, end int }
	commands   []Command
	context    CommandContext
	selecting  bool
	queued     []string
	links      []shownLink
	// The first row under the body.
	bodyBottom int

	// The text a tab other than Status shows, nil with the status; and how it was drawn.
	document *string
	// The agent's replies, oldest first, and the questions of those dismissed.
	replies            []replies.Reply
	dismissedQuestions map[string]bool
	// The ticked list items of the plan or artifact shown, by their text.
	tickedItems    map[string]bool
	replyCardShown bool
	plan           RenderedPlan
	// Columns left of the body, for the list beside it.
	left int
	// The column the body's text starts at, right of the gutter.
	textLeft int

	// The plan under review the keys act on: the one shown, else the first.
	planFile                string
	plansUnderReview        []string
	planUnderReview         bool
	draftFiles              []string
	planBeingWrittenEntries []string
	planListEntries         []string
	shownPlanFile           string
	// The file whose text the Plan tab shows: the plan's, or the thoughts shown in its place.
	shownTextFile         string
	planExists            bool
	newPlanShown          bool
	planDraftShown        bool
	hasThoughts           bool
	planBeingWrittenShown bool
	// Which plan each row of the list of plans drawn stands for, from its first shown.
	shownPlanListFiles []string
	planListAvailable  bool
	planListCoversBody bool
	listArrowShown     bool
	// The comments on the plan under review, each with the plan's text before and after it was answered.
	planRounds rounds.Rounds
	// The comments on the plan shown, under review or decided; and whether the rounds view shows them in its place.
	shownPlanRounds rounds.Rounds
	roundsShown     bool
	// The lines of the plan under review, as shown, changed since the version the user reviewed; nil
	// before their first comment, and while another plan or the rounds view is shown.
	planChanges *rounds.Comparison

	// The Artifacts tab, which shares the Plan tab's list and view: the session's artifacts, those
	// archived, whether one is shown, and the comments on it.
	artifactFiles         []string
	archivedArtifactFiles []string
	// The Plan tab's archived plans, listed under its Archived row.
	archivedPlanFiles []string
	artifactShown     bool
	artifactRounds    rounds.Rounds

	// The Widgets tab: the session's widgets and their last runs, the widget each step shows under it by
	// the step's text, and where the grid drew each box, which it draws in place of a document.
	widgets      []widgets.Widget
	widgetStates map[string]widgets.State
	widgetByStep map[string]string
	widgetBoxes  []widgetBox
	widgetGrid   bool

	editorShown   bool
	typingInDraft bool
	editorWidth   int
	ideasDir      string
	caretIdeaFile string

	// The Changes tab: what each line of its text is, the files its scope lists and the one shown.
	changeLines  changes.ChangeLines
	filesInScope []*changes.ScopedFile
	fileKeys     []changes.FileKey
	// The files a directory or repo folded in the file list folds away.
	filesInFolds map[changes.FileKey]bool
	shownFile    *changes.ScopedFile
	allReviewed  bool
	// The session's repos hidden from its changes, with Ctrl+X or /hide-repo.
	hiddenRepoCount int
	// The rows of the graph that start a commit.
	commitRows         map[string]bool
	fileListCoversBody bool
	// What each row of the file list drawn stands for, from its first shown.
	shownRowKeys []*changes.FileKey
	// The command whose arguments the menu lists, "" when it lists commands, and the text typed after it.
	argumentsCommand, argumentTyped string
}

type shownLink struct {
	y, x, n int
	url     string
}

// tabBar is the top line: each tab, the current one bold and underlined, reversed while ↑ has moved
// the selection up to the tabs, with how many things wait in it; and where each tab is, for a click.
// Tabs that don't fit in width are cut off around the current one, a ◀ or ▶ marking the side; a
// click on it goes to the tab next beyond it.
func tabBar(tabs []string, current string, waiting map[string]int, focused bool, width int, agentName, agentState string) (HeaderRow, []tabSpan) {
	labels := make([]string, len(tabs))
	dot, dotAttr := agentStateDot(agentState)
	for i, tab := range tabs {
		labels[i] = tab
		// The tab of the agent the pane started is named after it.
		if tab == "Claude" {
			labels[i] = agentName + dot
		}
		// A waiting agent's dot already says so.
		if waiting[tab] > 0 && !(tab == "Claude" && agentState == agents.StateWaiting) {
			labels[i] += " ·" + strconv.Itoa(waiting[tab])
		}
	}
	// How wide the tabs from first to last are, with the divider after them and a › when some follow.
	rowWidth := func(first, last int) int {
		total := LabelGutterWidth + DisplayWidth(tabDivider) - 3
		for i := first; i <= last; i++ {
			total += DisplayWidth(labels[i]) + 3
		}
		if last < len(tabs)-1 {
			total += DisplayWidth(tabsMoreRight)
		}
		return total
	}
	first, last := 0, len(tabs)-1
	if rowWidth(first, last) > width-1 {
		currentIndex := max(indexOf(tabs, current), 0)
		last = currentIndex
		for first < currentIndex && rowWidth(first, last) > width-1 {
			first++
		}
		for last < len(tabs)-1 && rowWidth(first, last+1) <= width-1 {
			last++
		}
	}
	segments := HeaderRow{{strings.Repeat(" ", LabelGutterWidth), 0}}
	var spans []tabSpan
	if first > 0 {
		segments[0] = Segment{tabsMoreLeft + strings.Repeat(" ", LabelGutterWidth-DisplayWidth(tabsMoreLeft)), Dim}
		spans = append(spans, tabSpan{0, DisplayWidth(tabsMoreLeft), tabs[first-1]})
	}
	column := LabelGutterWidth
	for i := first; i <= last; i++ {
		if i > first {
			segments = append(segments, Segment{"   ", 0})
			column += 3
		}
		attr := Dim
		if tabs[i] == current {
			attr = Bold | Underline
			if focused {
				attr = Reverse
			}
		}
		// The letter that jumps to the tab is underlined, where the label starts with it.
		if letter := tabJumpLetters[tabs[i]]; letter != "" && strings.HasPrefix(strings.ToLower(labels[i]), letter) {
			segments = append(segments, Segment{labels[i][:1], attr | Underline}, Segment{labels[i][1:], attr})
		} else {
			segments = append(segments, Segment{labels[i], attr})
		}
		if last := segments[len(segments)-1]; tabs[i] == "Claude" && dot != "" {
			before, after, _ := strings.Cut(last.Text, dot)
			segments = append(segments[:len(segments)-1], Segment{before, last.Attr}, Segment{dot, dotAttr}, Segment{after, last.Attr})
		}
		spans = append(spans, tabSpan{column, column + DisplayWidth(labels[i]), tabs[i]})
		column += DisplayWidth(labels[i])
	}
	if last < len(tabs)-1 {
		segments = append(segments, Segment{tabsMoreRight, Dim})
		end := column + DisplayWidth(tabsMoreRight)
		spans = append(spans, tabSpan{end - 1, end, tabs[last+1]})
	}
	return segments, spans
}

func agentStateDot(state string) (string, Attr) {
	switch state {
	case agents.StateBusy:
		return " ●", Pair(CurrentColor)
	case agents.StateWaiting:
		return " ●", Pair(WaitingColor) | Bold
	case agents.StateIdle:
		return " ●", Dim
	}
	return "", 0
}

const (
	tabsMoreLeft  = "◀"
	tabsMoreRight = "  ▶"
)

// reviewRows are the comments on the changes still on their way to the agent, under a Review
// heading, grouped by the file or commit they are on.
func reviewRows(requests []request, width int) []Row {
	type comment struct {
		text string
		request
	}
	var places []string
	byPlace := map[string][]comment{}
	for _, r := range requests {
		found := reviewPlacePattern.FindStringSubmatch(r.text)
		if found == nil {
			continue
		}
		if strings.HasSuffix(found[1], ":") {
			found[1], found[2] = strings.TrimSuffix(found[1], ":"), ":"+found[2]
		}
		place := strings.Replace(strings.TrimPrefix(found[1], "@"), "file ", "", 1)
		if _, seen := byPlace[place]; !seen {
			places = append(places, place)
		}
		byPlace[place] = append(byPlace[place], comment{strings.TrimSpace(found[2] + " " + found[3]), r})
	}
	if len(places) == 0 {
		return nil
	}
	rows := []Row{{}, {Text: "Review", Attr: Bold}}
	for _, place := range places {
		rows = append(rows, Row{Text: "  " + place})
		for _, c := range byPlace[place] {
			parts := Wrap(c.text, max(width-6, 10), "")
			if len(parts) == 0 {
				parts = []string{""}
			}
			for i, part := range parts {
				mark, note := c.mark, c.marginNote
				if i > 0 {
					mark, note = " ", ""
				}
				rows = append(rows, Row{Text: "    " + mark + " " + part, Attr: c.attr, MarginNote: note})
			}
		}
	}
	return rows
}

func readRequests(path string) []string {
	text, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	return requestsIn(splitLines(string(text)))
}

// render works out and draws the frame: the status read again, the rows, the boxes and the cursor.
func (m *Model) render() {
	defer m.profile.part("render")()
	endPart := m.profile.part("agents")
	m.agent.Read()
	// A Kimi the pane started has no session until its first prompt.
	if id := m.agent.SessionID(); id != "" && id != m.sessionID() {
		wasPending, startingInbox := m.sessionID() == agents.KimiPendingSessionID, m.line.Inbox
		m.openSession(state.StatusFile(id))
		if wasPending {
			prependInbox(startingInbox, m.line.Inbox)
		}
	} else if !fileExists(m.path) {
		// The session's folder may turn up elsewhere than the pane looked for it, as when the pane
		// started before the session did, from another directory.
		if dir := state.SessionDir(id); dir != "" && filepath.Join(dir, state.StatusFileName) != m.path {
			m.openSession(filepath.Join(dir, state.StatusFileName))
		}
	}
	if m.tab != "Claude" {
		m.keysHandedToClaude = false
	}
	if m.claude != nil {
		m.trustAsked = trustingChoice(screenRows(m.claude)) != ""
		if !m.trustAsked {
			m.trustError = ""
		}
		if m.trustAsked && m.trustRun == nil && m.trustError == "" && m.autoTrust == "home" && m.workingDirectory() == homeDir() {
			m.trustRun = &trustRun{}
		}
		m.stepTrustRun()
	}
	m.typeQueuedRequests()
	endPart()
	endPart = m.profile.part("transcript")
	m.title = m.sessionReader.Read()
	endPart()
	endPart = m.profile.part("status")
	height, width := m.height, UsableWidth(m.width)
	agentName := m.agent.AgentName()
	f := frame{screen: NewScreen(m.width, m.height), numbered: strings.Contains(m.line.Draft, "@")}
	// While the input line contains @, the status stops updating so the @N labels don't move.
	m.readStatus(f.numbered)
	f.plansUnderReview = plans.PlansUnderReview(m.path)
	planFiles := plans.SessionPlanFiles(m.path)
	f.planUnderReview = len(f.plansUnderReview) > 0
	// A plan the agent has just written for review is shown in place of the status.
	newPlan := ""
	for _, file := range f.plansUnderReview {
		if !slices.Contains(m.plansWereUnderReview, file) {
			newPlan = file
		}
	}
	if newPlan != "" {
		m.tab, m.selected, m.scrollToSelection, m.chosenPlan = "Plan", 0, true, newPlan
	}
	f.replies, f.dismissedQuestions = replies.Read(m.path), replies.DismissedQuestions(m.path)
	if !f.numbered {
		turnEnded := m.notifiedState == agents.StateBusy && m.agent.State() == agents.StateIdle
		messages := NotificationsToSend(m.notifiedStatus, m.status, newPlan != "" && m.notifiedStatus != nil, turnEnded, m.notifyLevel, agentName)
		for _, message := range append(messages, ReplyNotifications(m.notifiedReplies, f.replies, m.notifyLevel, agentName)...) {
			Notify(message, agentName)
			m.pendingBell = true
		}
		m.notifiedReplies = map[string]bool{}
		for _, reply := range f.replies {
			m.notifiedReplies[reply.Question] = true
		}
		if m.status != nil {
			m.notifiedStatus = m.status
		}
		if s := m.agent.State(); s != "" {
			m.notifiedState = s
		}
	}
	m.plansWereUnderReview = f.plansUnderReview
	endPart()
	endPart = m.profile.part("plan-files")
	handover.RecordAnswered(f.plansUnderReview, nil, m.now())
	plansRounds := map[string]rounds.Rounds{}
	for _, file := range f.plansUnderReview {
		plansRounds[file] = rounds.Read(file)
	}

	sessionChanges := m.changes.Snapshot()
	m.tickWidgets(&f, sessionChanges.FirstCwd)
	if sessionChanges.LatestCwd != "" {
		f.ideasDir = later.IdeasDir(state.Dir(), sessionChanges.LatestCwd)
	}
	f.offer = m.offerToMove(sessionChanges)
	if projectDir := filepath.Dir(m.sessionReader.TranscriptPath); f.ideasDir != "" && m.sessionReader.TranscriptPath != "" && projectDir != m.legacyDraftsMovedFor {
		later.MoveLegacyPlanDrafts(projectDir, f.ideasDir)
		m.legacyDraftsMovedFor = projectDir
	}
	// Until the transcript names the directory the session works in: its own project's list.
	if projectDir := state.ProjectDirOf(m.path); f.ideasDir == "" && projectDir != "" {
		f.ideasDir = filepath.Join(projectDir, later.Directory)
	}
	m.readPlanFiles(&f, planFiles)
	switch {
	case slices.Contains(f.plansUnderReview, f.shownPlanFile):
		f.planFile = f.shownPlanFile
	case f.planUnderReview:
		f.planFile = f.plansUnderReview[0]
	}
	f.planRounds = plansRounds[f.planFile]
	m.readShownPlanRounds(&f, planFiles)
	m.readArtifactFiles(&f)
	// The plan under review, or an artifact, holds still while a line is typed, which may be a comment
	// on it; Enter or emptying the line shows it as it is now.
	holding := m.line.Draft != "" && (m.planUnderReviewShown(&f) || f.artifactShown)
	switch {
	case m.tab != "Plan" && m.tab != "Artifacts":
		m.planText = nil
	case (f.numbered || holding) && m.planText != nil:
	case m.tab == "Artifacts":
		text := m.artifactText(&f)
		m.planText = &text
	default:
		text := m.readPlanText(&f)
		m.planText = &text
	}
	f.document = m.planText
	if f.roundsShown {
		var headings []string
		for _, round := range f.shownPlanRounds.Rounds {
			headings = append(headings, RoundHeading(round, f.planUnderReview && f.shownPlanFile == f.planFile, agentName))
		}
		text := strings.Join(headings, "\n")
		f.document = &text
	}
	endPart()
	endPart = m.profile.part("changes")
	// Read in the background, so a slow git never holds up a key; the first read starts with the pane.
	// Read again while the session's directory isn't known, which /stash needs, and while the Later tab follows it.
	if m.tab == "Changes" || m.tab == "Later" || !sessionChanges.HasRead || sessionChanges.FirstCwd == "" {
		m.changes.Refresh(m.path)
		sessionChanges = m.changes.Snapshot()
	}
	m.readChangesFiles(&f, sessionChanges)
	endPart()
	endPart = m.profile.part("document")
	if m.tab == "Changes" {
		document := m.changesDocument(&f, sessionChanges, width)
		f.document, f.changeLines = &document.Text, document.Lines
		if m.changesScope == changes.ScopeCommits && m.openedChange == nil {
			f.commitRows = m.graph.CommitRows
		}
	}
	if m.tab == "Replies" {
		text := NoRepliesText
		if len(f.replies) > 0 {
			text = replies.Document(f.replies)
		}
		f.document = &text
	}
	if m.tab == "Widgets" && m.openedWidget != "" {
		for _, w := range f.widgets {
			if w.Name == m.openedWidget {
				_, textWidth := readingColumn(width)
				text := widgetDocument(w, f.widgetStates[w.Name], textWidth)
				f.document = &text
			}
		}
	}
	f.widgetGrid = m.tab == "Widgets" && f.document == nil
	if m.tab == "Later" {
		text := IdeasDirUnknownText
		if m.editor != nil {
			text = strings.Join(m.editor.Lines, "\n")
		}
		f.document = &text
	}

	f.queued = readRequests(m.line.Inbox)
	// Requests delivered to the agent stay shown until it rewrites the status after them.
	deliveredFile := state.SessionFile(m.path, "delivered")
	if info, err := os.Stat(deliveredFile); err == nil && !m.statusMtime.IsZero() && info.ModTime().Before(m.statusMtime) {
		os.Remove(deliveredFile)
	}
	// A ✓ in the right margin says the agent has the request, like a read receipt.
	var requests []request
	// A comment on the plan is shown without the number the agent marks it answered by, and a pasted
	// text as its chip.
	pastesDir := besideInbox(m.line.Inbox, "pastes")
	requestAsShown := func(text string) string {
		_, comment, _ := rounds.ParsePlanComment(text)
		return CollapsePastes(comment, pastesDir)
	}
	for _, text := range readRequests(deliveredFile) {
		requests = append(requests, request{requestAsShown(text), "▷", Pair(QueuedColor) | Dim, "✓"})
	}
	for _, text := range f.queued {
		requests = append(requests, request{requestAsShown(text), "▶", Pair(QueuedColor), ""})
	}
	// The comments on the plan the pane hasn't handed over yet, as queued as those in the inbox.
	for _, round := range slices.Concat(f.planRounds.Waiting(), f.artifactRounds.Waiting()) {
		requests = append(requests, request{round.Comment, "▶", Pair(QueuedColor), ""})
	}
	if m.status != nil {
		f.openQuestions = m.status.Questions()
	}
	requestLinesByItem := map[string][]RequestLine{}
	pickedOptions := map[string]PickedOption{}
	itemsByReference := map[string]string{}
	if m.tab == "Changes" {
		itemsByReference = f.changeLines.ItemsByReference()
	}
	changeRequests, changeComments := 0, 0
	for _, r := range requests {
		if changeReferencePattern.MatchString(r.text) {
			// A comment on the changes is drawn under the line it names, and only with the changes.
			changeRequests++
			// A comment on several lines goes under the first.
			text := changes.CutRangeToFirstLine(r.text)
			if reference, ok := changes.ChangeReferenceOf(text, maps.Keys(itemsByReference)); ok {
				words := cmp.Or(strings.TrimSpace(text[len(reference):]), r.text)
				item := itemsByReference[reference]
				requestLinesByItem[item] = append(requestLinesByItem[item], RequestLine{r.mark + " " + words, r.attr, r.marginNote})
				changeComments++
			}
			continue
		}
		if question, option, ok := OptionPickedBy(r.text, f.openQuestions); ok {
			pickedOptions[question] = PickedOption{option, r.mark, r.attr, r.marginNote}
			continue
		}
		for item, words := range CommentByItem(r.text) {
			requestLinesByItem[item] = append(requestLinesByItem[item], RequestLine{r.mark + " " + words, r.attr, r.marginNote})
		}
	}
	// An @N of plan lines in the draft selects them, and the draft goes under the first.
	last := m.frame
	var mentioned []int
	if f.document != nil {
		mentioned = plans.MentionedLines(m.line.Draft, len(last.numberedItems)-len(last.plan.SelectableLines)+1, len(last.plan.SelectableLines))
	}
	if len(mentioned) > 0 {
		m.selected = mentioned[0]
	}
	selectedPlanLine := ""
	if m.selected >= 0 && m.selected < len(last.plan.SelectableLines) {
		selectedPlanLine = last.plan.SelectableLines[m.selected]
	}

	tab := m.tab
	m.fileListFocused = m.fileListFocused && tab == "Changes" && f.shownFile != nil && m.openedChange == nil
	f.planListAvailable = tab == "Plan" || tab == "Artifacts" && len(f.planListEntries) > 0
	// The file list beside the diff on a wide pane; on a narrow one it takes the place of the diff while it has the focus.
	if tab == "Changes" && m.changesScope != changes.ScopeCommits && m.openedChange == nil || f.planListAvailable {
		f.left = changes.ChangesListWidth(width, m.splitViewIn(tab))
	}
	indent, textWidth := 0, width-f.left-LabelGutterWidth-1
	if tab != "Changes" && !f.widgetGrid {
		indent, textWidth = readingColumn(width - f.left)
	}
	f.textLeft = f.left + indent + LabelGutterWidth
	f.fileListCoversBody = m.fileListFocused && f.left == 0
	m.planListFocused = m.planListFocused && f.planListAvailable
	// Without room beside the plan, the list of plans takes its place while it has the focus.
	f.planListCoversBody = m.planListFocused && f.left == 0
	f.selecting = m.selectingIn[tab] && !m.fileListFocused && !m.planListFocused && !f.editorShown
	// In the status view, an @N in the line being typed selects its item.
	if reference := referencePattern.FindStringSubmatch(m.line.Draft); f.selecting && f.document == nil && reference != nil {
		if n, _ := strconv.Atoi(reference[1]); n > 0 && n <= len(last.numberedItems) {
			m.selectedKey, m.selectionAnchor = last.numberedItems[n-1], nil
		}
	}
	var lines []Row
	if f.widgetGrid {
		lines, f.widgetBoxes = widgetGridRows(f.widgets, f.widgetStates, m.selectedWidget, textWidth, m.now())
		if len(f.widgets) == 0 {
			lines = []Row{{Text: NoWidgetsText, Attr: Dim}}
		}
	} else if f.document != nil {
		var goalAndQuestions status.Status
		if m.status != nil {
			goalAndQuestions.Goal, goalAndQuestions.WaitingOnYou = m.status.Goal, m.status.WaitingOnYou
		}
		// Only the status shows the goal and the questions, but they keep their numbers, so an @N names the same line in every tab.
		f.render = RenderStatus(goalAndQuestions, StatusRenderOptions{
			Width: textWidth + 1, Numbered: f.numbered, RequestLinesByItem: requestLinesByItem, PickedOptions: pickedOptions,
		})
		f.render.Selectable, f.render.SelectableByLine = nil, nil
		folded := m.foldedSections
		if f.planDraftShown || m.thoughtsShownFor != "" {
			folded = nil
		}
		if f.roundsShown {
			// The plan before a rewrite is folded until opened.
			folded = maps.Clone(m.foldedSections)
			for _, round := range f.shownPlanRounds.Rounds {
				if before := PlanBeforeRewriteHeading(round); !m.openedPlansBeforeRewrite[before] {
					folded[before] = true
				}
			}
		}
		var withoutUnderline map[string]bool
		if tab == "Replies" {
			// A dismissed reply is folded to its question, and its question loses the underline the others keep.
			folded = maps.Clone(m.foldedSections)
			withoutUnderline = map[string]bool{}
			for _, reply := range f.replies {
				if f.dismissedQuestions[reply.Question] && !m.unfoldedDismissedReplies[reply.Heading()] {
					folded[reply.Heading()] = true
				}
				withoutUnderline[reply.Heading()] = f.dismissedQuestions[reply.Question]
			}
		}
		f.tickedItems = nil
		if (tab == "Plan" || tab == "Artifacts") && folded != nil && !f.roundsShown && f.document != nil {
			// Ticked items start folded, so the open ones come into view.
			f.tickedItems = tickedItemsOf(*f.document)
			if len(f.tickedItems) > 0 {
				folded = maps.Clone(folded)
				for item := range f.tickedItems {
					if !m.openedTickedItems[item] {
						folded[item] = true
					}
				}
			}
		}
		var changeMarks *ChangeMarks
		f.planChanges = m.planChangesSinceReviewed(&f)
		if f.artifactShown {
			f.planChanges = m.artifactChanges(&f)
		}
		if f.planChanges != nil && !f.planChanges.IsRewrite() {
			changeMarks = changeMarksOf(*f.planChanges)
		}
		if first, last, ok := m.selectedRange(f.selecting); ok {
			for line := first; line <= last; line++ {
				mentioned = append(mentioned, line)
			}
		}
		renderPlan := func() RenderedPlan {
			selected := -1
			if f.selecting && !m.tabsFocused {
				selected = m.selected
			}
			if f.roundsShown {
				return RenderRounds(f.shownPlanRounds.Rounds, slices.Clone(f.render.NumberedItems), RoundsRenderOptions{
					Numbered: f.numbered, Selected: selected, UnderReview: f.planUnderReview && f.shownPlanFile == f.planFile,
					AgentName: agentName, FoldedSections: folded, Width: width - f.left - LabelGutterWidth,
				})
			}
			return RenderPlan(*f.document, slices.Clone(f.render.NumberedItems), PlanRenderOptions{
				Numbered: f.numbered, RequestLinesByItem: requestLinesByItem, Selected: selected, Mentioned: mentioned, FoldedSections: folded,
				PlainSubheadings: tab == "Changes" && m.openedChange == nil, IsDiff: tab == "Changes", Width: width - f.left - LabelGutterWidth,
				ChangeMarks: changeMarks, FoldedChanges: m.foldedChanges, HeadingsWithoutUnderline: withoutUnderline,
			})
		}
		f.plan = renderPlan()
		if m.pendingHunkIndex != nil && tab == "Changes" {
			var hunks []int
			for i, item := range f.plan.SelectableLines {
				if strings.HasPrefix(item, "### ") {
					hunks = append(hunks, i)
				}
			}
			m.pendingSelectedLine = ""
			if len(hunks) > 0 {
				index := min(*m.pendingHunkIndex, len(hunks)-1)
				if index < 0 {
					index = max(len(hunks)+index, 0)
				}
				m.pendingSelectedLine = f.plan.SelectableLines[hunks[index]]
			}
			m.pendingHunkIndex = nil
		}
		if m.pendingSelectedLine != "" && slices.Contains(f.plan.SelectableLines, m.pendingSelectedLine) {
			m.selected, m.pendingSelectedLine, selectedPlanLine, m.scrollToSelection = indexOf(f.plan.SelectableLines, m.pendingSelectedLine), "", "", true
			f.selecting, m.selectingIn[tab] = true, true
			f.plan = renderPlan()
		}
		if f.selecting && selectedPlanLine != "" && len(f.plan.SelectableLines) > 0 && f.plan.SelectableLines[max(f.plan.Selected, 0)] != selectedPlanLine {
			// The agent rewrote the plan: the selection, and the comment being typed under it, stay on their line.
			if movedTo, ok := plans.LineMovedTo(selectedPlanLine, m.selected, f.plan.SelectableLines); ok {
				m.selected, m.scrollToSelection = movedTo, true
				f.plan = renderPlan()
			}
		}
		if f.selecting && !m.tabsFocused {
			m.selected = f.plan.Selected
		} else {
			m.selected = min(m.selected, max(len(f.plan.SelectableLines)-1, 0))
		}
		if tab == "Plan" && f.planExists && len(f.plan.SelectableLineRows) > 0 && strings.HasPrefix(f.plan.SelectableLines[0], "# ") {
			title := &f.plan.Rows[f.plan.SelectableLineRows[0]]
			title.Text = m.planTitleState(&f) + " · " + title.Text
		}
		lines = f.plan.Rows
		f.numberedItems = f.plan.NumberedItems
	} else if m.status != nil {
		for step, name := range f.widgetByStep {
			if slices.ContainsFunc(f.widgets, func(w widgets.Widget) bool { return w.Name == name }) {
				requestLinesByItem[step] = append(requestLinesByItem[step], widgetStepRequestLine(f.widgetStates[name]))
			}
		}
		options := StatusRenderOptions{
			Width: textWidth + 1, Numbered: f.numbered, RequestLinesByItem: requestLinesByItem, OpenedFolds: m.openedFolds, StepFoldOverrides: m.stepFoldOverrides,
			Durations: m.stepTimes.Durations(*m.status, m.now()), PickedOptions: pickedOptions, Now: m.now(),
		}
		if f.selecting && !m.tabsFocused {
			options.Selected, options.RangeAnchor = m.selectedKey, m.statusRangeAnchorKey(f.selecting)
		}
		f.render = RenderStatus(*m.status, options)
		if selectable := f.render.Selectable; f.selecting && len(selectable) > 0 && !slices.Contains(selectable, m.selectedKey) {
			// An item gone from the status gives way to the step whose fold hid it, to its question if it
			// was an option, or to the current step.
			question, _, _ := strings.Cut(m.selectedKey, " › ")
			current := ""
			if steps := m.status.CurrentSteps(); len(steps) > 0 {
				current = steps[0].Text
			}
			switch {
			case f.render.FoldedStepByHiddenKey[m.selectedKey] != "":
				m.selectedKey = f.render.FoldedStepByHiddenKey[m.selectedKey]
			case slices.Contains(selectable, question):
				m.selectedKey = question
			case current != "" && slices.Contains(selectable, current):
				m.selectedKey = current
			default:
				m.selectedKey = selectable[0]
			}
			options.Selected = m.selectedKey
			f.render = RenderStatus(*m.status, options)
		}
		lines = f.render.Rows
		f.numberedItems = f.render.NumberedItems
	}
	endPart()
	endPart = m.profile.part("wrap")
	body := Wrapped(lines, textWidth+1, &f.sources)
	endPart()
	endPart = m.profile.part("layout")
	f.editorWidth = max(textWidth, 8)
	var layout EditorLayout
	f.typingInDraft = m.editor != nil && m.editor.HasFocus && !m.planListFocused && !m.tabsFocused
	if m.editor != nil {
		layout = m.editor.Layout(f.editorWidth, "✎ Draft · ")
		body, f.sources = layout.Rows, slices.Clone(layout.LineOfRow)
		if len(m.editor.Lines) == 1 && m.editor.Lines[0] == "" {
			hint := Wrapped([]Row{{Text: "  " + strings.ReplaceAll(m.editor.EmptyHint, "{agent}", agentName), Attr: Dim}}, f.editorWidth+1, nil)
			body = append(append(body, Row{}), hint...)
			f.sources = append(f.sources, slices.Repeat([]int{-1}, len(hint)+1)...)
		}
	}
	if m.reviewInStatus && f.document == nil {
		extra := reviewRows(requests, textWidth+1)
		body = append(body, extra...)
		f.sources = append(f.sources, slices.Repeat([]int{-1}, len(extra))...)
	}
	// The comment being typed goes under the selected line, in place of the placeholder left there.
	draftAt := slices.IndexFunc(body, func(row Row) bool { return row.Label == CommentDraftLabel })
	// A command is no comment on a line, so it is typed in the input line at the bottom.
	typingInline := draftAt >= 0 && !strings.HasPrefix(m.line.Draft, "/")
	// A folded run's line takes no comment, so with it selected the input line shows only once something is typed.
	inputLineHidden := f.selecting && !m.tabsFocused && f.document == nil && m.line.Draft == "" &&
		strings.HasPrefix(m.selectedKey, status.FoldSelectionKey(""))
	var commentRows []Row
	var commentBox InputBox
	commentBoxLeft, commentBoxWidth := 0, 0
	cursorRow, cursorX := -1, 0
	if draftAt >= 0 {
		draftIndent := len(body[draftAt].MarginNote)
		commentBoxWidth = max(textWidth-draftIndent, 8)
		commentBox = m.inputBox(&f, true)
		commentBoxLeft = f.textLeft + draftIndent
		if typingInline {
			m.line.RowWidth = commentBox.TextWidth(commentBoxWidth)
		}
		var boxY, boxX int
		if m.line.Draft != "" && typingInline {
			var boxRows []BoxRow
			boxRows, boxY, boxX = InputBoxRows(commentBox, m.line.Draft, m.line.Cursor, commentBoxWidth, max(height/3, 3))
			for i, row := range boxRows {
				attr := Pair(QueuedColor)
				if i == 0 || i == len(boxRows)-1 {
					attr = commentBox.BorderAttr()
				}
				commentRows = append(commentRows, Row{Text: strings.Repeat(" ", draftIndent) + row.Text, Attr: attr})
			}
		}
		body = slices.Concat(body[:draftAt], commentRows, body[draftAt+1:])
		f.sources = slices.Concat(f.sources[:draftAt], slices.Repeat(f.sources[draftAt:draftAt+1], len(commentRows)), f.sources[draftAt+1:])
		cursorRow, cursorX = draftAt-1, commentBoxLeft-2
		if len(commentRows) > 0 {
			cursorRow, cursorX = draftAt+boxY, commentBoxLeft+boxX
		}
	}
	m.line.ShortQuotes = map[string]string{}
	if f.document != nil && tab != "Changes" {
		for _, item := range f.plan.SelectableLines {
			if quote := plans.ShortQuote(item); quote != item {
				m.line.ShortQuotes[item] = quote
			}
		}
	}

	// A comment on the plan shows only with the plan, and any other request only with the status;
	// a request naming no item shown goes under the text, above the input line.
	shownItems := map[string]bool{}
	for _, item := range f.numberedItems {
		shownItems[status.ItemText(item)] = true
	}
	// A comment on a long plan line names it by its short quote.
	for _, quote := range m.line.ShortQuotes {
		shownItems[quote] = true
	}
	planSource := ""
	if f.document != nil {
		planSource = *f.document
	} else if text, err := os.ReadFile(f.shownTextFile); err == nil {
		planSource = string(text)
	}
	planLines := map[string]bool{}
	for _, line := range plans.Lines(planSource, tab != "Changes") {
		text := strings.TrimSpace(line.Text)
		planLines[text], planLines[plans.ShortQuote(text)] = true, true
	}
	var unplaced []request
	for _, r := range requests {
		isChange := changeReferencePattern.MatchString(r.text)
		if tab == "Changes" {
			if _, placed := changes.ChangeReferenceOf(changes.CutRangeToFirstLine(r.text), maps.Keys(itemsByReference)); isChange && !placed {
				unplaced = append(unplaced, request{WithoutExpansions(r.text, shownItems), r.mark, r.attr, r.marginNote})
			}
			continue
		}
		if isChange {
			continue
		}
		namesShown, namesPlanLine := false, false
		for item := range CommentByItem(r.text) {
			namesShown = namesShown || shownItems[item]
			namesPlanLine = namesPlanLine || planLines[item]
		}
		if !namesShown && namesPlanLine == (f.document != nil) {
			unplaced = append(unplaced, request{WithoutExpansions(r.text, shownItems), r.mark, r.attr, r.marginNote})
		}
	}
	rowWidth := width - 3
	var bottom []BottomRow
	for _, r := range unplaced {
		runes := []rune(r.text)
		for _, span := range DraftRows(runes, rowWidth) {
			mark, note := r.mark, r.marginNote
			if span[0] > 0 {
				mark, note = " ", ""
			}
			bottom = append(bottom, BottomRow{mark + " " + string(runes[span[0]:span[1]]), r.attr, note})
		}
	}
	if len(bottom) > 0 {
		bottom = slices.Insert(bottom, 0, BottomRow{strings.Repeat("┄", width-1), Dim, ""})
	}
	// The box the draft is typed in, unless it is typed under a line or in a draft of a plan.
	var box InputBox
	var boxRows []BoxRow
	boxCursorY, boxCursorX := 0, 0
	if !typingInline && !f.typingInDraft && !inputLineHidden {
		box = m.inputBox(&f, false)
		m.line.RowWidth = box.TextWidth(width - 1)
		boxRows, boxCursorY, boxCursorX = InputBoxRows(box, m.line.Draft, m.line.Cursor, width-1, max(height/3, 3))
		for i, row := range boxRows {
			attr := row.Attr
			if i == 0 || i == len(boxRows)-1 {
				attr = box.BorderAttr()
			}
			bottom = append(bottom, BottomRow{row.Text, attr, ""})
		}
	} else {
		bottom = append(bottom, BottomRow{strings.Repeat("─", width-1), Dim, ""})
	}
	// The newest reply not dismissed takes rows from the bottom of the status, at most half of them:
	// the tabs, their rule and the footer take three.
	var replyCard []BoxRow
	if notDismissed := replies.NotDismissedNewestFirst(f.replies, f.dismissedQuestions); tab == "Status" && f.document == nil && len(notDismissed) > 0 {
		if cardHeight := (height - len(bottom) - 3) / 2; cardHeight >= 4 {
			replyCard = ReplyCardRows(notDismissed, width-1, cardHeight)
			bottom = slices.Insert(bottom, 0, slices.Repeat([]BottomRow{{}}, len(replyCard))...)
		}
	}
	f.replyCardShown = len(replyCard) > 0

	// A turn that ended with no tool call to stop after is paused all the same.
	if m.agent.State() == agents.StateIdle && fileExists(m.pauseFile()) {
		os.Rename(m.pauseFile(), state.SessionFile(m.path, "paused"))
	}
	pauseState := m.pauseState()
	resumeWait, waitingOnLimit := m.queueResumeWhenDue(agentName)
	waitingIn := map[string]int{"Status": len(f.openQuestions), "Replies": len(replies.NotDismissedNewestFirst(f.replies, f.dismissedQuestions)), "Changes": changeRequests}
	if m.claudeWaiting() {
		waitingIn["Claude"] = 1
	}
	for _, file := range f.plansUnderReview {
		// The plan may have been decided since it was found, so read it only if it is still there.
		if text, err := os.ReadFile(file); err == nil {
			waitingIn["Plan"] += plans.OpenQuestionCount(string(text))
		}
	}
	tabs, spans := tabBar(shownTabs(tab, &f, m.claude != nil), tab, waitingIn, m.tabsFocused, width, m.agent.AgentName(), m.agent.State())
	f.tabSpans = spans
	// The tabs, then the pause's line and the plan's or the changes', under one rule.
	var headerLineRows []HeaderRow
	switch {
	case tab == "Changes":
		headerLineRows = m.changesHeaderLine(&f, sessionChanges, changeComments)
	case tab == "Replies":
	case f.document != nil:
		headerLineRows = m.planHeaderLine(&f, *f.document, requests)
	}
	// What the tab shown says goes beside the tabs, or under them when the two don't fit on one line.
	// The divider closes the tabs even with nothing beside them.
	tabs = append(tabs, Segment{tabDivider, Dim})
	if len(headerLineRows) == 1 {
		viewLine := Segment{strings.TrimSpace(headerLineRows[0][0].Text), headerLineRows[0][0].Attr}
		used := DisplayWidth(viewLine.Text)
		for _, segment := range tabs {
			used += DisplayWidth(segment.Text)
		}
		if used <= width-1 {
			tabs, headerLineRows = append(tabs, viewLine), nil
		}
	}
	headerRows := append([]HeaderRow{tabs}, headerLineRows...)
	pauseRows := PauseRows(pauseState, width-1)
	if len(pauseRows) == 0 && waitingOnLimit {
		pauseRows = ResumeRows(resumeWait, m.now(), width-1)
	}
	headerRows = append(headerRows, pauseRows[:min(len(pauseRows), 1)]...)
	if f.offer != nil {
		for _, row := range Wrap(f.offer.text, width-1-LabelGutterWidth, "") {
			headerRows = append(headerRows, HeaderRow{{strings.Repeat(" ", LabelGutterWidth) + row, Pair(WaitingColor) | Bold}})
		}
	}
	if notice := m.claudeNotice(); notice != "" {
		headerRows = append(headerRows, HeaderRow{{notice, Pair(WaitingColor) | Bold}})
	}
	headerRows = append(headerRows, HeaderRow{{strings.Repeat("─", width-1), Dim}})
	f.headerRows = len(headerRows)
	f.bodyBottom = height - len(bottom)
	f.bodyHeight = height - len(bottom) - 1 - len(headerRows)
	m.scroll = max(0, min(m.scroll, ScrollLimit(body, f.bodyHeight)))
	if draftAt >= 0 && m.scrollToSelection {
		m.scroll = ScrollToShow(body, draftAt-1, draftAt-1+len(commentRows), m.scroll, f.bodyHeight)
		if m.centredScrolling {
			m.scroll = max(ScrollToCentre(body, draftAt-1, m.scroll, f.bodyHeight), ScrollToShow(body, draftAt-1, draftAt-1+len(commentRows), 0, f.bodyHeight))
		}
	}
	if at := slices.IndexFunc(f.widgetBoxes, func(b widgetBox) bool { return b.name == m.selectedWidget }); f.widgetGrid && at >= 0 && m.scrollToSelection {
		box := f.widgetBoxes[at]
		m.scroll = ScrollToShow(body, box.top, box.top+box.height-1, m.scroll, f.bodyHeight)
	}
	if m.selectionToTop && draftAt >= 0 {
		m.scroll, m.selectionToTop = max(0, min(draftAt-1, ScrollLimit(body, f.bodyHeight))), false
	}
	var caret editorCaret
	if m.editor != nil && f.typingInDraft {
		caret = editorCaret{m.editor.File, m.editor.CaretLine, m.editor.CaretColumn}
		if caret != m.followedCaret {
			m.scroll = ScrollToShow(body, layout.CaretRow, layout.CaretRow, m.scroll, f.bodyHeight)
		}
	}
	m.followedCaret = caret
	m.scrollToSelection = false

	footer, statusAge := "", ""
	if f.document == nil {
		footer = "waiting for " + m.path
		if m.sessionID() == agents.KimiPendingSessionID {
			footer = "waiting for Kimi's first prompt, in the Kimi tab, to open its session"
		}
		if m.trustAsked {
			footer = trustWords(agentName)
		}
		if !m.statusMtime.IsZero() {
			footer, statusAge = "", FormatAge(m.now().Sub(m.statusMtime).Seconds())+" ago"
		}
	}
	// With no tab of its own to put its dot on, the agent's state stays in words.
	if words, ok := agents.StateWords[m.agent.State()]; ok && m.claude == nil {
		footer += " · " + agentName + " is " + words
	}
	if len(f.queued) > 0 {
		footer += fmt.Sprintf(" · %d not yet seen by %s", len(f.queued), agentName)
	}
	f.context = CommandContext{
		PlanUnderReview: f.planUnderReview && f.shownPlanFile == f.planFile, PlanShown: tab == "Plan", Selecting: f.selecting,
		CentredScrolling: m.centredScrolling, ChangesShown: tab == "Changes", Queued: len(f.queued) > 0, PlanDraftShown: f.planDraftShown,
		HasRounds:               tab == "Plan" && len(f.shownPlanRounds.Rounds) > 0 && m.thoughtsShownFor == "",
		PlanChangesToReview:     tab == "Plan" && f.planChanges != nil && len(f.planChanges.Changes) > 0,
		ArtifactChangesToReview: tab == "Artifacts" && m.artifactChangesToReview(&f),
		ArtifactsShown:          tab == "Artifacts", HasArtifacts: f.hasArtifacts(), ArchivablePicked: tab == "Artifacts" && (fileExists(m.currentPlanEntry()) || strings.HasPrefix(m.currentPlanEntry(), gdocEntryPrefix)) || tab == "Plan" && plans.CanArchive(m.path, m.currentPlanEntry()),
		HasThoughts: f.hasThoughts, LaterShown: tab == "Later", IdeaAtCaret: f.caretIdeaFile != "", RepliesShown: tab == "Replies",
		HasReplies: len(f.replies) > 0, NotDismissedReplyCount: waitingIn["Replies"],
		PauseState: pauseState, WaitingToAutoResume: waitingOnLimit && !resumeWait.Off, NotifyLevel: m.notifyLevel, UsageView: m.usageView, UsagePlace: m.usagePlace, ProjectPlace: m.projectPlace, AutoTrust: m.autoTrust, AgentName: agentName, Offer: f.offer != nil,
		HasStartedAgent: m.claude != nil, ClaudeShown: tab == "Claude", TrustAsked: m.trustAsked, CanSwitchAgent: m.claude != nil && m.StartAgent != nil, FileShown: f.shownFile != nil, HiddenRepoCount: f.hiddenRepoCount,
		FoldableDocumentShown: f.document != nil && m.tab != "Later" && !f.planDraftShown, TickedItemsShown: len(f.tickedItems) > 0, WidgetGridShown: f.widgetGrid && len(f.widgetBoxes) > 0, ChangesScope: string(m.changesScope), GdocShown: tab == "Artifacts" && f.artifactShown && gdoc.IsDoc(f.shownPlanFile),
		SyncSetUp: statesync.IsRepo(state.Dir()),
	}
	if m.revisionPicker != nil {
		f.commands = m.revisionPicker.matching(m.line.Draft)
	} else {
		var next string
		f.commands, f.argumentsCommand, f.argumentTyped, next = m.commandMenu(f.context)
		if f.argumentsCommand != "" && (f.argumentsCommand != m.frame.argumentsCommand || f.argumentTyped != m.frame.argumentTyped) {
			// Typing chooses afresh: an exact match, else the one the command goes on to without one, so Enter does what it did before the menu.
			m.commandChoice = 0
			if index := slices.IndexFunc(f.commands, func(entry Command) bool { return entry.Name == next }); f.argumentTyped == "" && index >= 0 {
				m.commandChoice = index
			}
		}
	}
	m.commandChoice = min(m.commandChoice, max(len(f.commands)-1, 0))
	if !m.answerBoxHidden {
		m.answerBox = AnswerBoxAtCursor(m.line, f.numberedItems, f.openQuestions, m.answerBox)
	}
	switch {
	case m.footerNote != "" && m.now().Before(m.footerNoteUntil):
		footer = m.footerNote
	case len(f.commands) > 0:
		footer = "↑↓ choose · Tab completes · Enter runs"
	case m.answerBox != nil:
		footer = "Enter sends · Esc hides"
		if len(m.answerBox.Options) > 0 {
			footer = "↑↓ choose an answer · " + footer
		}
	case f.numbered && !m.statusMtime.IsZero():
		footer += " · not updating while the input has @"
	case f.document != nil || m.status != nil:
		keys := strings.Join(append(m.footerKeys(&f), "/ more"), " · ")
		var before, after []string
		note := func(words string, failed bool) {
			if failed {
				before = append(before, words)
			} else if words != "" {
				after = append(after, words)
			}
		}
		if tab == "Later" {
			note(m.lastSyncWords())
		}
		note(m.updateWords())
		footer += " · " + strings.Join(slices.Concat(before, []string{keys}, after), " · ")
	}
	bottom = append(bottom, BottomRow{"  " + strings.TrimPrefix(footer, " · "), Dim, ""})

	screen := f.screen
	var pieces []LinkPiece
	drawnBody := body
	if f.fileListCoversBody {
		m.scroll = 0
	}
	if f.fileListCoversBody || f.planListCoversBody || tab == "Claude" {
		drawnBody = nil
	}
	options := DrawOptions{ColourCounts: tab == "Changes", ListWidth: f.left, LinkPieces: &pieces, KeepToReadingColumn: tab != "Changes" && !f.widgetGrid}
	if tab == "Changes" && m.changesScope == changes.ScopeCommits && m.openedChange == nil {
		options.UniquePrefixLengths = m.graph.UniquePrefixLengths
	}
	endPart()
	endPart = m.profile.part("draw")
	f.shown = Draw(screen, drawnBody, bottom, m.scroll, headerRows, options)
	endPart()
	tabsWidth, footerWidth := 0, DisplayWidth(bottom[len(bottom)-1].Text)
	for _, segment := range tabs {
		tabsWidth += DisplayWidth(segment.Text)
	}
	// Where the project ends on each line: the right edge, or two columns before the rate limits.
	tabsRight, footerRight := width-1, width-1
	if rateLimits := m.rateLimitSegments(); len(rateLimits) > 0 {
		if m.usagePlace == "top" || m.usagePlace == "both" {
			if x := drawRateLimits(screen, 0, tabsWidth, width, rateLimits); x < width-1 {
				tabsRight = x - 2
			}
		}
		if m.usagePlace == "footer" || m.usagePlace == "both" {
			if x := drawRateLimits(screen, height-1, footerWidth, width, rateLimits); x < width-1 {
				footerRight = x - 2
			}
		}
	}
	projectOnTabsLine := m.projectOnTabsLine(tab)
	// The age gives way to the project when both don't fit.
	if project := m.projectLabel(); statusAge != "" && (!projectOnTabsLine || project == "" ||
		tabsWidth+2+DisplayWidth(project)+2+DisplayWidth(statusAge) <= tabsRight) {
		if x := tabsRight - DisplayWidth(statusAge); x >= tabsWidth+2 {
			screen.AddStr(0, x, statusAge, Dim)
			tabsRight = x - 2
		}
	}
	if projectOnTabsLine {
		drawProject(screen, 0, tabsWidth, tabsRight, m.projectLabel())
	} else if m.projectPlace == "footer" {
		drawProject(screen, height-1, footerWidth, footerRight, m.projectLabel())
	}
	// The sides of the boxes take the border's look, not their text's.
	if box.hasSides(width - 1) {
		for i := 1; i < len(boxRows)-1; i++ {
			drawInputBoxSides(screen, height-1-len(boxRows)+i, 0, width-1, box.BorderAttr())
		}
	}
	if len(commentRows) > 0 && commentBox.hasSides(commentBoxWidth) {
		for i := 1; i < len(commentRows)-1; i++ {
			if y := slices.IndexFunc(f.shown, func(row ShownRow) bool { return row.Index == draftAt+i }); y >= 0 {
				drawInputBoxSides(screen, len(headerRows)+y, commentBoxLeft, commentBoxWidth, commentBox.BorderAttr())
			}
		}
	}
	if tab == "Claude" {
		endPart = m.profile.part("claude")
		m.drawClaude(&f, len(headerRows), height-len(bottom)-len(headerRows))
		endPart()
	} else if m.claude != nil && !m.claudeSized {
		// Claude draws its first screen near the size the tab will give it, not at the 80 by 24 it starts with.
		m.claude.Resize(m.claudeSize(height - len(bottom) - len(headerRows)))
	}
	f.body = body
	listHidden := f.left == 0 && !f.fileListCoversBody && !f.planListCoversBody
	f.listArrowShown = (tab == "Changes" && f.shownFile != nil && m.openedChange == nil || f.planListAvailable) && listHidden
	if f.listArrowShown {
		// The file list, or the list of plans, is out of sight: an arrow in the corner says ← brings it.
		screen.AddStr(len(headerRows), 0, "◀", Dim)
	}
	if f.left > 0 || f.fileListCoversBody || f.planListCoversBody {
		listWidth := width - 1
		if f.left > 0 {
			listWidth = f.left - 1
		}
		listHeight := height - len(bottom) - len(headerRows)
		if f.planListAvailable {
			m.drawPlanList(&f, len(headerRows), listWidth, listHeight)
		} else {
			m.drawFileList(&f, len(headerRows), listWidth, listHeight)
		}
		if f.left > 0 {
			for y := len(headerRows); y < len(headerRows)+listHeight; y++ {
				screen.AddStr(y, f.left-1, "│", Dim)
			}
		}
	}
	if len(replyCard) > 0 {
		DrawBox(screen, replyCard, height-len(bottom)+len(replyCard))
	}
	if m.answerBox != nil {
		DrawBox(screen, m.answerBox.Rows(width-1), height-len(bottom))
	}
	if m.settingsView != nil {
		DrawBox(screen, m.settingsRows(width-1, height-len(bottom)-len(headerRows)), height-len(bottom))
	}
	if m.textBox != nil {
		DrawBox(screen, m.textBox.Rows(width-1), height-len(bottom))
	}
	if m.sessionPicker != nil {
		DrawBox(screen, m.sessionPicker.Rows(width-1, height-len(bottom)-len(headerRows), m.now()), height-len(bottom))
	}
	if len(f.commands) > 0 {
		// On a short pane the menu shows as many commands as fit, scrolled to the one chosen.
		menuHeight := min(len(f.commands), max(height-len(bottom)-len(headerRows), 1))
		menuScroll := min(max(m.commandChoice-menuHeight+1, 0), len(f.commands)-menuHeight)
		top := max(height-len(bottom)-menuHeight, 0)
		for i, row := range CommandRows(f.commands, m.commandChoice, width-1)[menuScroll : menuScroll+menuHeight] {
			screen.AddStr(top+i, 0, row.Text, row.Attr)
		}
	}
	// The selected line shows where a comment goes; the cursor shows only once one is typed.
	f.cursorShown = !(typingInline && len(commentRows) == 0 || inputLineHidden || m.editor != nil && m.editor.HasFocus && !f.typingInDraft)
	switch {
	case m.editor != nil && f.typingInDraft:
		// The caret's line, styled run by run over the row Draw wrote, and the caret on it.
		textLeft := f.textLeft
		caretY := -1
		for y, row := range f.shown {
			for _, run := range layout.CaretLineRuns[row.Index] {
				if textLeft+run.Column < width-1 {
					screen.AddNStr(len(headerRows)+y, textLeft+run.Column, run.Text, width-1-textLeft-run.Column, run.Attr)
				}
			}
			if row.Index == layout.CaretRow {
				caretY = len(headerRows) + y
			}
		}
		if caretY < 0 {
			f.cursorShown = false
		} else {
			screen.Move(caretY, min(textLeft+layout.CaretColumn, width-1))
		}
	case !typingInline:
		screen.Move(height-1-len(boxRows)+boxCursorY, boxCursorX)
	default:
		y := slices.IndexFunc(f.shown, func(row ShownRow) bool { return row.Index == cursorRow })
		if y < 0 {
			f.cursorShown = false
		} else {
			screen.Move(len(headerRows)+y, cursorX)
		}
	}
	if m.keysGoToClaude() {
		x, y, hidden := m.claude.Cursor()
		f.cursorShown = !hidden
		screen.Move(len(headerRows)+1+y, 1+x)
	}
	f.links = showLinks(screen, pieces, height-len(bottom))
	m.frame = f
}

// wrappedURLParts follows a URL onto the rows below while it runs to the right edge of the screen or of
// the box it is in, and the next row goes on with it at the box's left, as another program's
// wrapping, or a table cell's, leaves it; each row's part links to the whole URL.
func wrappedURLParts(screen *Screen, rows int, link shownLink) []shownLink {
	isBorder := func(y, x int) bool { return slices.Contains([]string{"│", "┃", "║"}, screen.ContentAt(y, x)) }
	left := link.x - 1
	for left >= 0 && !isBorder(link.y, left) {
		left--
	}
	parts := []shownLink{link}
	for y := link.y; y+1 < rows && (link.x+link.n == screen.Width || isBorder(y, link.x+link.n)) && (left < 0 || isBorder(y+1, left)); y++ {
		x := left + 1
		for screen.ContentAt(y+1, x) == " " {
			x++
		}
		var more strings.Builder
		end := x
		for content := screen.ContentAt(y+1, end); content != "" && !isBorder(y+1, end) && !strings.ContainsAny(content, " <>\"'`") && content[0] >= ' ' && content[0] != 0x7f; content = screen.ContentAt(y+1, end) {
			more.WriteString(content)
			end++
		}
		found := URLsIn(link.url + more.String())
		urlRunes := utf8.RuneCountInString(link.url)
		if len(found) == 0 || found[0].Start != 0 || found[0].End <= urlRunes {
			break
		}
		link = shownLink{y + 1, x, DisplayWidth(string([]rune(more.String())[:found[0].End-urlRunes])), found[0].URL}
		parts = append(parts, link)
	}
	for i := range parts {
		parts[i].url = link.url
	}
	return parts
}

// lastSyncWords say when the state dir last synced with the other machines, or that the last sync
// failed and why; "" where it never synced.
func (m *Model) lastSyncWords() (words string, failed bool) {
	info, err := os.Stat(statesync.LastSyncFile(state.Dir()))
	if err != nil {
		return "", false
	}
	if !info.ModTime().Equal(m.lastSyncMtime) {
		m.lastSync, m.lastSyncMtime = statesync.ReadLastSync(state.Dir()), info.ModTime()
	}
	last := m.lastSync
	if last.Error != "" && last.FailedAt.After(last.SyncedAt) {
		reason, _, _ := strings.Cut(last.Error, "\n")
		return "sync failed " + FormatAge(m.now().Sub(last.FailedAt).Seconds()) + " ago: " + reason, true
	}
	if last.SyncedAt.IsZero() {
		return "", false
	}
	return "synced " + FormatAge(m.now().Sub(last.SyncedAt).Seconds()) + " ago", false
}

// footerKeys are the keys the footer offers: at most four, those that do something here and now; / lists the rest.
func (m *Model) footerKeys(f *frame) []string {
	var keys []string
	switch {
	case m.tabsFocused:
		keys = []string{"←→ tab", "↓ back to the tab"}
	case m.fileListFocused:
		keys = []string{"↑↓ file or folder", "←→ fold", "Ctrl+Y reviewed", "Ctrl+B hide list"}
		// Only four fit: hiding a repo matters when the list holds several.
		if slices.ContainsFunc(f.filesInScope, func(file *changes.ScopedFile) bool { return file.Root != f.filesInScope[0].Root }) {
			keys[3] = "Ctrl+X hide repo"
		}
	case m.planListFocused && m.tab == "Artifacts" && strings.HasPrefix(m.currentPlanEntry(), gdocEntryPrefix):
		keys = []string{"↑↓ artifact", "→← tabs", "Enter first tab", "Ctrl+B hide list"}
	case m.planListFocused && len(m.listSelection()) > 0:
		action := "archive "
		if !slices.ContainsFunc(m.listSelection(), func(entry string) bool { return fileExists(entry) && !plans.IsArchived(entry) }) {
			action = "bring back "
		}
		keys = []string{"Shift+↑↓ select", "Ctrl+X " + action + strconv.Itoa(len(m.listSelection())), "Esc drop selection"}
	case m.planListFocused && m.tab == "Artifacts" && m.currentPlanEntry() == archivedArtifactsEntry:
		keys = []string{"↑↓ artifact", "→ archived ones", "← fold them", "Ctrl+B hide list"}
	case m.planListFocused && m.tab == "Plan" && m.currentPlanEntry() == archivedPlansEntry:
		keys = []string{"↑↓ plan", "→ archived ones", "← fold them", "Ctrl+B hide list"}
	case m.planListFocused && m.tab == "Artifacts":
		archive := "Ctrl+X archive"
		if artifacts.IsArchived(m.currentPlanEntry()) {
			archive = "Ctrl+X bring back"
		}
		keys = []string{"↑↓ artifact", "Enter open", archive, "Ctrl+B hide list"}
	case m.planListFocused && plans.CanArchive(m.path, m.currentPlanEntry()):
		archive := "Ctrl+X archive"
		if plans.IsArchived(m.currentPlanEntry()) {
			archive = "Ctrl+X bring back"
		}
		keys = []string{"↑↓ plan", "→ open plan", archive, "Ctrl+B hide list"}
	case m.planListFocused:
		keys = []string{"↑↓ plan", "→ open plan", "Ctrl+B hide list"}
	case m.tab == "Artifacts" && f.artifactShown && m.artifactVersionsBack > 0:
		keys = []string{"↑↓ pick", "Ctrl+D older version", m.focusListKey(f) + " artifacts"}
	case m.tab == "Artifacts" && f.artifactShown && f.selecting:
		keys = []string{"↑↓ pick", "type to comment", "Ctrl+D versions", m.focusListKey(f) + " artifacts"}
		if m.canToggleSelectedBox() {
			keys[1] = "Space tick"
		}
		switch {
		case m.artifactChangesToReview(f) && m.selectedPlanChange() != nil:
			keys[2] = "Ctrl+Y hunk reviewed"
		case m.artifactChangesToReview(f):
			keys[2] = "Alt+Y reviewed"
		}
	case f.widgetGrid && len(f.widgetBoxes) > 0:
		keys = []string{"←→↑↓ widget", "Shift+arrows size", "Enter opens", "type to comment"}
	case m.tab == "Widgets" && m.openedWidget != "":
		keys = []string{"↑↓ pick", "type to comment", "Esc back"}
	case m.tab == "Changes" && m.openedChange != nil:
		keys = []string{"↑↓ pick", "type to comment", "Ctrl+Y reviewed", "Esc back"}
	case m.tab == "Changes" && m.changesScope == changes.ScopeCommits:
		keys = []string{"↑↓ pick", "Enter opens", "Ctrl+Y reviewed", "Ctrl+S scope"}
	case m.tab == "Changes":
		review := "Ctrl+Y reviewed"
		if m.changesScope == changes.ScopeSinceReview {
			review = "Ctrl+Y hunk reviewed"
		}
		keys = []string{"Alt+↑↓ hunk", review, m.focusListKey(f) + " files", "Ctrl+S scope"}
	case f.newPlanShown:
		keys = []string{"Enter or → opens a draft", m.focusListKey(f) + " plans"}
	case m.tab == "Later" && f.editorShown && f.typingInDraft:
		toPlan := "Ctrl+A to a plan draft"
		if f.caretIdeaFile != "" && fileExists(filepath.Join(later.StashedPlanDir(f.caretIdeaFile), later.StashedPlanFile)) {
			toPlan = "Ctrl+A back to review"
		}
		keys = []string{"Ctrl+R requests and commands", toPlan, "Tab makes it a detail"}
	case m.tab == "Later" && f.editorShown:
		keys = []string{"typing sends a request", "Ctrl+R back to the list", "/drop"}
	case f.planDraftShown && f.typingInDraft:
		keys = []string{"Esc commands", "Ctrl+A ready", "Tab indents an item", "Ctrl+B plans"}
	case f.planDraftShown:
		keys = []string{"Enter edits", "Ctrl+A ready", m.focusListKey(f) + " plans"}
	case f.roundsShown:
		keys = []string{"↑↓ pick", "type to comment", "←→ fold", "Ctrl+D back to the plan"}
	case m.thoughtsShownFor != "":
		keys = []string{"Ctrl+R select", "Ctrl+G back to the plan", m.focusListKey(f) + " plans"}
		if f.selecting {
			keys[0] = "↑↓ pick"
		}
	case m.tab == "Replies" && f.selecting:
		keys = []string{"↑↓ pick", "Ctrl+Y dismiss or bring back", "←→ fold", "type to comment"}
	case f.document != nil && f.selecting:
		third, fourth := "←→ fold", "type to comment"
		if f.planUnderReview && f.shownPlanFile == f.planFile {
			third = "Ctrl+A build"
		}
		if f.planListAvailable {
			fourth = m.focusListKey(f) + " plans"
		}
		first := "Ctrl+O fold all"
		if m.anySectionFolded(f) {
			first = "Ctrl+O open all"
		}
		// ↑↓ are the keys most likely to be tried unprompted, so they give up their place to Ctrl+O.
		keys = []string{first, "Alt+↑↓ section", third, fourth}
		if m.selectedPlanChange() != nil {
			keys[1] = "Ctrl+Y reviewed"
		}
	case f.document != nil:
		keys = []string{"typing sends a request", "↑↓ history", "Ctrl+R select"}
	case f.selecting:
		keys = []string{"↑↓ pick", "type to comment", "←→ fold", "Esc stops"}
	default:
		if len(f.openQuestions) > 0 {
			keys = append(keys, "Tab answers")
		}
		keys = append(keys, "@N names an item", "Ctrl+R select", "Ctrl+T next tab")
	}
	return keys[:min(len(keys), 4)]
}

// showLinks makes links of the parts of pieces the screen's first rows still show, since a box may
// be drawn over them, and of any other URL shown there, such as one in a box; each underlined.
func showLinks(screen *Screen, pieces []LinkPiece, rows int) []shownLink {
	var shown []shownLink
	covered := map[[2]int]bool{}
	add := func(y, x, n int, url string) {
		shown = append(shown, shownLink{y, x, n, url})
		for column := x; column < x+n; column++ {
			covered[[2]int{y, column}] = true
		}
	}
	for _, piece := range pieces {
		if piece.Y >= rows {
			continue
		}
		start := -1
		column := piece.X
		for _, grapheme := range append(graphemes(piece.Text), "") {
			same := grapheme != "" && screen.ContentAt(piece.Y, column) == grapheme
			if same && start < 0 {
				start = column
			} else if !same && start >= 0 {
				add(piece.Y, start, column-start, piece.URL)
				start = -1
			}
			column += DisplayWidth(grapheme)
		}
	}
	for y := range rows {
		for x := 0; x < screen.Width; {
			start, url := x, screen.LinkAt(y, x)
			for x < screen.Width && screen.LinkAt(y, x) == url {
				x++
			}
			if url != "" && !covered[[2]int{y, start}] {
				add(y, start, x-start, url)
			}
		}
	}
	for y := range rows {
		text := []rune(screen.Text(y))
		for _, link := range URLsIn(string(text)) {
			x, n := DisplayWidth(string(text[:link.Start])), DisplayWidth(string(text[link.Start:link.End]))
			if !slices.ContainsFunc(shown, func(s shownLink) bool { return s.y == y && s.x < x+n && x < s.x+s.n }) && !covered[[2]int{y, x}] {
				for _, part := range wrappedURLParts(screen, rows, shownLink{y, x, n, link.URL}) {
					add(part.y, part.x, part.n, part.url)
				}
			}
		}
	}
	for _, link := range shown {
		for x := link.x; x < link.x+link.n; x++ {
			screen.SetAttr(link.y, x, 1, screen.AttrAt(link.y, x)|Underline)
		}
		screen.SetLink(link.y, link.x, link.n, link.url)
	}
	return shown
}

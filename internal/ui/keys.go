package ui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"pitwall/internal/agents"
	"pitwall/internal/changes"
	"pitwall/internal/gdoc"
	"pitwall/internal/later"
	"pitwall/internal/plans"
	"pitwall/internal/ratelimits"
	"pitwall/internal/resume"
	"pitwall/internal/state"
	"pitwall/internal/statesync"
	"pitwall/internal/status"
)

var jumpPattern = regexp.MustCompile(`^@(\d+)$`)

// press handles a key, as the frame last drawn shows things.
func (m *Model) press(key Key) {
	if m.headless && key.IsEnter() && strings.TrimSpace(m.line.Draft) != "" {
		return
	}
	f := &m.frame
	tab := m.tab
	items := f.plan.SelectableLines
	m.footerNote = ""
	defer m.afterTabChange(tab, key.Is("ctrl+t", "ctrl+shift+t", "esc"))
	// Any key but ←→ leaves the tabs, and ↓ or Enter do nothing else.
	leavingTabs := m.tabsFocused && (key.Is("down") || key.IsEnter())
	m.tabsFocused = m.tabsFocused && key.Is("left", "right")
	recent := slices.Clone(m.line.History[max(len(m.line.History)-9, 0):])
	slices.Reverse(recent)
	pendingQuitKey, pendingSwitch := m.pendingQuitKey, m.pendingSwitch
	m.pendingQuitKey, m.pendingSwitch, m.switchError = "", nil, ""
	if pendingSwitch == nil && m.settingsView != nil && m.textBox == nil && m.pressInSettings(key) {
		return
	}
	if pendingSwitch == nil && m.sessionPicker != nil {
		if m.pressInSessionPicker(key) {
			return
		}
		m.sessionPicker = nil
	}
	switch {
	case pendingSwitch != nil && key.IsEnter():
		m.switchAgent(*pendingSwitch)
	case pendingSwitch != nil:
	case key.Is("ctrl+c") && m.frame.selecting && tab != "Claude":
		m.copyToClipboard(m.textToCopy(false))
	case key.Is("ctrl+c") && m.claude != nil && pendingQuitKey != "Ctrl+C":
		m.pendingQuitKey = "Ctrl+C"
	case key.Is("ctrl+c"):
		m.quitting = true
	case key.Is("ctrl+k") && m.claude != nil && tab == "Claude":
		m.keysHandedToClaude = !m.keysHandedToClaude
	case key.Is("ctrl+t") && m.claudeWaiting() && tab != "Claude":
		m.setTab("Claude")
	case tabForJumpKey(key) != "" && m.revisionPicker == nil:
		m.jumpToTab(tabForJumpKey(key))
	case leavingTabs:
	case m.revisionPicker != nil && key.IsEnter():
		m.pickRevision()
	case m.revisionPicker != nil && key.Is("ctrl+r"):
		m.swapRange()
	case m.revisionPicker != nil && key.Is("esc"):
		m.revisionPicker = nil
		m.line.Set("", 0)
	case m.textBox != nil && m.textBox.Title == HistoryBoxTitle && len(key.Text) == 1 && key.Text >= "1" && key.Text <= "9" && int(key.Text[0]-'0') <= len(recent):
		// A request picked from the history box goes on the line, to edit or send.
		picked := recent[key.Text[0]-'1']
		m.line.Set(picked, utf8.RuneCountInString(picked))
		m.textBox = nil
	case m.textBox != nil && !key.Is("esc") && !strings.HasPrefix(key.Name, "alt+"):
		m.textBox = nil
	case f.editorShown && m.editor.HasFocus && !m.planListFocused && !m.tabsFocused &&
		m.editor.Press(key, f.editorWidth, f.bodyHeight-2):
		// Emptied, a draft stays open, as a new draft does until it is left.
		if f.planDraftShown && !fileExists(m.editor.File) {
			m.unsavedNewDraft = m.editor.File
		}
	case key.Is("ctrl+up", "ctrl+down"):
		// Ctrl+↑/↓ walk the history in either mode, since ↑↓ move the selection in select mode.
		m.line.WalkHistory(direction(key))
	case key.Is("esc"):
		m.escape()
	case key.Is("alt+y", "alt+Y", "alt+shift+y", "ctrl+shift+y") && tab == "Changes" && len(f.filesInScope) > 0:
		m.markFilesReviewed(f.filesInScope)
	case key.Is("ctrl+o") && f.document != nil:
		m.setEverySectionFolded(!m.anySectionFolded(f))
	case key.Is("ctrl+o"):
		folds := map[string]bool{}
		for _, fold := range f.render.FoldKeyByLine {
			folds[fold] = true
		}
		allOpen := true
		for fold := range folds {
			open := m.openedFolds[fold]
			if status.IsStepFoldKey(fold) {
				open = !f.render.StepShownFolded[fold]
			}
			allOpen = allOpen && open
		}
		if allOpen {
			m.openedFolds = map[string]bool{}
			for fold := range folds {
				if status.IsStepFoldKey(fold) {
					m.stepFoldOverrides[fold] = true
				}
			}
		} else {
			for fold := range folds {
				if status.IsStepFoldKey(fold) {
					m.stepFoldOverrides[fold] = false
				} else {
					m.openedFolds[fold] = true
				}
			}
			// The finished runs a folded step hid open with it.
			for hidden := range f.render.FoldedStepByHiddenKey {
				if run, ok := strings.CutPrefix(hidden, status.FoldSelectionKey("")); ok {
					m.openedFolds[run] = true
				}
			}
		}
	case len(f.commands) > 0 && key.Is("up", "down"):
		m.commandChoice = min(max(m.commandChoice+direction(key), 0), len(f.commands)-1)
	case key.Is("up", "down") && m.answerBox == nil && m.line.MovesWithinDraft(key):
		m.line.Press(key, f.numberedItems)
	case len(f.commands) > 0 && key.Is("tab"):
		// A command's name takes a space, to list its arguments; an argument doesn't, so Enter runs it.
		completed := f.commands[m.commandChoice].Name + " "
		if f.argumentsCommand != "" {
			completed = f.argumentsCommand + " " + f.commands[m.commandChoice].Name
		}
		m.line.Set(completed, utf8.RuneCountInString(completed))
		m.commandChoice = 0
	case key.IsEnter() && m.commandToRun() != "":
		command := m.commandToRun()
		if f.argumentsCommand != "" {
			m.line.Set(f.argumentsCommand+" "+f.commands[m.commandChoice].Name, 0)
		}
		m.run(command)
	case key.Is("ctrl+a") && tab == "Later":
		m.moveIdeaToDraft()
	case key.Is("ctrl+a") && f.planUnderReview && f.shownPlanFile == f.planFile && tab != "Changes":
		m.line.Set("/build", len("/build"))
		m.commandChoice = 0
	case key.Is("ctrl+a") && f.planDraftShown:
		if m.editor != nil {
			m.editor.HasFocus = false
		}
		m.line.Set("/ready", len("/ready"))
		m.commandChoice = 0
	case tab == "Artifacts" && f.artifactShown && key.Is("ctrl+d"):
		m.stepArtifactVersionBack()
	case key.Is("space") && !m.planListFocused && m.canToggleSelectedBox():
		m.toggleSelectedBox()
	case key.Is("ctrl+d") && (f.roundsShown || m.frame.context.HasRounds):
		m.toggleRounds()
	// As in a shell, on an empty line Ctrl+D quits, where it means nothing else.
	case key.Is("ctrl+d") && m.line.Draft == "" && m.claude != nil && pendingQuitKey != "Ctrl+D":
		m.pendingQuitKey = "Ctrl+D"
	case key.Is("ctrl+d") && m.line.Draft == "":
		m.quitting = true
	case key.Is("ctrl+g") && f.hasThoughts:
		m.toggleThoughts()
	case m.tabsFocused && key.Is("left", "right"):
		tabs := shownTabs(tab, f, m.claude != nil)
		m.setTab(tabs[min(max(indexOf(tabs, tab)+direction(key), 0), len(tabs)-1)])
	case f.widgetGrid && len(f.widgetBoxes) > 0 && m.line.Draft == "" && m.answerBox == nil && key.Is("shift+up", "shift+down", "shift+left", "shift+right"):
		m.resizeSelectedWidget(f, key, false)
	case f.widgetGrid && len(f.widgetBoxes) > 0 && f.selecting && m.line.Draft == "" && m.answerBox == nil && key.Is("up", "down", "left", "right"):
		m.moveWidgetSelection(key)
	case f.widgetGrid && len(f.widgetBoxes) > 0 && strings.TrimSpace(m.line.Draft) == "" && key.IsEnter():
		m.openedWidget, m.selected, m.scroll, m.scrollToSelection = m.selectedWidget, 0, 0, true
	case f.widgetGrid && len(f.widgetBoxes) > 0 && key.IsEnter() && !strings.HasPrefix(m.line.Draft, "/"):
		m.sendWidgetComment()
	case key.Is("up") && m.line.Draft == "" && m.answerBox == nil && (f.selecting || m.fileListFocused || m.planListFocused) &&
		(m.fileListFocused && m.currentListKey() == fileListRowKeys(f.filesInScope, m.foldedInFileList)[0] ||
			m.planListFocused && m.currentPlanEntry() == f.planListEntries[0] ||
			f.selecting && len(items) > 0 && m.selected == 0 ||
			f.selecting && len(items) == 0 && indexOf(f.render.Selectable, m.selectedKey) <= 0):
		m.tabsFocused, m.selectionAnchor = true, nil
	case m.planListFocused && m.answerBox == nil && key.Is("up", "down", "shift+up", "shift+down"):
		switch {
		case key.Is("up", "down"):
			m.listSelectionAnchor = ""
		case m.listSelectionAnchor == "":
			m.listSelectionAnchor = m.currentPlanEntry()
		}
		index := indexOf(f.planListEntries, m.currentPlanEntry()) + direction(key)
		m.pickListEntry(f.planListEntries[min(max(index, 0), len(f.planListEntries)-1)])
		m.selected, m.scroll, m.scrollToSelection = 0, 0, true
	case tab == "Artifacts" && m.planListFocused && m.currentPlanEntry() == archivedArtifactsEntry && strings.TrimSpace(m.line.Draft) == "" &&
		(key.Is("right", "left") || key.IsEnter()):
		m.archivedArtifactsShown = !key.Is("left") && !(key.IsEnter() && m.archivedArtifactsShown)
	case tab == "Plan" && m.planListFocused && m.currentPlanEntry() == archivedPlansEntry && strings.TrimSpace(m.line.Draft) == "" &&
		(key.Is("right", "left") || key.IsEnter()):
		m.archivedPlansShown = !key.Is("left") && !(key.IsEnter() && m.archivedPlansShown)
	case tab == "Artifacts" && m.planListFocused && strings.HasPrefix(m.currentPlanEntry(), gdocEntryPrefix) && strings.TrimSpace(m.line.Draft) == "" &&
		(key.Is("right", "left") || key.IsEnter()):
		id, _ := gdocOfEntry(m.currentPlanEntry())
		if key.IsEnter() {
			m.openGdocFirstTab(id)
		} else {
			m.setGdocUnfolded(id, key.Is("right"))
		}
	case (tab == "Artifacts" || tab == "Plan") && m.planListFocused && key.Is("ctrl+x"):
		m.toggleListArchived()
	case (m.planListFocused || f.newPlanShown) && strings.TrimSpace(m.line.Draft) == "" && (key.IsEnter() || key.Is("right") && tab != "Artifacts"):
		m.planListFocused = false
		// A draft opens in its editor, the caret at the end of the text.
		m.editor = nil
		if m.currentPlanEntry() == newPlanEntry {
			m.openNewDraft()
		}
	case f.newPlanShown && key.Printable() && !strings.HasPrefix(m.line.Draft+key.Text, "/"):
		// + New plan takes no request: it has to be opened first.
	case f.editorShown && key.IsEnter() && !strings.HasPrefix(m.line.Draft, "/") && (f.planDraftShown || strings.TrimSpace(m.line.Draft) == ""):
		// Back into the text; in a draft, what was typed in the input line goes in at the caret.
		if strings.TrimSpace(m.line.Draft) != "" {
			m.editor.Insert(m.line.Draft)
			if f.planDraftShown && !fileExists(m.editor.File) {
				m.unsavedNewDraft = m.editor.File
			}
		}
		m.editor.HasFocus = true
		m.line.Clear()
	case m.planListFocused && key.Is("left"):
		// ← has no meaning in the list of plans, and the text beside it hasn't the focus.
	case (tab == "Plan" || tab == "Artifacts") && len(items) > 0 && m.answerBox == nil && key.Is("alt+down", "alt+up"):
		// The next or previous section.
		forward, at := key.Is("alt+down"), -1
		if f.selecting {
			at = m.selected
		}
		var sections []int
		for i, item := range items {
			if plans.HeadingPattern.MatchString(item) && (forward && i > at || !forward && i < at) {
				sections = append(sections, i)
			}
		}
		m.selectingIn[tab] = true
		if len(sections) > 0 {
			m.selected = sections[len(sections)-1]
			if forward {
				m.selected = sections[0]
			}
			m.scrollToSelection, m.selectionToTop = true, true
		}
	case tab == "Changes" && len(items) > 0 && !m.fileListFocused && m.answerBox == nil && key.Is("alt+down", "alt+up"):
		// The next or previous hunk; past the file's last, the next file's first, and back the same way.
		forward, at := key.Is("alt+down"), -1
		if f.selecting {
			at = m.selected
		}
		inGraph := m.changesScope == changes.ScopeCommits && m.openedChange == nil
		var targets []int
		for i, item := range items {
			target := strings.HasPrefix(item, "### ")
			if inGraph {
				target = f.commitRows[item]
			}
			if target && (forward && i > at || !forward && i < at) {
				targets = append(targets, i)
			}
		}
		m.selectingIn[tab] = true
		following := -1
		if f.shownFile != nil && m.openedChange == nil {
			following = f.nextUnfoldedFile(slices.Index(f.fileKeys, *m.currentFile), direction(key))
		}
		switch {
		case len(targets) > 0:
			m.selected = targets[len(targets)-1]
			if forward {
				m.selected = targets[0]
			}
			m.scrollToSelection, m.selectionToTop = true, true
		case following >= 0 && following < len(f.fileKeys):
			hunk := -1
			if forward {
				hunk = 0
			}
			m.currentFile, m.currentDirectory, m.pendingHunkIndex, m.scroll, m.selectionToTop = &f.fileKeys[following], nil, &hunk, 0, true
		}
	case (tab == "Changes" || tab == "Plan" || tab == "Artifacts") && key.Is("ctrl+b"):
		m.toggleListBeside()
	case tab == "Changes" && m.changesScope == changes.ScopeCommits && m.openedChange == nil && f.selecting && len(items) > 0 && m.line.Draft == "" &&
		key.Is("right", "left") && f.selectedCommit(m.selected) != "":
		// → shows a commit's files under it in the graph, ← folds them, back on its first row.
		commit := f.selectedCommit(m.selected)
		if key.Is("right") {
			m.openedCommits[commit] = true
		} else {
			delete(m.openedCommits, commit)
			for key, line := range f.changeLines.All() {
				if line.CanOpen && line.Commit == commit && f.commitRows[key.Item] {
					m.pendingSelectedLine = key.Item
					break
				}
			}
		}
	case tab == "Changes" && key.Is("ctrl+s"):
		m.changesScope = changes.Scopes[(slices.Index(changes.Scopes, m.changesScope)+1)%len(changes.Scopes)]
		m.showScopeFromTheTop()
	case tab == "Changes" && f.shownFile != nil && m.openedChange == nil && m.fileListFocused && m.line.Draft == "" && m.answerBox == nil && key.Is("left"):
		m.foldInFileList(f)
	case tab == "Changes" && f.shownFile != nil && m.openedChange == nil && m.fileListFocused && m.line.Draft == "" && m.answerBox == nil && key.Is("right") &&
		m.foldedInFileList[m.currentListKey()]:
		delete(m.foldedInFileList, m.currentListKey())
	case m.fileListFocused && key.Is("left", "right"):
		// An open folder or a file: nothing to fold or open, and the diff hasn't the focus.
	case tab == "Changes" && f.shownFile != nil && m.openedChange == nil && m.fileListFocused && m.answerBox == nil && key.Is("up", "down"):
		// ↑↓ stop on directories and repos too, Ctrl+N/P only on files.
		keys := fileListRowKeys(f.filesInScope, m.foldedInFileList)
		m.pickInFileList(f, keys[min(max(slices.Index(keys, m.currentListKey())+direction(key), 0), len(keys)-1)])
	case tab == "Changes" && f.shownFile != nil && m.openedChange == nil && key.Is("ctrl+n", "ctrl+p"):
		step := 1
		if key.Is("ctrl+p") {
			step = -1
		}
		if next := f.nextUnfoldedFile(slices.Index(f.fileKeys, *m.currentFile), step); next >= 0 {
			m.currentFile = &f.fileKeys[next]
		}
		m.currentDirectory, m.selected, m.scroll, m.scrollToSelection = nil, 0, 0, true
	case tab == "Status" && f.replyCardShown && !m.selectionIsQuestionOrOption() && strings.TrimSpace(m.line.Draft) == "" && key.IsEnter():
		m.setTab("Replies")
	case m.fileListFocused && strings.TrimSpace(m.line.Draft) == "" && key.IsEnter():
		m.fileListFocused, m.currentDirectory = false, nil
		m.selected, m.scroll, m.scrollToSelection = 0, 0, true
	case tab == "Changes" && f.shownFile != nil && m.openedChange == nil && m.fileListFocused && key.Is("ctrl+x"):
		m.hideRepo(m.currentListKey().Root)
	case tab == "Changes" && key.Is("ctrl+y"):
		m.markSelectionReviewed()
	case tab == "Artifacts" && key.Is("alt+y", "alt+Y", "alt+shift+y", "ctrl+shift+y") && m.artifactChangesToReview(f):
		markArtifactReviewed(f.shownPlanFile)
	case tab == "Artifacts" && f.selecting && key.Is("ctrl+y") && m.artifactChangesToReview(f):
		m.reviewSelectedArtifactHunk()
	case tab == "Plan" && key.Is("ctrl+shift+y") && m.planUnderReviewShown(f):
		m.reviewAllPlanChanges()
	case tab == "Plan" && f.selecting && key.Is("ctrl+y"):
		m.reviewSelectedPlanLine()
	case (tab == "Replies" || tab == "Status") && key.Is("ctrl+y"):
		m.toggleReplyDismissed()
	case key.Is("ctrl+r") && tab == "Later" && m.editor != nil && !m.tabsFocused:
		// Between the list and the input line, where a line is a request to the agent or a command.
		m.editor.HasFocus = !m.editor.HasFocus
	case key.Is("ctrl+r"):
		// From a list, to the input line; else between it and selecting lines.
		if m.fileListFocused || m.planListFocused {
			m.fileListFocused, m.planListFocused = false, false
			m.selectingIn[tab] = false
		} else {
			m.selectingIn[tab] = !f.selecting
		}
		m.scrollToSelection = true
	case f.selecting && len(f.render.Selectable) > 0 && m.answerBox == nil && key.Is("up", "down", "shift+up", "shift+down"):
		m.updateRangeAnchor(key)
		index := max(indexOf(f.render.Selectable, m.selectedKey), 0)
		m.selectedKey = f.render.Selectable[min(max(index+direction(key), 0), len(f.render.Selectable)-1)]
		m.scrollToSelection = true
	case f.selecting && len(f.render.Selectable) > 0 && m.line.Draft == "" && key.Is("right") && strings.HasPrefix(m.selectedKey, status.FoldSelectionKey("")):
		m.selectedKey = strings.TrimPrefix(m.selectedKey, status.FoldSelectionKey(""))
		m.openedFolds[m.selectedKey] = true
	case f.selecting && len(f.render.Selectable) > 0 && m.line.Draft == "" && key.Is("left") && m.openedFolds[f.render.FoldKeyByLine[status.Marks["x"]+" "+status.ItemText(m.selectedKey)]]:
		fold := f.render.FoldKeyByLine[status.Marks["x"]+" "+status.ItemText(m.selectedKey)]
		delete(m.openedFolds, fold)
		m.selectedKey = status.FoldSelectionKey(fold)
	case f.selecting && len(f.render.Selectable) > 0 && m.line.Draft == "" && key.Is("right") && f.render.StepShownFolded[f.render.StepFoldBySelection[m.selectedKey]]:
		m.stepFoldOverrides[f.render.StepFoldBySelection[m.selectedKey]] = false
	case f.selecting && len(f.render.Selectable) > 0 && m.line.Draft == "" && key.Is("left") && f.render.StepFoldBySelection[m.selectedKey] != "":
		// From the step or any line under it, as ← folds a plan's section from any of its lines.
		fold := f.render.StepFoldBySelection[m.selectedKey]
		m.stepFoldOverrides[fold] = true
		m.selectedKey = status.StepOfFold(fold)
	case tab == "Status" && f.selecting && strings.TrimSpace(m.line.Draft) == "" && key.IsEnter() && f.widgetByStep[m.selectedKey] != "":
		m.selectedWidget, m.openedWidget = f.widgetByStep[m.selectedKey], ""
		m.setTab("Widgets")
	case f.selecting && len(f.render.Selectable) > 0 && strings.TrimSpace(m.line.Draft) == "" && key.IsEnter() && slices.Contains(f.numberedItems, m.selectedKey):
		// Enter on an option picks it; on a question it opens the answer box.
		reference := "@" + strconv.Itoa(indexOf(f.numberedItems, m.selectedKey)+1)
		if _, isQuestion := optionsOf(f.openQuestions, m.selectedKey); isQuestion {
			m.line.Set(reference+" ", utf8.RuneCountInString(reference)+1)
			m.answerBoxHidden = false
			m.answerBox = AnswerBoxAtCursor(m.line, f.numberedItems, f.openQuestions, m.answerBox)
		} else if strings.Contains(m.selectedKey, " › ") {
			m.line.Queue(reference, f.numberedItems)
		}
	case key.Is("up") && m.line.Draft == "" && len(f.queued) > 0 && !f.selecting && m.answerBox == nil && m.line.UnqueueLastRequest(f.numberedItems):
		// Up on an empty line takes back the last request the agent hasn't read yet, before it walks the history.
	case f.selecting && tab == "Changes" && m.openedChange == nil && len(items) > 0 && strings.TrimSpace(m.line.Draft) == "" && key.IsEnter() && f.canOpen(m.selected):
		line, _ := f.selectedChangeLine(m.selected)
		m.openChange(line)
	case key.Is("ctrl+t", "ctrl+shift+t"):
		// The next tab, round from the last to the first, or with Shift the one before.
		tabs := shownTabs(tab, f, m.claude != nil)
		step := 1
		if key.Is("ctrl+shift+t") {
			step = len(tabs) - 1
		}
		m.setTab(tabs[(indexOf(tabs, tab)+step)%len(tabs)])
	case (tab == "Plan" || tab == "Artifacts") && f.selecting && m.line.Draft == "" && key.Is("left", "shift+left") && m.changeToFold() != "":
		m.foldChange(m.changeToFold())
	case f.selecting && len(items) > 0 && m.line.Draft == "" && key.Is("left", "shift+left") && m.selected < len(items) && f.tickedItems[items[m.selected]] && m.openedTickedItems[items[m.selected]]:
		delete(m.openedTickedItems, items[m.selected])
		m.scrollToSelection = true
	case f.selecting && len(items) > 0 && m.line.Draft == "" && key.Is("left", "shift+left") && m.selected < len(f.plan.HeadingOf) && f.plan.HeadingOf[m.selected] >= 0:
		m.selected = f.plan.HeadingOf[m.selected]
		m.foldedSections[items[m.selected]] = true
		delete(m.unfoldedDismissedReplies, items[m.selected])
		delete(m.openedPlansBeforeRewrite, items[m.selected])
		m.scrollToSelection = true
	case f.selecting && len(items) > 0 && m.line.Draft == "" && key.Is("right", "shift+right"):
		// A folded section opens before a folded change in it.
		if item := items[min(m.selected, len(items)-1)]; !m.foldedSections[item] && m.selectedFoldedChangeKey() != "" {
			delete(m.foldedChanges, m.selectedFoldedChangeKey())
		}
		delete(m.foldedSections, items[min(m.selected, len(items)-1)])
		if item := items[min(m.selected, len(items)-1)]; f.tickedItems[item] {
			m.openedTickedItems[item] = true
		}
		if tab == "Replies" {
			m.unfoldedDismissedReplies[items[min(m.selected, len(items)-1)]] = true
		}
		if f.roundsShown {
			m.openedPlansBeforeRewrite[items[min(m.selected, len(items)-1)]] = true
		}
	case f.selecting && len(items) > 0 && m.answerBox == nil && key.Is("up", "down", "shift+up", "shift+down"):
		// With Shift the selection runs on from the line it was on when Shift+↑↓ began.
		m.updateRangeAnchor(key)
		m.selected = min(max(m.selected+direction(key), 0), len(items)-1)
		m.scrollToSelection = true
	case key.Is("pgup", "pgdown"):
		// A page, less two rows kept from the last one; the selection moves about as far, so ↑↓ go on from there.
		page := max(1, f.bodyHeight-2)
		if key.Is("pgup") {
			page = -page
		}
		m.scroll += page
		count := len(items)
		if count == 0 {
			count = len(f.render.Selectable)
		}
		if f.selecting && count > 0 {
			step := int(math.RoundToEven(float64(page*count) / float64(max(len(f.body), 1))))
			if step == 0 {
				step = page / abs(page)
			}
			if len(items) > 0 {
				m.selected = min(max(m.selected+step, 0), len(items)-1)
			} else {
				index := max(indexOf(f.render.Selectable, m.selectedKey), 0)
				m.selectedKey = f.render.Selectable[min(max(index+step, 0), len(f.render.Selectable)-1)]
			}
			m.scrollToSelection = true
		}
	case m.answerBox != nil && len(m.answerBox.Options) > 0 && key.Is("up", "down"):
		MoveChoice(m.line, f.numberedItems, m.answerBox, direction(key))
	case m.answerBox != nil && len(m.answerBox.Options) > 0 && m.answerBox.OptionReferenceSpan == nil && key.IsEnter():
		before := strings.TrimRight(m.line.before(), " \t") + " " + m.answerBox.Options[m.answerBox.Choice]
		m.line.Draft, m.line.Cursor = before+m.line.after(), utf8.RuneCountInString(before)
		m.line.Press(key, f.numberedItems)
		m.answerBox = nil
	case key.Is("tab", "shift+tab") && len(f.openQuestions) > 0:
		d := 1
		if key.Is("shift+tab") {
			d = -1
		}
		CycleQuestionReference(m.line, f.numberedItems, f.openQuestions, d)
		m.answerBoxHidden = false
		m.answerBox = AnswerBoxAtCursor(m.line, f.numberedItems, f.openQuestions, m.answerBox)
	default:
		m.typeKey(key)
	}
}

func abs(n int) int { return max(n, -n) }

func direction(key Key) int {
	if key.Is("down", "right", "ctrl+down", "shift+down", "shift+right", "alt+down") {
		return 1
	}
	return -1
}

// openNewDraft opens a new draft, which has no file until its first line is written.
func (m *Model) openNewDraft() {
	m.unsavedNewDraft = plans.NextSessionDraftFile(m.path)
	m.chosenPlan, m.selected, m.scroll, m.scrollToSelection = m.unsavedNewDraft, 0, 0, true
	// Nothing to select in an empty draft: typing adds its first line.
	m.selectingIn["Plan"] = false
}

// currentListKey is the row of the file list the keys act on: the directory picked, else the file shown.
func (m *Model) currentListKey() changes.FileKey {
	if m.currentDirectory != nil {
		return *m.currentDirectory
	}
	if m.currentFile != nil {
		return *m.currentFile
	}
	return changes.FileKey{}
}

// showScopeFromTheTop shows the scope just picked from its first file, with the diff's focus.
func (m *Model) showScopeFromTheTop() {
	m.currentFile, m.fileListFocused, m.openedChange = nil, false, nil
	m.selected, m.scroll, m.scrollToSelection = 0, 0, true
}

// toggleThoughts shows the thoughts the plan shown was made from in its place, or the plan again.
func (m *Model) toggleThoughts() {
	if m.thoughtsShownFor != "" {
		m.thoughtsShownFor = ""
	} else {
		m.thoughtsShownFor = m.frame.shownPlanFile
	}
	m.selected, m.scroll, m.scrollToSelection = 0, 0, true
}

// selectedLineReference is how a comment typed now names the selected line, or "" when no line is
// selected: as its @N, or on the changes, as what the line names. Several lines selected are named by
// the first and last, @N-M.
func (m *Model) selectedLineReference(f *frame) string {
	items := f.plan.SelectableLines
	selectedNumber := 0
	switch {
	case !f.selecting || f.newPlanShown:
	case len(items) > 0:
		selectedNumber = len(f.numberedItems) - len(items) + m.selected + 1
	case m.statusRangeAnchorKey(f.selecting) != "":
		return f.statusRangeReference(m.statusRangeAnchorKey(f.selecting), m.selectedKey)
	default:
		selectedNumber = indexOf(f.numberedItems, m.selectedKey) + 1
	}
	if selectedNumber <= 0 {
		return ""
	}
	reference := "@" + strconv.Itoa(selectedNumber)
	first, last, isRange := m.selectedRange(f.selecting)
	if isRange {
		reference = fmt.Sprintf("@%d-%d", selectedNumber-m.selected+first, selectedNumber-m.selected+last)
	}
	if line, ok := f.selectedChangeLine(m.selected); m.tab == "Changes" && ok {
		reference = line.Reference
		if isRange {
			reference = m.changesRangeReference(first, last, line.Reference)
		}
	}
	return reference
}

// typeKey types the key into the line: a comment on the selected item, an @N that selects one, or a request.
func (m *Model) typeKey(key Key) {
	f := &m.frame
	draft := m.line.Draft
	items := f.plan.SelectableLines
	typedRequest := key.IsEnter() && strings.TrimSpace(draft) != "" && !strings.HasPrefix(draft, "/") && !strings.HasPrefix(draft, "@")
	if m.fileListFocused && f.shownFile != nil && typedRequest {
		// Typed with the file list focused, a comment is on the file, or the directory picked.
		reference := m.changesReference(f)
		m.line.Draft, m.line.Cursor = reference+draft, m.line.Cursor+utf8.RuneCountInString(reference)
	}
	if reference := m.wholeDocumentReference(); reference != "" && typedRequest {
		m.line.Draft, m.line.Cursor = reference+" "+draft, m.line.Cursor+utf8.RuneCountInString(reference)+1
	}
	firstLine, hasChangeLines := changes.ChangeLine{}, false
	if m.tab == "Changes" && len(items) > 0 {
		firstLine, hasChangeLines = f.selectedChangeLine(0)
	}
	switch selected := m.selectedLineReference(f); {
	case selected != "" && key.IsEnter() && strings.TrimSpace(m.line.Draft) != "" && !referencePattern.MatchString(m.line.Draft) && !strings.HasPrefix(m.line.Draft, "/"):
		reference := selected + " "
		m.line.Draft, m.line.Cursor = reference+m.line.Draft, m.line.Cursor+utf8.RuneCountInString(reference)
	case hasChangeLines && key.IsEnter() && strings.TrimSpace(m.line.Draft) != "" && !strings.HasPrefix(m.line.Draft, "/") && !strings.HasPrefix(m.line.Draft, "@"):
		// A request naming no line is about what the tab shows: the file, the commit or the repo.
		reference := firstLine.Reference + " "
		m.line.Draft, m.line.Cursor = reference+m.line.Draft, m.line.Cursor+utf8.RuneCountInString(reference)
	}
	// In the status's select mode an @N alone selects its item once it can name no other: a key that
	// can't continue it, or a digit after which no item has that many.
	// -1 for no @N.
	jump := func() int {
		if found := jumpPattern.FindStringSubmatch(m.line.Draft); f.selecting && f.document == nil && found != nil {
			n, _ := strconv.Atoi(found[1])
			return n
		}
		return -1
	}
	n := jump()
	if n > 0 && key.Printable() && !(len(key.Text) == 1 && key.Text >= "0" && key.Text <= "9") && key.Text != " " && n <= len(f.numberedItems) {
		m.selectedKey, m.selectionAnchor = f.numberedItems[n-1], nil
		m.line.Draft, m.line.Cursor = "", 0
		n = -1
	}
	if !(n >= 0 && (key.IsEnter() || key.Text == " ")) {
		m.line.Press(key, f.numberedItems)
		if n = jump(); n*10 <= len(f.numberedItems) {
			n = -1
		}
	}
	if n > 0 && n <= len(f.numberedItems) {
		m.selectedKey, m.selectionAnchor = f.numberedItems[n-1], nil
		m.line.Clear()
	}
	m.scrollToSelection = m.scrollToSelection || f.selecting
	m.answerBoxHidden = m.answerBoxHidden && m.line.Draft == draft
	if !m.answerBoxHidden {
		m.answerBox = AnswerBoxAtCursor(m.line, f.numberedItems, f.openQuestions, m.answerBox)
	}
}

// escape does one thing: closes the box shown, else steps back one level.
func (m *Model) escape() {
	f := &m.frame
	switch {
	case m.textBox != nil:
		m.textBox = nil
	case m.answerBox != nil:
		m.answerBox, m.answerBoxHidden = nil, true
	case f.editorShown && m.editor.HasFocus && !m.planListFocused:
		// Out of the text, to the input line, where the draft's commands are typed.
		m.editor.HasFocus = false
	case m.line.Draft != "":
		m.line.Clear()
	case m.selectionAnchor != nil && f.selecting:
		m.selectionAnchor = nil
	case m.listSelectionAnchor != "" && m.planListFocused:
		m.listSelectionAnchor = ""
	case m.tab == "Widgets" && m.openedWidget != "":
		m.openedWidget, m.selected, m.scroll, m.scrollToSelection = "", 0, 0, true
	case f.selecting && f.document == nil && !f.widgetGrid:
		m.selectingIn[m.tab] = false
	case m.planListFocused:
		m.planListFocused = false
	case m.fileListFocused:
		m.fileListFocused = false
	case m.tab == "Changes" && m.openedChange != nil:
		m.openedChange, m.selected, m.scrollToSelection = nil, m.selectedBeforeOpen, true
	case f.left > 0 && m.tabHasListBeside():
		// While the list shows beside the text, Esc goes between the two.
		m.fileListFocused, m.planListFocused = m.tab == "Changes", m.tab != "Changes"
	case m.tab != "Status":
		// An opened commit stays, for the Changes tab to show again.
		m.tab, m.selected, m.scroll, m.scrollToSelection = "Status", 0, 0, true
	}
}

// selectionIsQuestionOrOption is whether the selected Status item is a question, on which Enter opens
// its answer box, or an option, which Enter picks. On any other item Enter does nothing, so a reply
// card can take it.
func (m *Model) selectionIsQuestionOrOption() bool {
	f := &m.frame
	if !f.selecting || len(f.render.Selectable) == 0 || !slices.Contains(f.numberedItems, m.selectedKey) {
		return false
	}
	_, isQuestion := optionsOf(f.openQuestions, m.selectedKey)
	return isQuestion || strings.Contains(m.selectedKey, " › ")
}

// commandToRun is the command Enter runs: the one chosen in the menu, else the one the line starts with.
func (m *Model) commandToRun() string {
	if m.frame.argumentsCommand != "" && len(m.frame.commands) > 0 {
		return m.frame.argumentsCommand
	}
	if len(m.frame.commands) > 0 {
		return m.frame.commands[m.commandChoice].Name
	}
	typed, _, _ := strings.Cut(m.line.Draft, " ")
	if typed == "/approve" {
		// /approve is /build's old name.
		typed = "/build"
	}
	for _, command := range SlashCommands(m.frame.context) {
		if command.Name == typed {
			return command.Name
		}
	}
	// A command of two words, as /agent kimi, maybe with more after it: /agent kimi --resume.
	for _, command := range SlashCommands(m.frame.context) {
		if strings.Contains(command.Name, " ") && strings.HasPrefix(m.line.Draft+" ", command.Name+" ") {
			return command.Name
		}
	}
	return ""
}

// commandMenu is what the menu lists for the line: the commands whose name starts with it; else the
// arguments of the command it starts with whose start follows the name, with that command, the text
// typed after it, and the argument the command goes on to without one.
func (m *Model) commandMenu(c CommandContext) (entries []Command, argumentsCommand, typed, next string) {
	draft := m.line.Draft
	if !strings.HasPrefix(draft, "/") {
		m.inlineRevisionPicker = nil
		return nil, "", "", ""
	}
	for _, command := range SlashCommands(c) {
		// A name of two words, as /agent kimi, is offered still once its first word and a space are typed.
		if strings.HasPrefix(command.Name, draft) && (commandPrefixPattern.MatchString(draft) || strings.Contains(command.Name, " ")) {
			entries = append(entries, command)
		}
	}
	// A command typed in full goes first, so Enter on /new runs it rather than /new-plan.
	if exactIndex := slices.IndexFunc(entries, func(command Command) bool { return command.Name == draft }); exactIndex > 0 {
		match := entries[exactIndex]
		entries = slices.Insert(slices.Delete(entries, exactIndex, exactIndex+1), 0, match)
	}
	for _, candidate := range SlashCommands(c) {
		if strings.HasPrefix(draft, candidate.Name+" ") && len(candidate.Name) > len(argumentsCommand) {
			argumentsCommand = candidate.Name
		}
	}
	if len(entries) > 0 || argumentsCommand == "" || strings.Contains(draft, "\n") {
		m.inlineRevisionPicker = nil
		return entries, "", "", ""
	}
	typed = strings.TrimLeft(draft[len(argumentsCommand)+1:], " ")
	if argumentsCommand == "/base" || argumentsCommand == "/source" {
		// Listing a repo's revisions reads them from git or jj, so it is done once while the line starts with the command.
		if rangeSide := strings.TrimPrefix(argumentsCommand, "/"); m.inlineRevisionPicker == nil || m.inlineRevisionPicker.rangeSide != rangeSide {
			if root := m.selectedRepoRoot(); root != "" {
				m.inlineRevisionPicker = &revisionPicker{rangeSide, changes.OfferedRevisions(root, rangeSide)}
			}
		}
		if m.inlineRevisionPicker != nil {
			entries = m.inlineRevisionPicker.matching(typed)
		}
	} else {
		m.inlineRevisionPicker = nil
		var arguments []Command
		arguments, next = CommandArguments(c, argumentsCommand)
		entries = MatchingArguments(arguments, typed)
	}
	if len(entries) == 0 {
		return nil, "", "", ""
	}
	return entries, argumentsCommand, typed, next
}

func (m *Model) run(command string) {
	f := &m.frame
	agentName := m.agent.AgentName()
	_, note, _ := strings.Cut(m.line.Draft, " ")
	note = strings.TrimSpace(note)
	typed := strings.TrimSpace(m.line.Draft)
	if command == "/build" && m.readingOlderVersion(f) {
		// Approved while reading a version the agent has changed since: the latest shows first, its
		// changes marked, and the line stays for Enter to build it.
		m.showLatestVersion()
		return
	}
	switch command {
	case "/exit":
		m.quitting = true
		return
	case "/session-id":
		m.line.Clear()
		m.textBox = &TextBox{"Session id, copied", []string{m.sessionID()}}
		m.copyToClipboard(m.sessionID())
		return
	case "/accept-move", "/decline-move":
		m.line.Clear()
		m.answerOffer(command == "/accept-move")
		return
	case "/edit":
		m.line.Draft, m.line.Cursor = "", 0
		m.line.UnqueueLastRequest(f.numberedItems)
		return
	case "/update":
		m.line.Clear()
		m.panesNotRestartedNote = ""
		m.pendingUpdate = true
		return
	case "/copy":
		m.line.Clear()
		m.copyToClipboard(m.textToCopy(note == "all"))
		return
	case "/select":
		m.selectingIn[m.tab] = !f.selecting
		m.scrollToSelection = true
	case "/review-all":
		if m.tab == "Plan" {
			m.reviewAllPlanChanges()
			break
		}
		if m.tab == "Artifacts" {
			markArtifactReviewed(f.shownPlanFile)
			break
		}
		// Every file in the list, as it is on disk now.
		m.markFilesReviewed(f.filesInScope)
	case "/hide-repo":
		if f.shownFile != nil {
			m.hideRepo(f.shownFile.Root)
		}
	case "/show-hidden-repos":
		changes.ShowHiddenRepos(m.path)
		m.changes.MarkStale()
	case "/side-by-side":
		m.sideBySide = !m.sideBySide
	case "/split":
		m.setSplitView(m.tab, f.left == 0)
		m.fileListFocused = false
	case "/scope":
		next := changes.Scopes[(slices.Index(changes.Scopes, m.changesScope)+1)%len(changes.Scopes)]
		fields := strings.Fields(m.line.Draft)
		if len(fields) > 1 && slices.Contains(changes.Scopes, changes.Scope(fields[1])) {
			next = changes.Scope(fields[1])
		}
		if next == changes.ScopeBranch && len(fields) > 1 {
			// /scope branch diffs from the merge base, /scope branch exact from the base itself, and /scope branch default goes back to the defaults.
			option := strings.Join(fields[2:], " ")
			m.changeRange(func(r *changes.ChosenRange) {
				if option == "default" {
					*r = changes.ChosenRange{}
				}
				r.Exact = option == "exact"
			})
		}
		m.changesScope = next
		m.showScopeFromTheTop()
	case "/base", "/source":
		rangeSide := strings.TrimPrefix(command, "/")
		if fields := strings.Fields(m.line.Draft); len(fields) > 1 {
			m.changeRange(func(r *changes.ChosenRange) {
				if rangeSide == "base" {
					r.Base = fields[1]
				} else {
					r.Source = fields[1]
				}
			})
		} else {
			m.openRevisionPicker(rangeSide)
		}
	case "/review-in-status":
		m.reviewInStatus = !m.reviewInStatus
	case "/centre":
		m.centredScrolling, m.scrollToSelection = !m.centredScrolling, true
	case "/fold-all", "/open-all":
		m.setEverySectionFolded(command == "/fold-all")
	case "/widget-size-reset":
		if f.widgetGrid {
			m.resizeSelectedWidget(f, Key{}, true)
		}
	case "/fold-ticked", "/open-ticked":
		m.setEveryTickedItemFolded(command == "/fold-ticked")
	case "/notify":
		m.notifyLevel = namedOrNext(note, NotifyLevels, m.notifyLevel)
	case "/trust":
		if m.trustAsked {
			m.trustRun, m.trustError = &trustRun{}, ""
		}
	case "/usage-view":
		m.setUsageView(namedOrNext(note, ratelimits.Views, m.usageView))
	case "/usage-place":
		m.setUsagePlace(namedOrNext(note, ratelimits.Places, m.usagePlace))
	case "/project-place":
		m.setProjectPlace(namedOrNext(note, projectPlaces, m.projectPlace))
	case "/auto-trust":
		m.setAutoTrust(namedOrNext(note, autoTrustPlaces, m.autoTrust))
	case "/resume-off":
		resume.TurnOff(m.path)
	case "/pause", "/resume":
		TogglePause(m.pauseFile(), m.line, command)
	case "/history":
		recent := slices.Clone(m.line.History[max(len(m.line.History)-9, 0):])
		slices.Reverse(recent)
		paragraphs := []string{"Nothing sent yet."}
		if len(recent) > 0 {
			paragraphs = nil
			for i, request := range recent {
				paragraphs = append(paragraphs, strconv.Itoa(i+1)+"  "+request)
			}
			paragraphs = append(paragraphs, "", "A number puts that request on the line.")
		}
		m.textBox = &TextBox{HistoryBoxTitle, paragraphs}
	case "/help", "/shortcuts":
		title, text := "Help", HelpText
		if command == "/shortcuts" {
			title, text = "Shortcuts", ShortcutsText
		}
		paragraphs := make([]string, len(text))
		for i, paragraph := range text {
			paragraphs[i] = strings.ReplaceAll(paragraph, "{agent}", agentName)
		}
		m.textBox = &TextBox{title, paragraphs}
	case "/build", "/reject":
		decision := "approved"
		if command == "/reject" {
			decision = "rejected"
		}
		sent := DecidePlan(m.path, f.planFile, decision, m.now())
		if note != "" {
			sent += " " + ExpandReferences(ExpandImages(note, m.line.ImagesDir()), f.numberedItems, m.line.ShortQuotes)
		}
		m.line.Send(sent, typed)
		// With other plans under review, the Plan tab goes on to the first of them.
		if m.chosenPlan = ""; m.tab == "Plan" && len(f.plansUnderReview) <= 1 {
			m.tab = "Status"
		}
	case "/ready":
		m.handOverDraft(note, typed)
	case "/new-plan":
		m.tab, m.planListFocused = "Plan", false
		m.openNewDraft()
	case "/discard":
		nameFile := later.DraftIdeaNamePath(f.shownPlanFile)
		if fileExists(nameFile) && fileExists(f.shownPlanFile) {
			// Made from an idea, which goes back to the list rather than away.
			if f.ideasDir == "" {
				m.textBox = &TextBox{"Can't put the idea back yet", []string{"The session's repo isn't known yet; the draft is kept."}}
			} else {
				later.MoveToUnusedName(f.shownPlanFile, f.ideasDir, readTrimmed(nameFile))
				os.Remove(nameFile)
			}
		} else {
			os.Remove(f.shownPlanFile)
			os.Remove(nameFile)
		}
		m.unsavedNewDraft, m.chosenPlan = "", ""
		m.selected, m.scroll, m.scrollToSelection = 0, 0, true
	case "/stash":
		if f.planDraftShown {
			m.stashDraft()
		} else {
			m.stashPlan(note, typed)
		}
	case "/drop":
		if f.caretIdeaFile != "" {
			later.DropIdea(f.caretIdeaFile)
		}
	case "/thoughts":
		m.toggleThoughts()
	case "/comments":
		m.toggleRounds()
	case "/dismiss":
		m.toggleReplyDismissed()
	case "/archive":
		m.toggleListArchived()
	case "/gdoc":
		m.rereadOrOpenGdoc(note)
	case "/gdoc-mode":
		if err := gdoc.SetMode(m.gdocShown(), note); err != nil {
			m.textBox = &TextBox{"Couldn't change the Doc's mode", []string{err.Error()}}
		}
	case "/gdoc-comments":
		m.showGdocComments()
	case "/cd", "/rename":
		if _, isPi := m.agent.(*agents.PiProcess); isPi {
			m.line.Clear()
			m.piCdOrRename(command, strings.TrimSpace(strings.TrimPrefix(typed, command)))
			return
		}
		m.typeToClaude(typed)
	case "/new":
		if _, isClaude := m.agent.(*agents.ClaudeProcess); isClaude {
			m.typeToClaude("/clear")
		} else {
			m.typeToClaude("/new")
		}
	case "/sessions":
		m.openSessionPicker()
	case "/settings":
		m.openSettings()
	case "/sync-now":
		if !m.syncRunning {
			m.syncRunning = true
			m.runPitwall("sync")
		}
	case "/sync-timer", "/sync-settings":
		home, _ := os.UserHomeDir()
		sync := statesync.ReadStatus(state.Dir(), home)
		if command == "/sync-timer" {
			m.runPitwall("sync", "timer", onOff(!sync.TimerOn))
		} else {
			m.runPitwall("sync", "settings", onOff(!sync.SettingsShared))
		}
	case "/agent claude", "/agent kimi", "/agent pi":
		m.line.Clear()
		to := agentSwitch{agent: strings.TrimPrefix(command, "/agent ")}
		if slices.Contains(strings.Fields(typed), "--resume") {
			to.resumeSessionID = ResumeLastSession
		}
		m.askToSwitchAgent(to)
		return
	default:
		m.tab = map[string]string{"/replies": "Replies", "/plan": "Plan", "/artifacts": "Artifacts", "/changes": "Changes", "/later": "Later", "/claude": "Claude"}[command]
		if m.tab == "" {
			m.tab = "Status"
		}
		m.selected, m.scroll, m.scrollToSelection = 0, 0, true
	}
	m.line.Clear()
}

func readTrimmed(file string) string {
	text, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(text))
}

// decidePlan moves the plan under review, its rounds and the thoughts it was made from to where a
// decided plan is kept, numbered so that no decided plan replaces another; and touches it, as the
// newest decided. The comments on it not handed over yet go to the agent first.
// handOverDraft hands the draft shown to the agent to make a plan of. It is kept as the thoughts of
// that plan, as <session id>.plans/draft-<n>.thoughts, which the agent renames once it names the plan.
func (m *Model) handOverDraft(note, typed string) {
	f := &m.frame
	if !fileExists(f.shownPlanFile) {
		m.textBox = &TextBox{"The draft is empty", []string{"Write a thought in it first."}}
		return
	}
	number := plans.DraftNumber(f.shownPlanFile)
	beingWritten := filepath.Join(plans.PlansDir(m.path), fmt.Sprintf("draft-%d.md", number))
	thoughts := plans.ThoughtsFile(beingWritten)
	os.Remove(later.DraftIdeaNamePath(f.shownPlanFile))
	draft := f.shownPlanFile
	if os.MkdirAll(filepath.Dir(thoughts), 0o755) == nil && !fileExists(thoughts) && os.Rename(f.shownPlanFile, thoughts) == nil {
		draft = thoughts
	}
	sent := fmt.Sprintf("@draft %d ready: make a plan of it. The draft is %s.", number, draft)
	if note != "" {
		sent += " " + ExpandImages(note, m.line.ImagesDir())
	}
	m.line.Send(sent, typed)
	// The plan's page, showing the thoughts until the agent's plan takes their place.
	if draft == thoughts {
		m.chosenPlan = beingWritten
	}
	m.selected, m.scroll, m.scrollToSelection = 0, 0, true
}

// stashDraft puts the draft shown in the Later list, and shows it there.
func (m *Model) stashDraft() {
	f := &m.frame
	file := f.shownPlanFile
	nameFile := later.DraftIdeaNamePath(file)
	if f.ideasDir == "" {
		m.textBox = &TextBox{"Can't stash the draft", []string{"The session's repo isn't known yet."}}
		return
	}
	if !fileExists(file) {
		return
	}
	stashed, err := later.MoveToUnusedName(file, f.ideasDir, readTrimmed(nameFile))
	if err != nil {
		return
	}
	os.Remove(nameFile)
	m.tab, m.chosenPlan, m.ideaToShow = "Later", "", stashed
}

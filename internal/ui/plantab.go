package ui

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"pitwall/internal/artifacts"
	"pitwall/internal/gdoc"
	"pitwall/internal/later"
	"pitwall/internal/plans"
)

// newPlanEntry is the list of plans' first entry, which opens a new draft.
const newPlanEntry = "/dev/null/New plan"

// archivedPlansEntry is the Plan tab list's last entry, under which the archived plans are listed.
const archivedPlansEntry = "/dev/null/Archived plans"

// readPlanFiles works out which of the session's plans and drafts the list of plans holds and which
// one the Plan tab shows, and opens the draft shown, or the Later tab's ideas, in the editor.
func (m *Model) readPlanFiles(f *frame, planFiles []string) {
	planShown := m.tab == "Plan"
	if m.unsavedNewDraft != "" && (fileExists(m.unsavedNewDraft) || m.chosenPlan != m.unsavedNewDraft || !planShown || m.planListFocused) {
		// Left before anything was written in it: dropped, and its number not used up.
		if m.chosenPlan == m.unsavedNewDraft && !fileExists(m.unsavedNewDraft) {
			m.chosenPlan = newPlanEntry
		}
		m.unsavedNewDraft = ""
	}
	if m.unsavedNewDraft != "" {
		f.draftFiles = []string{m.unsavedNewDraft}
	}
	f.draftFiles = append(f.draftFiles, plans.SessionDraftFiles(m.path)...)
	f.planBeingWrittenEntries = plans.PlansBeingWritten(m.path)
	f.planListEntries = slices.Concat([]string{newPlanEntry}, f.draftFiles, f.planBeingWrittenEntries, planFiles)
	f.archivedPlanFiles = plans.ArchivedPlans(m.path)
	if len(f.archivedPlanFiles) > 0 {
		f.planListEntries = append(f.planListEntries, archivedPlansEntry)
		if m.archivedPlansShown {
			f.planListEntries = append(f.planListEntries, f.archivedPlanFiles...)
		}
	}
	switch {
	case slices.Contains(f.planListEntries, m.chosenPlan):
		f.shownPlanFile = m.chosenPlan
	case len(planFiles) > 0:
		f.shownPlanFile = planFiles[0]
	default:
		f.shownPlanFile = newPlanEntry
	}
	f.newPlanShown = planShown && f.shownPlanFile == newPlanEntry
	f.planDraftShown = planShown && slices.Contains(f.draftFiles, f.shownPlanFile)
	f.hasThoughts = planShown && (slices.Contains(planFiles, f.shownPlanFile) || slices.Contains(f.archivedPlanFiles, f.shownPlanFile)) && fileExists(plans.ThoughtsFile(f.shownPlanFile))
	if !f.hasThoughts || m.thoughtsShownFor != f.shownPlanFile {
		m.thoughtsShownFor = ""
	}
	switch {
	case m.tab == "Later" && f.ideasDir != "":
		if m.editor == nil || !m.editor.EditsIdeas() || m.editor.File != f.ideasDir {
			if m.ideaFolds == nil || m.ideaFolds.dir != f.ideasDir {
				m.ideaFolds = newIdeaFolds(f.ideasDir)
			}
			m.editor, m.ideaToShow = newIdeasEditor(f.ideasDir, m.ideaToShow, m.ideaFolds), ""
		} else {
			m.editor.ReadIfChanged()
		}
	case !f.planDraftShown:
		m.editor = nil
	case m.editor == nil || m.editor.File != f.shownPlanFile:
		m.editor = OpenDraftEditor(f.shownPlanFile)
	}
	// The draft's or the Later tab's: keys go to the text while it has the focus.
	f.editorShown = m.editor != nil
	if m.tab == "Later" && m.editor != nil && m.editor.EditsIdeas() {
		f.caretIdeaFile = m.editor.CaretIdeaFile()
	}
	f.planBeingWrittenShown = planShown && slices.Contains(f.planBeingWrittenEntries, f.shownPlanFile)
	f.shownTextFile = f.shownPlanFile
	if m.thoughtsShownFor != "" || f.planBeingWrittenShown {
		f.shownTextFile = plans.ThoughtsFile(f.shownPlanFile)
	}
	f.planExists = fileExists(f.shownTextFile)
}

// readPlanText is the text the Plan tab shows: the plan, the thoughts shown in its place, or a draft,
// else a word on what to do.
func (m *Model) readPlanText(f *frame) string {
	agentName := m.agent.AgentName()
	if f.shownPlanFile == archivedPlansEntry {
		return countPhrase(len(f.archivedPlanFiles), "plan") + " archived. → in the list shows them; Ctrl+X on one brings it back."
	}
	text := strings.ReplaceAll(NewPlanPrompt, "{agent}", agentName)
	if data, err := os.ReadFile(f.shownTextFile); err == nil {
		text = string(data)
	} else if f.planDraftShown {
		text = ""
	}
	if strings.TrimSpace(text) == "" && f.planDraftShown {
		return strings.ReplaceAll(EmptyDraftHint, "{agent}", agentName)
	}
	return text
}

// currentPlanEntry is the entry of the list of plans the keys act on: the one picked, else the one shown.
func (m *Model) currentPlanEntry() string {
	chosen := m.chosenPlan
	if m.tab == "Artifacts" {
		chosen = m.chosenArtifact
	}
	if slices.Contains(m.frame.planListEntries, chosen) {
		return chosen
	}
	return m.frame.shownPlanFile
}

// planListMarkAndName are what the list of plans shows for file: its state's mark and its name.
func planListMarkAndName(f *frame, file string) (string, string) {
	switch {
	case file == newPlanEntry:
		return "+", filepath.Base(newPlanEntry)
	case file == archivedArtifactsEntry && slices.Contains(f.planListEntries, f.archivedArtifactFiles[0]):
		return "▾", "Archived: " + strconv.Itoa(len(f.archivedArtifactFiles))
	case file == archivedArtifactsEntry:
		return "▸", "Archived: " + strconv.Itoa(len(f.archivedArtifactFiles))
	case file == archivedPlansEntry && slices.Contains(f.planListEntries, f.archivedPlanFiles[0]):
		return "▾", "Archived: " + strconv.Itoa(len(f.archivedPlanFiles))
	case file == archivedPlansEntry:
		return "▸", "Archived: " + strconv.Itoa(len(f.archivedPlanFiles))
	case slices.Contains(f.artifactFiles, file) && gdoc.IsDoc(file):
		if docState, err := gdoc.ReadState(file); err == nil && docState.TabTitle != "" && slices.Contains(f.planListEntries, gdocEntryPrefix+docState.ID) {
			return "G", strings.Repeat("  ", docState.TabDepth+1) + docState.TabTitle
		}
		return "G", artifacts.Title(file)
	case slices.Contains(f.artifactFiles, file):
		return "◆", artifacts.Title(file)
	case slices.Contains(f.archivedArtifactFiles, file) && gdoc.IsDoc(unarchivedPath(file)):
		return "G", artifacts.Title(file)
	case slices.Contains(f.archivedArtifactFiles, file):
		return "◇", artifacts.Title(file)
	case slices.Contains(f.draftFiles, file):
		return "✎", plans.DraftTitle(file)
	case slices.Contains(f.planBeingWrittenEntries, file):
		thoughts := plans.ThoughtsFile(file)
		if title := plans.Title(thoughts); title != filepath.Base(thoughts) {
			return "◌", title
		}
		return "◌", "Plan being written"
	}
	state, _ := plans.StateOf(file)
	return state.Mark, plans.Title(file)
}

// drawPlanList draws the list of plans from row top, each plan's name in full over as many rows as it
// needs, scrolled to keep the plan shown in the middle; and keeps which plan each row drawn stands for.
func (m *Model) drawPlanList(f *frame, top, listWidth, listHeight int) {
	type listRow struct{ file, text string }
	var rows []listRow
	var shownRows []int
	for _, file := range f.planListEntries {
		mark, name := planListMarkAndName(f, file)
		if id, ok := gdocOfEntry(file); ok {
			mark, name = m.gdocEntryMarkAndName(id)
		}
		parts := Wrap(name, max(listWidth-3, 8), "")
		if len(parts) == 0 {
			parts = []string{""}
		}
		for i, part := range parts {
			if i > 0 {
				mark = " "
			}
			if file == f.shownPlanFile {
				shownRows = append(shownRows, len(rows))
			}
			rows = append(rows, listRow{file, " " + mark + " " + part})
		}
	}
	first := 0
	if len(shownRows) > 0 {
		first = shownRows[0] + len(shownRows)/2 - listHeight/2
	}
	first = max(0, min(first, len(rows)-listHeight))
	selection := m.listSelection()
	for y, row := range rows[first:min(first+listHeight, len(rows))] {
		f.shownPlanListFiles = append(f.shownPlanListFiles, row.file)
		var attr Attr
		if slices.Contains(selection, row.file) && m.planListFocused {
			attr = Reverse
		}
		if row.file == f.shownPlanFile && !m.tabsFocused {
			attr = Bold
			if m.planListFocused {
				attr = Reverse
			}
		}
		f.screen.AddNStr(top+y, 0, leftJustify(row.text, listWidth), listWidth, attr)
	}
}

// planHeaderLine is the line above a plan or draft: what state it is in and what to do with it.
func (m *Model) planHeaderLine(f *frame, document string, requests []request) []HeaderRow {
	agentName := m.agent.AgentName()
	boldHeader := func(text string) []HeaderRow {
		return []HeaderRow{{{strings.Repeat(" ", LabelGutterWidth) + text, Bold}}}
	}
	switch {
	case f.planDraftShown:
		return boldHeader("Draft · Ctrl+A or /ready when the thoughts are ready")
	case m.thoughtsShownFor != "":
		return boldHeader("Thoughts the plan was made from · Ctrl+G back to the plan")
	case f.roundsShown:
		return boldHeader("Your comments, newest first · Ctrl+D shows the plan")
	case f.planBeingWrittenShown:
		return boldHeader(agentName + " is writing a plan from these thoughts; it shows here when it's ready")
	}
	planItems := slices.Clone(f.plan.SelectableLines)
	for _, quote := range m.line.ShortQuotes {
		planItems = append(planItems, quote)
	}
	if m.tab == "Artifacts" {
		return planHeaderRows(document, false, requests, planItems, m.artifactHeaderParts(f), UsableWidth(m.width)-1)
	}
	roundsParts := m.roundsHeaderParts(f)
	if roundsParts != nil {
		// Counted as answered or not there, not as open comments.
		requests = nil
	}
	shownUnderReview := f.planUnderReview && f.shownPlanFile == f.planFile
	if shownUnderReview && len(f.plansUnderReview) > 1 {
		roundsParts = append([]string{strconv.Itoa(len(f.plansUnderReview)) + " plans under review"}, roundsParts...)
	}
	return planHeaderRows(document, shownUnderReview, requests, planItems, roundsParts, UsableWidth(m.width)-1)
}

// planTitleState is what goes before the plan's title: the state of the plan, or of the text shown in its place.
func (m *Model) planTitleState(f *frame) string {
	switch {
	case f.planDraftShown:
		return "✎ Draft"
	case f.planBeingWrittenShown:
		return "◌ Plan being written from"
	case m.thoughtsShownFor != "":
		return "Thoughts"
	}
	state, _ := plans.StateOf(f.shownPlanFile)
	if plans.IsArchived(f.shownPlanFile) {
		return state.Mark + " " + state.Label + ", archived"
	}
	return state.Mark + " " + state.Label
}

// anySectionFolded is whether a section or a change of the document f shows is folded.
func (m *Model) anySectionFolded(f *frame) bool {
	return slices.ContainsFunc(f.plan.SelectableLines, func(item string) bool { return m.foldedSections[item] }) || len(m.foldedChanges) > 0
}

// setEveryTickedItemFolded folds every ticked item of the document shown to its first row, or opens them;
// /fold-ticked and /open-ticked.
func (m *Model) setEveryTickedItemFolded(folded bool) {
	for item := range m.frame.tickedItems {
		if folded {
			delete(m.openedTickedItems, item)
		} else {
			m.openedTickedItems[item] = true
		}
	}
	m.scrollToSelection = true
}

// setEverySectionFolded folds every section of the document shown but its title, and every change
// with them, or opens them all; Ctrl+O, /fold-all and /open-all.
func (m *Model) setEverySectionFolded(folded bool) {
	f := &m.frame
	items := f.plan.SelectableLines
	m.setEveryChangeFolded(folded)
	m.setEveryTickedItemFolded(folded)
	if folded {
		for _, heading := range f.plan.HeadingOf[min(1, len(f.plan.HeadingOf)):] {
			if heading > 0 {
				m.foldedSections[items[heading]] = true
			}
		}
		if m.selected < len(f.plan.HeadingOf) && f.plan.HeadingOf[m.selected] >= 0 {
			m.selected = f.plan.HeadingOf[m.selected]
		}
	} else {
		for _, item := range items {
			delete(m.foldedSections, item)
		}
	}
	m.scrollToSelection = true
}

// moveIdeaToDraft makes the idea at the caret a new plan draft, which the Plan tab opens.
func (m *Model) moveIdeaToDraft() {
	if m.editor == nil || !m.editor.EditsIdeas() {
		return
	}
	idea := m.editor.CaretIdeaFile()
	if idea == "" || m.unstashPlan(idea) {
		return
	}
	draft := plans.NextSessionDraftFile(m.path)
	if moved, _ := later.MoveWithoutOverwriting(idea, draft); !moved {
		return
	}
	os.WriteFile(plans.LastDraftNumberFile(draft), []byte(strconv.Itoa(plans.DraftNumber(draft))+"\n"), 0o644)
	os.WriteFile(later.DraftIdeaNamePath(draft), []byte(filepath.Base(idea)+"\n"), 0o644)
	m.tab, m.planListFocused, m.chosenPlan = "Plan", false, draft
	m.selected, m.scroll, m.scrollToSelection = 0, 0, true
	m.selectingIn["Plan"] = false
}

// unarchivedPath is where an archived artifact was before archiving moved it into archive/, the
// directory that still holds its other files, a Google Doc's state among them.
func unarchivedPath(archived string) string {
	return filepath.Join(filepath.Dir(filepath.Dir(archived)), filepath.Base(archived))
}

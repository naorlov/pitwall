package ui

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"pitwall/internal/artifacts"
	"pitwall/internal/gdoc"
	"pitwall/internal/handover"
	"pitwall/internal/plans"
	"pitwall/internal/rounds"
	"pitwall/internal/state"
)

// archivedArtifactsEntry is the Artifacts tab list's last entry, under which the archived artifacts are listed.
const archivedArtifactsEntry = "/dev/null/Archived"

func (f *frame) hasArtifacts() bool { return len(f.artifactFiles)+len(f.archivedArtifactFiles) > 0 }

// readArtifactFiles keeps a version of each of the session's artifacts as it is now and hands the
// agent the next comment on each; in the Artifacts tab it puts them in the list beside the view, in
// place of the plans, and picks the one shown. Leaving an artifact never reviewed marks it reviewed as it
// was then, so that from then on its lines changed are marked until the user marks them reviewed.
func (m *Model) readArtifactFiles(f *frame) {
	f.artifactFiles, f.archivedArtifactFiles = artifacts.Files(m.path), artifacts.ArchivedFiles(m.path)
	for _, file := range f.artifactFiles {
		artifacts.KeepVersion(file, m.now())
	}
	handover.RecordAnswered(nil, f.artifactFiles, m.now())
	lookingAt := ""
	if m.tab == "Artifacts" {
		f.planListEntries = m.artifactListEntries(f.artifactFiles)
		if len(f.archivedArtifactFiles) > 0 {
			f.planListEntries = append(f.planListEntries, archivedArtifactsEntry)
			if m.archivedArtifactsShown {
				f.planListEntries = append(f.planListEntries, f.archivedArtifactFiles...)
			}
		}
		switch {
		case slices.Contains(f.planListEntries, m.chosenArtifact):
			f.shownPlanFile = m.chosenArtifact
		case len(f.planListEntries) > 0:
			f.shownPlanFile = f.planListEntries[0]
		default:
			f.shownPlanFile = ""
		}
		f.shownTextFile = f.shownPlanFile
		f.planExists = fileExists(f.shownPlanFile)
		f.artifactShown = f.planExists
		if f.artifactShown {
			lookingAt = f.shownPlanFile
			f.artifactRounds = rounds.ReadRoundsFile(artifacts.RoundsFile(f.shownPlanFile))
		}
	}
	if _, reviewed := artifacts.Reviewed(m.artifactLookedAt); m.artifactLookedAt != "" && m.artifactLookedAt != lookingAt && !reviewed {
		markArtifactReviewed(m.artifactLookedAt)
	}
	m.artifactLookedAt = lookingAt
	if m.gdocWatcher != nil {
		m.gdocWatcher.SetWatched(artifacts.Dir(m.path), lookingAt)
	}
	if m.artifactVersionsBackFile != lookingAt {
		m.artifactVersionsBackFile, m.artifactVersionsBack = lookingAt, 0
	}
}

// gdocEntryPrefix starts the Artifacts list's entry for a Google Doc of several tabs, before the Doc's id.
const gdocEntryPrefix = "/dev/null/gdoc/"

func gdocOfEntry(entry string) (string, bool) { return strings.CutPrefix(entry, gdocEntryPrefix) }

// artifactListEntries are the artifacts as the list shows them: a Google Doc of several tabs as one entry,
// where its first tab would be, its tabs after it when unfolded. A Doc whose tab is picked is unfolded.
func (m *Model) artifactListEntries(files []string) []string {
	var entries []string
	listed := map[string]bool{}
	for _, file := range files {
		docState, err := gdoc.ReadState(file)
		if err != nil {
			entries = append(entries, file)
			continue
		}
		tabs := gdoc.DocArtifacts(filepath.Dir(file), docState.ID)
		if len(tabs) < 2 {
			entries = append(entries, file)
			continue
		}
		if listed[docState.ID] {
			continue
		}
		listed[docState.ID] = true
		if slices.Contains(tabs, m.chosenArtifact) {
			if m.unfoldedGdocs == nil {
				m.unfoldedGdocs = map[string]bool{}
			}
			m.unfoldedGdocs[docState.ID] = true
		}
		entries = append(entries, gdocEntryPrefix+docState.ID)
		if m.unfoldedGdocs[docState.ID] {
			entries = append(entries, tabs...)
		}
	}
	return entries
}

// setGdocUnfolded shows or hides, in the list, the tabs of the Google Doc id.
func (m *Model) setGdocUnfolded(id string, unfolded bool) {
	if m.unfoldedGdocs == nil {
		m.unfoldedGdocs = map[string]bool{}
	}
	m.unfoldedGdocs[id] = unfolded
}

func (m *Model) openGdocFirstTab(id string) {
	if tabs := gdoc.DocArtifacts(artifacts.Dir(m.path), id); len(tabs) > 0 {
		m.chosenArtifact, m.planListFocused = tabs[0], false
		m.selected, m.scroll, m.scrollToSelection = 0, 0, true
	}
}

// gdocEntryMarkAndName are what the list shows for a Google Doc of several tabs: G, and the Doc's title
// with how many tabs it has, and whether any has lines changed since reviewed or failed to sync.
func (m *Model) gdocEntryMarkAndName(id string) (string, string) {
	tabs := gdoc.DocArtifacts(artifacts.Dir(m.path), id)
	if len(tabs) == 0 {
		return "G", "Google Doc"
	}
	docState, _ := gdoc.ReadState(tabs[0])
	fold := "▸ "
	if m.unfoldedGdocs[id] {
		fold = "▾ "
	}
	name := fold + docState.Title + " · " + strconv.Itoa(len(tabs)) + " tabs"
	changed, failed := false, false
	for _, tab := range tabs {
		text, _ := os.ReadFile(tab)
		if reviewed, ok := artifacts.Reviewed(tab); ok && reviewed != string(text) {
			changed = true
		}
		if tabState, err := gdoc.ReadState(tab); err == nil && tabState.Error != "" {
			failed = true
		}
	}
	if changed {
		name += " · changed"
	}
	if failed {
		name += " · not synced"
	}
	return "G", name
}

// artifactText is the text the Artifacts tab shows: the artifact, as it is or at the version stepped
// back to, else what the Archived row holds.
func (m *Model) artifactText(f *frame) string {
	if id, ok := gdocOfEntry(f.shownPlanFile); ok {
		tabs := gdoc.DocArtifacts(artifacts.Dir(m.path), id)
		if len(tabs) == 0 {
			return ""
		}
		docState, _ := gdoc.ReadState(tabs[0])
		return "The Google Doc “" + docState.Title + "”, in " + strconv.Itoa(len(tabs)) + " tabs. → in the list shows them; Enter opens the first."
	}
	if !f.artifactShown {
		return countPhrase(len(f.archivedArtifactFiles), "artifact") + " archived. → in the list shows them; Ctrl+X on one brings it back."
	}
	if versions := artifacts.Versions(f.shownPlanFile); m.artifactVersionsBack > 0 && m.artifactVersionsBack < len(versions) {
		return versions[len(versions)-1-m.artifactVersionsBack].Text
	}
	text, _ := os.ReadFile(f.shownPlanFile)
	return string(text)
}

func markArtifactReviewed(file string) {
	if text, err := os.ReadFile(file); err == nil {
		artifacts.MarkReviewed(file, string(text))
	}
}

// reviewSelectedArtifactHunk takes the changes of the hunk at the line selected, the changed lines next to
// it, into the artifact's reviewed text, which drops their marks, and selects the next hunk, else the one before.
func (m *Model) reviewSelectedArtifactHunk() {
	f := &m.frame
	selected := m.selectedPlanChange()
	reviewed, ok := artifacts.Reviewed(f.shownPlanFile)
	if selected == nil || !ok {
		return
	}
	hunks := f.planChanges.Hunks()
	at := slices.IndexFunc(hunks, func(hunk []rounds.LineChange) bool { return slices.Contains(hunk, *selected) })
	for _, change := range hunks[at] {
		reviewed = rounds.WithLineChangeApplied(reviewed, *f.document, change)
	}
	if artifacts.MarkReviewed(f.shownPlanFile, reviewed) != nil {
		return
	}
	next := at + 1
	if next >= len(hunks) {
		next = at - 1
	}
	if next >= 0 {
		m.pendingSelectedLine = cmp.Or(hunks[next][0].New, hunks[next][0].Old)
	}
}

// artifactChangesToReview is whether the artifact shown, as it is now, has lines changed since the user
// last marked it reviewed.
func (m *Model) artifactChangesToReview(f *frame) bool {
	return f.artifactShown && m.artifactVersionsBack == 0 && f.planChanges != nil && len(f.planChanges.Changes) > 0
}

// artifactChanges are the lines of the artifact shown changed since the user last marked it reviewed, or,
// at a version stepped back to, since the version before it; nil when there is nothing to compare.
func (m *Model) artifactChanges(f *frame) *rounds.Comparison {
	if !f.artifactShown || f.document == nil {
		return nil
	}
	before, ok := artifacts.Reviewed(f.shownPlanFile)
	if m.artifactVersionsBack > 0 {
		versions := artifacts.Versions(f.shownPlanFile)
		at := len(versions) - 1 - m.artifactVersionsBack
		ok = at > 0
		if ok {
			before = versions[at-1].Text
		}
	}
	if !ok {
		return nil
	}
	changes := comparePlans(before, *f.document)
	return &changes
}

// artifactHeaderParts are what the line above an artifact says: the version shown, whether it is
// archived, and how many lines changed since the user last marked it reviewed.
func (m *Model) artifactHeaderParts(f *frame) []string {
	if !f.artifactShown {
		return nil
	}
	var parts []string
	if m.artifactVersionsBack > 0 {
		versions := artifacts.Versions(f.shownPlanFile)
		at := len(versions) - 1 - m.artifactVersionsBack
		parts = append(parts, "Version "+strconv.Itoa(at+1)+" of "+strconv.Itoa(len(versions))+", "+versions[at].Time.Format("Jan 2 15:04"))
	}
	if artifacts.IsArchived(f.shownPlanFile) {
		parts = append(parts, "Archived")
	}
	parts = append(parts, gdocHeaderParts(f.shownPlanFile, m.now())...)
	if f.planChanges != nil && len(f.planChanges.Changes) > 0 {
		since := " since you last reviewed"
		if m.artifactVersionsBack > 0 {
			since = " from the version before"
		}
		parts = append(parts, countPhrase(len(f.planChanges.Changes), "line")+" changed"+since)
	}
	return parts
}

// stepArtifactVersionBack shows the artifact one version further back, and after the oldest, as it is now.
func (m *Model) stepArtifactVersionBack() {
	m.artifactVersionsBack++
	if m.artifactVersionsBack >= len(artifacts.Versions(m.frame.shownPlanFile)) {
		m.artifactVersionsBack = 0
	}
	m.selected, m.scroll, m.scrollToSelection = 0, 0, true
}

// queueArtifactComment keeps a comment on a line of the artifact shown, as it is now, to hand over in
// its turn to the session that owns the artifact, and says whether it did.
func (m *Model) queueArtifactComment(sent string) bool {
	f := &m.frame
	if !f.artifactShown || m.artifactVersionsBack > 0 || f.document == nil {
		return false
	}
	line := commentedLine(sent, selectablePlanLines(*f.document))
	if line == "" {
		return false
	}
	file := f.shownPlanFile
	// Typed here, it is this session's to answer, unless the session that owns the artifact still runs.
	owns, tookOver := handover.ClaimIfOwnerNotRunning(m.path, artifacts.OwnerFile(file), m.isRunning)
	answered := rounds.AnsweredNumbersIn(artifacts.AnsweredFile(file))
	_, err := rounds.UpdateRoundsFile(artifacts.RoundsFile(file), func(r *rounds.Rounds) bool {
		if tookOver {
			r.RequeueAnswering()
		}
		r.Queue(sent, line, *f.document, answered, m.now())
		return true
	})
	if err != nil {
		return false
	}
	owner := m.path
	if !owns {
		owner = state.StatusFile(state.Owner(artifacts.OwnerFile(file)))
	}
	handover.Comments(owner, m.now())
	return true
}

// toggleSelectedBox ticks or unticks the box of the artifact line selected, in its file. With several
// lines selected, it ticks every box among them, or unticks them all when all are ticked.
func (m *Model) toggleSelectedBox() {
	f := &m.frame
	boxes := m.selectedBoxes()
	allTicked := !slices.ContainsFunc(boxes, func(box string) bool { return !artifacts.IsTicked(box) })
	for _, box := range boxes {
		if artifacts.IsTicked(box) == allTicked {
			artifacts.ToggleBox(f.shownPlanFile, box)
		}
	}
}

// selectedBoxes are the selected artifact lines with a box, not those the agent removed.
func (m *Model) selectedBoxes() []string {
	f := &m.frame
	first, last, _ := m.selectedRange(f.selecting)
	var boxes []string
	for line := first; line <= last && line < len(f.plan.SelectableLines); line++ {
		if !f.plan.RemovedLines[line] && artifacts.IsCheckbox(f.plan.SelectableLines[line]) {
			boxes = append(boxes, f.plan.SelectableLines[line])
		}
	}
	return boxes
}

// canToggleSelectedBox is whether Space ticks a box: the artifact shown as it is now, a line selected
// with a box, and nothing typed.
func (m *Model) canToggleSelectedBox() bool {
	f := &m.frame
	return m.tab == "Artifacts" && f.artifactShown && m.artifactVersionsBack == 0 && f.selecting && m.line.Draft == "" &&
		len(m.selectedBoxes()) > 0
}

// toggleListArchived archives the artifacts or decided plans selected in the list beside the text, else
// the one picked, or brings archived ones back, and keeps the one picked picked.
func (m *Model) toggleListArchived() {
	picked := m.currentPlanEntry()
	entries := m.listSelection()
	if entries == nil {
		entries = []string{picked}
	}
	m.listSelectionAnchor = ""
	refused, movedSiblingTabs := false, false
	if m.tab == "Artifacts" {
		var expanded []string
		for _, entry := range entries {
			tabs := m.docTabs(entry)
			movedSiblingTabs = movedSiblingTabs || len(tabs) > 1 && fileExists(entry)
			for _, tab := range tabs {
				if !slices.Contains(expanded, tab) {
					expanded = append(expanded, tab)
				}
			}
		}
		if tabs := m.docTabs(picked); len(tabs) > 0 {
			picked = tabs[0]
		}
		entries = expanded
	}
	for _, entry := range entries {
		if !fileExists(entry) || m.tab == "Plan" && !plans.CanArchive(m.path, entry) {
			refused = refused || m.tab == "Plan" && entry != archivedPlansEntry
			continue
		}
		moved, err := plans.ToggleArchived(entry)
		if err != nil {
			continue
		}
		if entry == picked {
			m.pickListEntry(moved)
		}
		if plans.IsArchived(moved) {
			m.archivedArtifactsShown = m.archivedArtifactsShown || m.tab == "Artifacts"
			m.archivedPlansShown = m.archivedPlansShown || m.tab == "Plan"
		}
	}
	if refused {
		m.footerNote, m.footerNoteUntil = "only a decided plan can be archived", m.now().Add(footerNoteDuration)
	}
	if movedSiblingTabs {
		m.footerNote, m.footerNoteUntil = "a Doc's tabs are archived together", m.now().Add(footerNoteDuration)
	}
}

// docTabs are the artifacts archived or brought back with entry: a Google Doc's every tab on the same
// side of the archive as entry, since a tab archived alone would be recreated by the Doc's next sync;
// entry alone when it is no Doc's.
func (m *Model) docTabs(entry string) []string {
	dir := artifacts.Dir(m.path)
	id, isDocEntry := gdocOfEntry(entry)
	if !isDocEntry {
		docState, err := gdoc.ReadState(filepath.Join(dir, filepath.Base(entry)))
		if err != nil || docState.ID == "" {
			return []string{entry}
		}
		id = docState.ID
	}
	tabs := gdoc.DocArtifacts(dir, id)
	if artifacts.IsArchived(entry) {
		tabs = nil
		stateFiles, _ := filepath.Glob(filepath.Join(dir, "gdoc-*.gdoc"))
		for _, stateFile := range stateFiles {
			name := strings.TrimSuffix(filepath.Base(stateFile), ".gdoc") + ".md"
			if docState, err := gdoc.ReadState(filepath.Join(dir, name)); err == nil && docState.ID == id && fileExists(filepath.Join(dir, "archive", name)) {
				tabs = append(tabs, filepath.Join(dir, "archive", name))
			}
		}
	}
	if !isDocEntry && !slices.Contains(tabs, entry) {
		return []string{entry}
	}
	return tabs
}

// listSelection is the entries of the list beside the text selected with Shift+↑↓, from where the
// selection started to the entry picked; nil while none is.
func (m *Model) listSelection() []string {
	entries := m.frame.planListEntries
	from, to := indexOf(entries, m.listSelectionAnchor), indexOf(entries, m.currentPlanEntry())
	if m.listSelectionAnchor == "" || from < 0 || to < 0 || from == to {
		return nil
	}
	return entries[min(from, to) : max(from, to)+1]
}

// pickListEntry picks an entry of the list beside the view: a plan, or in the Artifacts tab an artifact.
func (m *Model) pickListEntry(entry string) {
	if m.tab == "Artifacts" {
		m.chosenArtifact = entry
	} else {
		m.chosenPlan = entry
	}
}

// listEntryReference names, in a request, the entry picked in the list beside the text: a plan or draft, an
// artifact, or a Google Doc of several tabs by the prefix its tab artifacts share, the name before `--`.
// None for an entry that is no file, such as New plan or Archived.
func (m *Model) listEntryReference() string {
	entry := m.currentPlanEntry()
	kind := "@plan "
	if m.tab == "Artifacts" {
		kind = "@artifact "
	}
	if id, ok := gdocOfEntry(entry); ok {
		tabs := gdoc.DocArtifacts(artifacts.Dir(m.path), id)
		if len(tabs) == 0 {
			return ""
		}
		doc, _, _ := strings.Cut(strings.TrimSuffix(filepath.Base(tabs[0]), ".md"), "--")
		return kind + doc
	}
	if entry == "" || strings.HasPrefix(entry, "/dev/null/") {
		return ""
	}
	name := strings.TrimSuffix(filepath.Base(entry), ".md")
	if filepath.Base(filepath.Dir(entry)) == "archive" {
		name = "archive/" + name
	}
	return kind + name
}

// wholeDocumentReference is what a request typed now is about when it is about a whole plan or artifact: the
// entry picked with the list focused, or the document shown when it has no line to select. Else none.
func (m *Model) wholeDocumentReference() string {
	f := &m.frame
	if m.tab != "Plan" && m.tab != "Artifacts" || !m.planListFocused && (len(f.plan.SelectableLines) > 0 || f.editorShown) {
		return ""
	}
	return m.listEntryReference()
}

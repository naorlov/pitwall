package ui

import (
	"cmp"
	"os"
	"slices"
	"strconv"

	"pitwall/internal/artifacts"
	"pitwall/internal/rounds"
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
		m.handOverArtifactComments(file)
	}
	lookingAt := ""
	if m.tab == "Artifacts" {
		f.planListEntries = slices.Clone(f.artifactFiles)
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
	if m.artifactVersionsBackFile != lookingAt {
		m.artifactVersionsBackFile, m.artifactVersionsBack = lookingAt, 0
	}
}

// artifactText is the text the Artifacts tab shows: the artifact, as it is or at the version stepped
// back to, else what the Archived row holds.
func (m *Model) artifactText(f *frame) string {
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

// handOverArtifactComments hands the agent the next comment on an artifact once it has marked the
// last one answered, keeping the artifact's text at each. Of the project's sessions, the one that owns
// the artifact does.
func (m *Model) handOverArtifactComments(file string) {
	roundsFile := artifacts.RoundsFile(file)
	r := rounds.ReadRoundsFile(roundsFile)
	if !slices.ContainsFunc(r.Rounds, func(round rounds.Round) bool { return !round.IsAnswered() }) {
		return
	}
	owns, tookOver := m.takeOverCommentsIfFree(artifacts.OwnerFile(file))
	text, err := os.ReadFile(file)
	if !owns || err != nil {
		return
	}
	answered, now := rounds.AnsweredNumbersIn(artifacts.AnsweredFile(file)), m.now()
	advance := func(r *rounds.Rounds) (*rounds.Round, bool) {
		if tookOver {
			r.RequeueAnswering()
		}
		return r.Advance(string(text), answered, now)
	}
	// Read every frame, the rounds are changed only once they need to be.
	if _, changed := advance(&r); !changed {
		return
	}
	var next *rounds.Round
	_, err = rounds.UpdateRoundsFile(roundsFile, func(r *rounds.Rounds) (changed bool) {
		next, changed = advance(r)
		return changed
	})
	if err == nil && next != nil {
		appendLine(m.line.Inbox, artifacts.Request(artifacts.Name(file), next.Number, next.Comment))
	}
}

// queueArtifactComment keeps a comment on a line of the artifact shown, as it is now, for the pane to
// hand over in its turn, and says whether it did.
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
	_, tookOver := m.takeOverCommentsIfFree(artifacts.OwnerFile(file))
	answered := rounds.AnsweredNumbersIn(artifacts.AnsweredFile(file))
	_, err := rounds.UpdateRoundsFile(artifacts.RoundsFile(file), func(r *rounds.Rounds) bool {
		if tookOver {
			r.RequeueAnswering()
		}
		r.Queue(sent, line, *f.document, answered, m.now())
		return true
	})
	return err == nil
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

// toggleArtifactArchived archives the artifact picked in the list, or brings an archived one back,
// and keeps it picked.
func (m *Model) toggleArtifactArchived() {
	entry := m.currentPlanEntry()
	if entry == archivedArtifactsEntry || !fileExists(entry) {
		return
	}
	if moved, err := artifacts.ToggleArchived(entry); err == nil {
		m.chosenArtifact = moved
		if artifacts.IsArchived(moved) {
			m.archivedArtifactsShown = true
		}
	}
}

// pickListEntry picks an entry of the list beside the view: a plan, or in the Artifacts tab an artifact.
func (m *Model) pickListEntry(entry string) {
	if m.tab == "Artifacts" {
		m.chosenArtifact = entry
	} else {
		m.chosenPlan = entry
	}
}

package ui

import (
	"cmp"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"pitwall/internal/plans"
	"pitwall/internal/rounds"
	"pitwall/internal/state"
)

// queuePlanComment keeps a comment on a line of the plan under review, as the Plan tab shows it, as a
// round for the pane to hand over in its turn, and says whether it did. From the view of what each
// comment changed, the plan is the latest.
func (m *Model) queuePlanComment(sent string) bool {
	if m.tab == "Artifacts" {
		return m.queueArtifactComment(sent)
	}
	f := &m.frame
	var shown string
	switch {
	case m.planUnderReviewShown(f) && f.document != nil:
		shown = *f.document
	case m.tab == "Plan" && f.roundsShown && f.planUnderReview && f.shownPlanFile == f.planFile:
		text, err := os.ReadFile(f.planFile)
		if err != nil {
			return false
		}
		shown = string(text)
	default:
		return false
	}
	// Not a line removed, which the plan view shows too.
	line := commentedLine(sent, selectablePlanLines(shown))
	if line == "" {
		return false
	}
	used := planCommentNumbersUsed(m.path, f.plansUnderReview)
	_, err := rounds.Update(f.planFile, func(r *rounds.Rounds) bool {
		r.Queue(sent, line, shown, used, m.now())
		return true
	})
	return err == nil
}

// planCommentNumbersUsed are the numbers the comments on the plans under review have had and the
// marks in their answered files, the session's first plan's included, which a new comment's must
// not be, so no mark answers it before its time.
func planCommentNumbersUsed(statusFile string, underReview []string) map[int]bool {
	used := rounds.AnsweredNumbersIn(plans.AnsweredFile(state.SessionFile(statusFile, "plan")))
	for _, file := range underReview {
		maps.Copy(used, rounds.AnsweredNumbersIn(plans.AnsweredFile(file)))
		for _, round := range rounds.Read(file).Rounds {
			used[round.Number] = true
		}
	}
	return used
}

// commentedLine is the plan line the first @N of a request names that is one of items, by its full text.
func commentedLine(sent string, items []string) string {
	for _, match := range expandedReferencePattern.FindAllStringSubmatch(sent, -1) {
		for _, item := range items {
			if match[2] == item || match[2] == plans.ShortQuote(item) {
				return item
			}
		}
	}
	return ""
}

// handOverPlanComments hands the agent the next comment on the plans under review, one at a time
// across them in the order they were written, once it has marked the last one answered; keeps each
// plan's text at each comment, and gives each plan's rounds.
func (m *Model) handOverPlanComments(planFiles []string) map[string]rounds.Rounds {
	found := map[string]rounds.Rounds{}
	texts := map[string]string{}
	answering := false
	for _, file := range planFiles {
		r := rounds.Read(file)
		text, err := os.ReadFile(file)
		if len(r.Rounds) > 0 && err == nil {
			texts[file] = string(text)
			answered, now := rounds.AnsweredNumbersIn(plans.AnsweredFile(file)), m.now()
			// Read every frame, the rounds are changed only once they need to be.
			if r.RecordAnswered(string(text), answered, now) {
				r, _ = rounds.Update(file, func(r *rounds.Rounds) bool { return r.RecordAnswered(string(text), answered, now) })
			}
			answering = answering || r.IsAnswering()
		}
		found[file] = r
	}
	next := ""
	for file := range texts {
		waiting := found[file].NextWaiting()
		if waiting != nil && (next == "" || waiting.Written.Before(found[next].NextWaiting().Written)) {
			next = file
		}
	}
	if answering || next == "" {
		return found
	}
	var round *rounds.Round
	r, err := rounds.Update(next, func(r *rounds.Rounds) bool {
		if !r.IsAnswering() {
			round = r.HandOverNext(texts[next], m.now())
		}
		return round != nil
	})
	if err == nil && round != nil {
		appendLine(m.line.Inbox, rounds.Request(plans.Name(next), *round))
		found[next] = r
	}
	return found
}

// handOverWaitingPlanComments hands the agent, at once, the comments on a plan under review it
// hasn't had yet: it is being decided, after which none is handed over.
func (m *Model) handOverWaitingPlanComments(planFile string) {
	text, err := os.ReadFile(planFile)
	if len(rounds.Read(planFile).Waiting()) == 0 || err != nil {
		return
	}
	now := m.now()
	var handedOver []rounds.Round
	rounds.Update(planFile, func(r *rounds.Rounds) bool {
		for i := range r.Rounds {
			if round := &r.Rounds[i]; round.Waiting() {
				planBefore := string(text)
				round.PlanBefore, round.HandedOver = &planBefore, now
				handedOver = append(handedOver, *round)
			}
		}
		return len(handedOver) > 0
	})
	for _, round := range handedOver {
		appendLine(m.line.Inbox, rounds.Request(plans.Name(planFile), round))
	}
}

// movePlan moves a plan under review to where a decided plan is kept, with its rounds, its
// answered marks and the session it belongs to, and touches it, as the newest decided.
// <session id>.plan.answered stays, as the session's other plans' numbers go on from it.
func movePlan(planFile, decided string) {
	os.Rename(planFile, decided)
	now := time.Now()
	os.Chtimes(decided, now, now)
	os.Rename(plans.RoundsFile(planFile), plans.RoundsFile(decided))
	if filepath.Ext(planFile) == ".md" {
		os.Rename(plans.AnsweredFile(planFile), plans.AnsweredFile(decided))
		os.Rename(plans.OwnerFile(planFile), plans.OwnerFile(decided))
	}
}

// selectablePlanLines are the lines of a plan as the plan view selects them, which a comment names.
func selectablePlanLines(text string) []string {
	return RenderPlan(text, nil, PlanRenderOptions{}).SelectableLines
}

var (
	comparisonsMutex sync.Mutex
	comparisons      = map[[2]string]rounds.Comparison{}
)

// comparePlans finds the lines added, removed and changed from one version of a plan to another.
// Each frame compares the same versions again, so the last comparisons are kept.
func comparePlans(old, new string) rounds.Comparison {
	comparisonsMutex.Lock()
	defer comparisonsMutex.Unlock()
	key := [2]string{old, new}
	if found, ok := comparisons[key]; ok {
		return found
	}
	if len(comparisons) > 100 {
		clear(comparisons)
	}
	comparisons[key] = rounds.CompareLines(selectablePlanLines(old), selectablePlanLines(new))
	return comparisons[key]
}

// planUnderReviewShown is whether the Plan tab shows the plan under review itself, rather than a
// draft, its thoughts, its rounds or a decided plan.
func (m *Model) planUnderReviewShown(f *frame) bool {
	return m.tab == "Plan" && f.planUnderReview && f.shownTextFile == f.planFile && !f.roundsShown
}

// readShownPlanRounds reads the comments on the plan the Plan tab shows, and lets go of its rounds
// view once that plan isn't shown.
func (m *Model) readShownPlanRounds(f *frame, planFiles []string) {
	switch {
	case m.tab != "Plan" || m.thoughtsShownFor != "":
	case f.planUnderReview && f.shownPlanFile == f.planFile:
		f.shownPlanRounds = f.planRounds
	case slices.Contains(planFiles, f.shownPlanFile):
		f.shownPlanRounds = rounds.Read(f.shownPlanFile)
	}
	if m.roundsShownFor != f.shownPlanFile || len(f.shownPlanRounds.Rounds) == 0 {
		m.roundsShownFor = ""
	}
	f.roundsShown = m.roundsShownFor != ""
}

// toggleRounds shows what each comment on the plan shown changed in its place, or the plan again:
// when it is the plan under review, as it is now, the lines changed since the version last read marked.
func (m *Model) toggleRounds() {
	if m.roundsShownFor == "" {
		m.roundsShownFor = m.frame.shownPlanFile
	} else {
		if m.roundsShownFor == m.frame.planFile {
			m.showLatestVersion()
		}
		m.roundsShownFor = ""
	}
	m.selected, m.scroll, m.scrollToSelection = 0, 0, true
}

// readingOlderVersion is whether the Plan tab holds a version of the plan under review, while a line
// is typed, that the agent has changed since.
func (m *Model) readingOlderVersion(f *frame) bool {
	if !m.planUnderReviewShown(f) || m.planText == nil {
		return false
	}
	text, err := os.ReadFile(f.planFile)
	return err == nil && string(text) != *m.planText
}

// showLatestVersion shows the plan under review as it is now, even while a line is typed, the first
// line changed since the reviewed version selected.
func (m *Model) showLatestVersion() {
	f := &m.frame
	text, err := os.ReadFile(f.planFile)
	if err != nil {
		return
	}
	latest := string(text)
	m.planText = &latest
	if r := rounds.Read(f.planFile); r.Reviewed != nil {
		for _, change := range comparePlans(r.Reviewed.Text, latest).Changes {
			if change.Kind != rounds.Removed {
				m.pendingSelectedLine = change.New
				break
			}
		}
	}
}

// planChangesSinceReviewed are the lines of the plan under review, as the Plan tab shows it, changed since the version the user reviewed; nil before their first comment on it.
func (m *Model) planChangesSinceReviewed(f *frame) *rounds.Comparison {
	reviewed := f.planRounds.Reviewed
	if !m.planUnderReviewShown(f) || f.document == nil || reviewed == nil {
		return nil
	}
	changes := comparePlans(reviewed.Text, *f.document)
	return &changes
}

func countPhrase(count int, noun string) string {
	if count != 1 {
		noun += "s"
	}
	return strconv.Itoa(count) + " " + noun
}

// roundsHeaderParts are what the header of the plan under review says of the comments on it: what
// they changed that isn't reviewed yet, and whether a newer version waits for the line being typed.
func (m *Model) roundsHeaderParts(f *frame) []string {
	r := f.planRounds
	if !m.planUnderReviewShown(f) {
		return nil
	}
	var waiting []string
	if m.readingOlderVersion(f) {
		waiting = []string{"Changed while you typed: send or clear the line"}
	}
	changes := m.planChangesSinceReviewed(f)
	if changes == nil || len(changes.Changes) == 0 {
		return waiting
	}
	comments := r.RoundsSince(r.Reviewed.Time)
	parts := []string{"Your " + countPhrase(len(comments), "comment") + " changed " + countPhrase(len(changes.Changes), "line")}
	if changes.IsRewrite() {
		parts[0] = "Rewritten after your comment"
		if len(comments) != 1 {
			parts[0] += "s"
		}
	}
	if (strings.HasPrefix(m.line.Draft, "/build") || strings.HasPrefix(m.line.Draft, "/approve")) && waiting == nil {
		parts = append(parts, "Enter builds this version")
	} else {
		parts = append(parts, "Ctrl+D shows what each comment changed")
	}
	return append(parts, waiting...)
}

// selectedPlanChange is the change of the line selected in the plan under review, if it is marked.
func (m *Model) selectedPlanChange() *rounds.LineChange {
	f := &m.frame
	if f.planChanges == nil || f.planChanges.IsRewrite() || !f.selecting || m.selected < 0 || m.selected >= len(f.plan.SelectableLines) {
		return nil
	}
	item, removed := f.plan.SelectableLines[m.selected], f.plan.RemovedLines[m.selected]
	for i, change := range f.planChanges.Changes {
		if removed && change.Kind == rounds.Removed && change.Old == item || !removed && change.Kind != rounds.Removed && change.New == item {
			return &f.planChanges.Changes[i]
		}
	}
	return nil
}

// changeToFold is the fold key of the change Shift+← folds on the line selected: a changed line's,
// or a removed line's run; "" on another line, or one whose change is folded already.
func (m *Model) changeToFold() string {
	change := m.selectedPlanChange()
	if change == nil || change.Kind == rounds.Added || m.foldedChanges[changeFoldKey(*change)] {
		return ""
	}
	return changeFoldKey(*change)
}

// selectedFoldedChangeKey is the fold key of the folded change on the line selected, if there is one.
func (m *Model) selectedFoldedChangeKey() string {
	f := &m.frame
	if after, ok := f.plan.FoldedRemovedRuns[m.selected]; ok && f.selecting {
		return changeFoldKey(rounds.LineChange{Kind: rounds.Removed, AfterLine: after})
	}
	if change := m.selectedPlanChange(); change != nil && m.foldedChanges[changeFoldKey(*change)] {
		return changeFoldKey(*change)
	}
	return ""
}

// foldChange folds the change on the line selected, which stays selected, on the folded run when
// it is a removed line's.
func (m *Model) foldChange(key string) {
	f := &m.frame
	m.foldedChanges[key] = true
	for m.selected > 0 && f.plan.RemovedLines[m.selected] && f.plan.RemovedLines[m.selected-1] {
		m.selected--
	}
	m.scrollToSelection = true
}

// setEveryChangeFolded folds every change in the plan under review, or opens them all when folded is false.
func (m *Model) setEveryChangeFolded(folded bool) {
	clear(m.foldedChanges)
	if changes := m.frame.planChanges; folded && changes != nil && !changes.IsRewrite() {
		for _, change := range changes.Changes {
			if change.Kind != rounds.Added {
				m.foldedChanges[changeFoldKey(change)] = true
			}
		}
	}
}

// reviewSelectedPlanLine takes the change of the line selected into the reviewed version, which
// drops its mark, and selects the next line marked, else the one before.
func (m *Model) reviewSelectedPlanLine() {
	f := &m.frame
	change := m.selectedPlanChange()
	if change == nil {
		return
	}
	r, err := rounds.Update(f.planFile, func(r *rounds.Rounds) bool {
		if r.Reviewed == nil {
			return false
		}
		r.Reviewed.Text = rounds.WithLineChangeApplied(r.Reviewed.Text, *f.document, *change)
		if left := comparePlans(r.Reviewed.Text, *f.document).Changes; len(left) == 0 {
			// The next comment's changes are counted afresh.
			r.Reviewed.Time = m.now()
		}
		return true
	})
	if err != nil || r.Reviewed == nil {
		return
	}
	changes := f.planChanges.Changes
	at := slices.IndexFunc(changes, func(c rounds.LineChange) bool { return c == *change })
	next := at + 1
	if next >= len(changes) {
		next = at - 1
	}
	if next >= 0 {
		m.pendingSelectedLine = cmp.Or(changes[next].New, changes[next].Old)
	}
}

// reviewAllPlanChanges makes the plan under review, as shown, the reviewed version: no line is marked.
func (m *Model) reviewAllPlanChanges() {
	f := &m.frame
	if f.document == nil {
		return
	}
	rounds.Update(f.planFile, func(r *rounds.Rounds) bool {
		if r.Reviewed == nil {
			return false
		}
		r.Reviewed = &rounds.PlanVersion{Text: *f.document, Time: m.now()}
		return true
	})
}

package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"pitwall/internal/handover"
	"pitwall/internal/later"
	"pitwall/internal/plans"
	"pitwall/internal/rounds"
	"pitwall/internal/state"
)

// stashPlan sets the plan under review aside in the Later list, as StashPlan does.
func (m *Model) stashPlan(note, typed string) {
	f := &m.frame
	if f.ideasDir == "" {
		m.textBox = &TextBox{"Can't stash the plan", []string{"The session's repo isn't known yet."}}
		return
	}
	if idea, sent, err := StashPlan(f.planFile, f.ideasDir, note); err == nil {
		m.tab, m.chosenPlan, m.ideaToShow = "Later", "", idea
		m.line.Send(sent, typed)
	}
}

// StashPlan sets the plan under review aside, whole, in the Later list in ideasDir: an idea naming
// it, whether its review was done and the note, with a folder beside it holding the plan, its thoughts
// and its rounds. It gives the idea's file and the request that tells the agent.
func StashPlan(planFile, ideasDir, note string) (idea, request string, err error) {
	text, err := os.ReadFile(planFile)
	if err != nil {
		return "", "", err
	}
	kind := "not reviewed"
	if planIsReviewed(planFile, string(text)) {
		kind = "reviewed"
	}
	ideaText := "Plan: " + plans.Title(planFile) + " · " + kind + "\n"
	if note != "" {
		ideaText += note + "\n"
	}
	if idea, err = later.AddIdea(ideasDir, ideaText); err != nil {
		return "", "", err
	}
	folder := later.StashedPlanDir(idea)
	if err := os.Mkdir(folder, 0o755); err != nil {
		return "", "", err
	}
	stashed := filepath.Join(folder, later.StashedPlanFile)
	os.Rename(planFile, stashed)
	os.Rename(plans.RoundsFile(planFile), plans.RoundsFile(stashed))
	if filepath.Ext(planFile) == ".md" {
		// Its comments are numbered afresh when it comes back, maybe under the same name.
		os.Remove(plans.AnsweredFile(planFile))
	}
	if thoughts := plans.ThoughtsFile(planFile); fileExists(thoughts) {
		os.Rename(thoughts, filepath.Join(folder, later.StashedThoughtsFile))
		os.Remove(later.DraftIdeaNamePath(thoughts))
	}
	return idea, fmt.Sprintf("The plan `%s` is set aside for later: stop work on it and don't implement it. It is in the Later list, at %s.", plans.Name(planFile), idea), nil
}

// planIsReviewed is whether every comment on the plan under review is answered, counting marks
// the pane hasn't taken yet, and no line is left changed since the reviewed version.
func planIsReviewed(planFile, planText string) bool {
	r := rounds.Read(planFile)
	answered := rounds.AnsweredNumbersIn(plans.AnsweredFile(planFile))
	for i := range r.Rounds {
		if round := &r.Rounds[i]; round.Answering() && answered[round.Number] {
			round.PlanAfter = &planText
		}
	}
	return r.AllAnswered() && r.Reviewed != nil && len(comparePlans(r.Reviewed.Text, planText).Changes) == 0
}

// unstashPlan makes the plan stashed as the idea a plan under review again, beside any others, its
// thoughts and comments with it; false when the idea isn't a stashed plan.
func (m *Model) unstashPlan(idea string) bool {
	f := &m.frame
	folder := later.StashedPlanDir(idea)
	stashed := filepath.Join(folder, later.StashedPlanFile)
	if !fileExists(stashed) {
		return false
	}
	planFile := plans.FreePlanFileFor(m.path, plans.Title(stashed))
	ideaText, _ := os.ReadFile(idea)
	firstLine, _, _ := strings.Cut(string(ideaText), "\n")
	r := rounds.Read(stashed)
	r.RenumberUnansweredForReview(planCommentNumbersUsed(m.path, f.plansUnderReview))
	if planText, err := os.ReadFile(stashed); err == nil && strings.HasSuffix(strings.TrimSpace(firstLine), "· reviewed") {
		r.Reviewed = &rounds.PlanVersion{Text: string(planText), Time: m.now()}
	}
	if os.MkdirAll(filepath.Dir(planFile), 0o755) != nil {
		return true
	}
	if thoughts := filepath.Join(folder, later.StashedThoughtsFile); fileExists(thoughts) {
		os.Rename(thoughts, plans.ThoughtsFile(planFile))
	}
	if len(r.Rounds) > 0 || r.Reviewed != nil {
		rounds.Update(planFile, func(kept *rounds.Rounds) bool {
			*kept = r
			return true
		})
	}
	os.Remove(plans.RoundsFile(stashed))
	if os.Rename(stashed, planFile) != nil {
		return true
	}
	os.Remove(folder)
	os.Remove(idea)
	state.AppendRequest(m.line.Inbox, fmt.Sprintf("The plan `%s` is under review again, in %s: answer comments on it as usual, and don't implement it until it is approved.", plans.Name(planFile), planFile))
	handover.Comments(m.path, m.now())
	m.tab, m.planListFocused, m.chosenPlan = "Plan", false, planFile
	m.selected, m.scroll, m.scrollToSelection = 0, 0, true
	return true
}

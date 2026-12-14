// Package status reads a session's status file, as docs/status-format.md describes.
package status

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"
)

type Step struct {
	State    string
	Text     string
	Substeps []Step
	// Of a top-level step handed over to a subagent, its line ending ` → <name>`: the subagent's name.
	Subagent string
	// When the subagent last wrote its file, once ReadSubagentFiles found it; zero before.
	SubagentFileMtime time.Time
}

func (s Step) IsCurrent() bool { return s.State == ">" || s.State == "~" }

// IsHandedOver is whether the step belongs to a subagent, which keeps its state and substeps in a file of its own.
func (s Step) IsHandedOver() bool { return s.Subagent != "" }

type Question struct {
	Text    string
	Options []string
}

type Status struct {
	Goal []string
	// Each item under Waiting on you: a question at the start of its line, or an option, indented.
	WaitingOnYou []string
	Steps        []Step
	// Items under Waiting on you that only said nothing waits, left out of it.
	NothingWaitsLines []string
	// Lines under Waiting on you before its first `- ` item, which no question holds, so the pane can't show them.
	WaitingOnYouLinesBeforeFirstItem []string
}

var (
	stepPattern = regexp.MustCompile(`^(\s*)- \[([x>~ ])\] (.*)$`)
	// The end of a top-level step handed over to a subagent: ` → <name>`, the name fit for a file name.
	handedOverPattern = regexp.MustCompile(`\S\s+→\s+([A-Za-z0-9][A-Za-z0-9._-]*)$`)
	// An item under Waiting on you that only says nothing waits, such as "Nothing at the moment",
	// which the rules say to leave out: it is no question, though agents write it.
	nothingWaitsPattern = regexp.MustCompile(`(?i)^(?:\(?(nothing|none|n/?a|no (questions?|blockers?|input|decisions?|action)( needed| required)?)` +
		`( (at the moment|right now|for now|yet|so far|currently|at this time|pending|needed|required|waiting|to do|from you))*\)?[.!]?|[-—–]+)$`)
)

// maxSubstepDepth is how many levels substeps nest under a top-level step; a deeper indent reads as the last.
const maxSubstepDepth = 3

func Parse(text string) Status {
	var status Status
	section := ""
	// The indents of the substeps a deeper one would go under, outermost first: each the last substep of the one before.
	var parentIndents []int
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		step := stepPattern.FindStringSubmatch(line)
		trimmed := strings.TrimLeftFunc(line, unicode.IsSpace)
		switch {
		case strings.HasPrefix(line, "#"):
			section = strings.ToLower(strings.TrimSpace(strings.TrimLeft(line, "# ")))
		case step != nil && section == "steps":
			added := Step{State: step[2], Text: step[3]}
			indent := indentColumns(step[1])
			if indent == 0 || len(status.Steps) == 0 {
				if handedOver := handedOverPattern.FindStringSubmatch(added.Text); handedOver != nil {
					added.Subagent = handedOver[1]
				}
				status.Steps = append(status.Steps, added)
				parentIndents = nil
				break
			}
			for len(parentIndents) > 0 && parentIndents[len(parentIndents)-1] >= indent {
				parentIndents = parentIndents[:len(parentIndents)-1]
			}
			parentIndents = parentIndents[:min(len(parentIndents), maxSubstepDepth-1)]
			parent := &status.Steps[len(status.Steps)-1]
			for range parentIndents {
				parent = &parent.Substeps[len(parent.Substeps)-1]
			}
			parent.Substeps = append(parent.Substeps, added)
			parentIndents = append(parentIndents, indent)
		case section == "waiting on you" && strings.HasPrefix(trimmed, "- "):
			indent := ""
			if trimmed != line {
				indent = "  "
			}
			status.WaitingOnYou = append(status.WaitingOnYou, indent+trimmed[2:])
		case section == "waiting on you" && strings.TrimSpace(line) != "" && len(status.WaitingOnYou) > 0:
			// A line that is not an item, such as a wrapped question, continues the item above.
			status.WaitingOnYou[len(status.WaitingOnYou)-1] += " " + strings.TrimSpace(line)
		case section == "waiting on you" && strings.TrimSpace(line) != "" && !nothingWaitsPattern.MatchString(strings.TrimSpace(line)):
			status.WaitingOnYouLinesBeforeFirstItem = append(status.WaitingOnYouLinesBeforeFirstItem, strings.TrimSpace(line))
		case section == "goal" && strings.TrimSpace(line) != "":
			status.Goal = append(status.Goal, strings.TrimSpace(line))
		}
	}
	var questionsOnly []string
	dropping := false
	for _, item := range status.WaitingOnYou {
		if !isOption(item) {
			dropping = nothingWaitsPattern.MatchString(strings.TrimSpace(item))
			if dropping {
				status.NothingWaitsLines = append(status.NothingWaitsLines, strings.TrimSpace(item))
			}
		}
		if !dropping {
			questionsOnly = append(questionsOnly, item)
		}
	}
	status.WaitingOnYou = questionsOnly
	return status
}

// indentColumns is how many columns an indent spans, a tab to the next multiple of four, as in Markdown.
func indentColumns(indent string) int {
	width := 0
	for _, r := range indent {
		if r == '\t' {
			width += 4 - width%4
		} else {
			width++
		}
	}
	return width
}

func isOption(item string) bool {
	return item != "" && unicode.IsSpace(rune(item[0]))
}

// Questions are the Waiting on you questions, each with the options indented under it.
func (s Status) Questions() []Question {
	var found []Question
	for _, item := range s.WaitingOnYou {
		if isOption(item) && len(found) > 0 {
			found[len(found)-1].Options = append(found[len(found)-1].Options, strings.TrimSpace(item))
		} else {
			found = append(found, Question{Text: strings.TrimSpace(item)})
		}
	}
	return found
}

// CurrentSteps are the top-level steps marked [>] or [~] that the main agent owns: a step handed over
// to a subagent is the subagent's to be current in.
func (s Status) CurrentSteps() []Step {
	var current []Step
	for _, step := range s.Steps {
		if step.IsCurrent() && !step.IsHandedOver() {
			current = append(current, step)
		}
	}
	return current
}

func allSubstepsDone(step Step) bool {
	for _, sub := range step.Substeps {
		if sub.State != "x" {
			return false
		}
	}
	return len(step.Substeps) > 0
}

// isPlannedWithAllSubstepsDone is whether a [ ] step has substeps, all [x]: started, but not marked current.
func isPlannedWithAllSubstepsDone(step Step) bool { return step.State == " " && allSubstepsDone(step) }

// StepContradiction says how a step contradicts its substeps, or is empty.
func StepContradiction(step Step) string {
	if len(step.Substeps) == 0 {
		return ""
	}
	if isPlannedWithAllSubstepsDone(step) {
		return fmt.Sprintf("`%s` is started but not marked current: all its substeps are [x]", step.Text)
	}
	if step.State != "x" && allSubstepsDone(step) {
		return fmt.Sprintf("`%s` is not [x] although all its substeps are [x]", step.Text)
	}
	anyCurrent := false
	for _, sub := range step.Substeps {
		anyCurrent = anyCurrent || sub.IsCurrent()
	}
	if step.State == "x" && anyCurrent {
		return fmt.Sprintf("`%s` is [x] while a substep is still [>] or [~]", step.Text)
	}
	return ""
}

// Contradictions are what make the main agent's steps contradict themselves, one line each, at every
// level. A step handed over to a subagent takes its state from the subagent's file, so it is left to that
// file's own.
func (s Status) Contradictions() []string {
	var found []string
	if current := s.CurrentSteps(); len(current) > 1 {
		quoted := make([]string, len(current))
		for i, step := range current {
			quoted[i] = "`" + step.Text + "`"
		}
		found = append(found, fmt.Sprintf("%d top-level steps are [>] or [~]: %s", len(current), strings.Join(quoted, "; ")))
	}
	var check func(steps []Step)
	check = func(steps []Step) {
		for _, step := range steps {
			if step.IsHandedOver() {
				continue
			}
			if contradiction := StepContradiction(step); contradiction != "" {
				found = append(found, contradiction)
			}
			check(step.Substeps)
		}
	}
	check(s.Steps)
	return found
}

// WaitingOnYouFormatErrors are what keeps a question under Waiting on you from showing in the pane, one line each.
func (s Status) WaitingOnYouFormatErrors() []string {
	var found []string
	if len(s.WaitingOnYouLinesBeforeFirstItem) > 0 {
		found = append(found, fmt.Sprintf("text before the first `- ` item, which the pane drops: `%s`", strings.Join(s.WaitingOnYouLinesBeforeFirstItem, " ")))
	}
	if len(s.WaitingOnYou) > 0 && isOption(s.WaitingOnYou[0]) {
		found = append(found, "options with no `- ` question above them")
	}
	return found
}

// Progress is the top-level steps done out of the total, and the current step with its current
// substeps, each followed by its own.
func (s Status) Progress() string {
	done := 0
	for _, step := range s.Steps {
		if step.State == "x" {
			done++
		}
	}
	var current []string
	var addCurrent func(steps []Step)
	addCurrent = func(steps []Step) {
		for _, step := range steps {
			if step.IsCurrent() {
				current = append(current, step.Text)
				addCurrent(step.Substeps)
			}
		}
	}
	addCurrent(s.Steps)
	line := strings.Join(current, " › ")
	if line == "" {
		line = "no step in progress"
	}
	return fmt.Sprintf("%d/%d ◼ %s", done, len(s.Steps), line)
}

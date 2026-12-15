package status

import (
	"cmp"
	"strconv"
	"strings"
	"time"
)

type LineKind int

const (
	Blank LineKind = iota
	GoalLine
	WaitingHeading
	QuestionLine
	OptionLine
	PickedOptionLine
	StepLine
	FoldLine
	// Under a step handed over to a subagent, not yet done: the subagent's name.
	SubagentLine
)

var Marks = map[string]string{"x": "✓", ">": "▶", "~": "▷", " ": "○"}

// A Line is a line of the status as the pane shows it, before wrapping.
type Line struct {
	Kind LineKind
	// As drawn: its indent, its mark and its text.
	Text string
	// What an @N of it names, and what selects it; empty for a line that is no item. A subagent's
	// step's is StepItem's, so it isn't taken for a step of the same text elsewhere.
	Item string
	// Of a fold line, of each step of an opened fold, and of a step whose substeps fold: what opens or folds it.
	FoldKey    string
	MarginNote string
	// The step fold this line is in, the innermost; of a step whose substeps fold, its own.
	EnclosingStepFold string
	// Of a step that is started but not marked current: that warning, drawn after its text.
	NotMarkedCurrentNote string
	// Of a step whose substeps are folded: how many of them are done, drawn after its text, and the
	// keys that select the lines its fold hides.
	SubstepsDoneNote string
	HiddenKeys       []string
	// Of a step line: its state, and whether it is drawn as contradicting itself.
	State        string
	Contradicted bool
	// Of a subagent line: the subagent's name, and when it last wrote its file, zero if it hasn't.
	Subagent          string
	SubagentFileMtime time.Time
}

func (l Line) IsItem() bool { return l.Item != "" }

// Indent is the line's leading spaces.
func (l Line) Indent() string { return l.Text[:len(l.Text)-len(strings.TrimLeft(l.Text, " "))] }

type LayoutOptions struct {
	// The fold's width, so its line stays on one row.
	Width int
	// Folds opened, by the text of their first step.
	OpenedFolds map[string]bool
	// Steps whose substeps were folded (true) or opened (false) by hand, by StepFoldKey. A step not
	// here shows its substeps while it is current or contradicted, and folds them otherwise.
	StepFoldOverrides map[string]bool
	// By question, the option a request picked: shown in place of its options.
	PickedOptions map[string]string
}

const (
	foldSelectionPrefix = "\x00fold:"
	stepFoldPrefix      = "\x00step:"
)

// StepItem is the item of a step with text: the text itself for the session's own step, and for a
// subagent's the text and, after a NUL, the subagent's name.
func StepItem(text, subagent string) string {
	if subagent == "" {
		return text
	}
	return text + "\x00" + subagent
}

// ItemText is what an item says: its text without the subagent's name StepItem adds.
func ItemText(item string) string {
	text, _, _ := strings.Cut(item, "\x00")
	return text
}

// FoldSelectionKey is what selects a fold line: it is no item, so @N never names it.
func FoldSelectionKey(foldKey string) string { return foldSelectionPrefix + foldKey }

// StepFoldKey is what folds or opens the substeps of the step with item.
func StepFoldKey(item string) string { return stepFoldPrefix + item }

// IsStepFoldKey is whether key folds a step's substeps, not a run of finished steps.
func IsStepFoldKey(key string) bool { return strings.HasPrefix(key, stepFoldPrefix) }

// StepOfFold is the item of the step whose substeps the step fold key folds.
func StepOfFold(key string) string { return strings.TrimPrefix(key, stepFoldPrefix) }

// SelectionKey is what selects the line: its item, or a fold line's FoldSelectionKey; "" for neither.
func (l Line) SelectionKey() string {
	if l.Kind == FoldLine {
		return FoldSelectionKey(l.FoldKey)
	}
	return l.Item
}

// Layout is the status as the pane lays it out: the goal, the questions with their options, and the
// steps, finished runs folded unless opened, and a step's substeps shown while it is current or
// contradicted, at every level, unless folded or opened by hand. A step handed over to a subagent has a subagent line under it until it is done, and shows the
// subagent's steps as its substeps while it is current, each checked by the subagent's own rules.
func Layout(s Status, options LayoutOptions) []Line {
	var lines []Line
	if len(s.Goal) > 0 {
		goal := strings.Join(s.Goal, " ")
		lines = append(lines, Line{Kind: GoalLine, Text: goal, Item: goal}, Line{Kind: Blank})
	}
	if len(s.WaitingOnYou) > 0 {
		lines = append(lines, Line{Kind: WaitingHeading, Text: "? WAITING ON YOU"})
		var previousOptions []string
		for _, question := range s.Questions() {
			// A question with options stands apart from the next, so the options read as its own.
			if len(previousOptions) > 0 {
				lines = append(lines, Line{Kind: Blank})
			}
			previousOptions = question.Options
			lines = append(lines, Line{Kind: QuestionLine, Text: "• " + question.Text, Item: question.Text})
			if picked, ok := options.PickedOptions[question.Text]; ok {
				lines = append(lines, Line{Kind: PickedOptionLine, Text: "   " + picked, Item: question.Text + " › " + picked})
				continue
			}
			for _, option := range question.Options {
				lines = append(lines, Line{Kind: OptionLine, Text: "   ◦ " + option, Item: question.Text + " › " + option})
			}
		}
		lines = append(lines, Line{Kind: Blank})
	}
	// contradictionCheckFor(steps) tells whether a step of one agent's top-level steps contradicts its
	// substeps or is one of several current steps that agent owns.
	contradictionCheckFor := func(steps []Step) func(Step) bool {
		current := 0
		for _, step := range steps {
			if step.IsCurrent() && !step.IsHandedOver() {
				current++
			}
		}
		return func(step Step) bool {
			return !step.IsHandedOver() && (StepContradiction(step) != "" || (current > 1 && step.IsCurrent()))
		}
	}
	contradictsItsSubsteps := func(step Step) bool { return !step.IsHandedOver() && StepContradiction(step) != "" }
	var addSteps func(steps []Step, indent string, shortestFoldedRun int, contradicted func(Step) bool, subagent string)
	addSteps = func(steps []Step, indent string, shortestFoldedRun int, contradicted func(Step) bool, subagent string) {
		for index := 0; index < len(steps); index++ {
			run := 0
			for run < len(steps)-index && steps[index+run].State == "x" {
				run++
			}
			if run >= shortestFoldedRun {
				folded := steps[index : index+run-1]
				key := StepItem(folded[0].Text, subagent)
				if options.OpenedFolds[key] {
					// An opened fold has no line of its own; a click on any of its steps folds it again.
					for i, step := range folded {
						line := stepLine(step, indent, false, subagent)
						line.FoldKey = key
						if i == 0 {
							line.MarginNote = "▼"
						}
						lines = append(lines, line)
					}
				} else {
					texts := make([]string, len(folded))
					for i, step := range folded {
						texts[i] = step.Text
					}
					summary := []rune("✓ " + strconv.Itoa(len(folded)) + " done: " + strings.Join(texts, " · "))
					room := options.Width - 1 - len(indent)
					if len(summary) > room {
						summary = append(summary[:max(room-1, 0)], '…')
					}
					lines = append(lines, Line{Kind: FoldLine, Text: indent + string(summary), FoldKey: key, MarginNote: "▶"})
				}
				index += run - 1
			}
			step := steps[index]
			stepAt := len(lines)
			lines = append(lines, stepLine(step, indent, contradicted(step), subagent))
			if step.IsHandedOver() && step.State != "x" {
				lines = append(lines, Line{Kind: SubagentLine, Text: indent + "   " + step.Subagent, Subagent: step.Subagent, SubagentFileMtime: step.SubagentFileMtime})
			}
			if len(step.Substeps) == 0 {
				continue
			}
			substepsAt := len(lines)
			if step.IsHandedOver() {
				addSteps(step.Substeps, indent+"   ", 3, contradictionCheckFor(step.Substeps), step.Subagent)
			} else {
				addSteps(step.Substeps, indent+"   ", 3, contradictsItsSubsteps, subagent)
			}
			key := StepFoldKey(lines[stepAt].Item)
			lines[stepAt].FoldKey, lines[stepAt].EnclosingStepFold = key, key
			folded, byHand := options.StepFoldOverrides[key]
			if !byHand {
				folded = !step.IsCurrent() && !lines[stepAt].Contradicted && !holdsCurrentHandedOverStep(step.Substeps)
			}
			if !folded {
				for i := substepsAt; i < len(lines); i++ {
					lines[i].EnclosingStepFold = cmp.Or(lines[i].EnclosingStepFold, key)
				}
				continue
			}
			for _, hidden := range lines[substepsAt:] {
				if selection := hidden.SelectionKey(); selection != "" {
					lines[stepAt].HiddenKeys = append(lines[stepAt].HiddenKeys, selection)
				}
				lines[stepAt].HiddenKeys = append(lines[stepAt].HiddenKeys, hidden.HiddenKeys...)
			}
			done := 0
			for _, substep := range step.Substeps {
				if substep.State == "x" {
					done++
				}
			}
			lines = lines[:substepsAt]
			lines[stepAt].MarginNote = "▶"
			lines[stepAt].SubstepsDoneNote = " · " + strconv.Itoa(done) + " of " + strconv.Itoa(len(step.Substeps)) + " done"
		}
	}
	addSteps(s.Steps, "", 2, contradictionCheckFor(s.Steps), "")
	return lines
}

// holdsCurrentHandedOverStep is whether a step handed over to a subagent, at any level of steps, is
// current, so that a step grouping it stays open to show the subagent at work.
func holdsCurrentHandedOverStep(steps []Step) bool {
	for _, step := range steps {
		if step.IsHandedOver() && step.IsCurrent() || !step.IsHandedOver() && holdsCurrentHandedOverStep(step.Substeps) {
			return true
		}
	}
	return false
}

func stepLine(step Step, indent string, contradicted bool, subagent string) Line {
	mark := Marks[step.State]
	if contradicted {
		mark = "!"
	}
	line := Line{Kind: StepLine, Text: indent + mark + " " + step.Text, Item: StepItem(step.Text, subagent), State: step.State, Contradicted: contradicted}
	if contradicted && isPlannedWithAllSubstepsDone(step) {
		line.NotMarkedCurrentNote = " · started but not marked current"
	}
	return line
}

package status

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func lineWith(t *testing.T, lines []Line, text string) Line {
	t.Helper()
	for _, line := range lines {
		if strings.TrimSpace(line.Text) == text {
			return line
		}
	}
	t.Fatalf("no line %q in %v", text, lines)
	return Line{}
}

func TestACurrentStepsSubstepsFoldIntoItsLineWithHowManyAreDone(t *testing.T) {
	s := Parse("# Steps\n- [x] A\n- [>] C\n  - [x] s1\n  - [x] s2\n  - [x] s3\n  - [ ] next\n- [ ] D\n  - [ ] not shown\n")
	key := StepFoldKey("C")
	open := Layout(s, LayoutOptions{Width: 80})
	if step := lineWith(t, open, "▶ C"); step.FoldKey != key || step.EnclosingStepFold != key || step.MarginNote != "" || step.SubstepsDoneNote != "" {
		t.Fatalf("open step %+v", step)
	}
	if next := lineWith(t, open, "○ next"); next.EnclosingStepFold != key {
		t.Fatalf("substep %+v", next)
	}
	if d := lineWith(t, open, "○ D"); d.FoldKey != "" {
		t.Fatalf("a step that isn't current folds: %+v", d)
	}

	folded := Layout(s, LayoutOptions{Width: 80, FoldedSteps: map[string]bool{key: true}})
	var texts []string
	for _, line := range folded {
		texts = append(texts, strings.TrimSpace(line.Text))
	}
	if !slices.Equal(texts, []string{"✓ A", "▶ C", "○ D"}) {
		t.Fatalf("folded %q", texts)
	}
	step := lineWith(t, folded, "▶ C")
	if step.MarginNote != "▶" || step.SubstepsDoneNote != " · 3 of 4 done" || step.Item != "C" {
		t.Fatalf("folded step %+v", step)
	}
	if !slices.Equal(step.HiddenKeys, []string{FoldSelectionKey("s1"), "s3", "next"}) {
		t.Fatalf("hides %q", step.HiddenKeys)
	}
}

func TestAHandedOverStepFoldsTheSubagentsStepsAndTheSubagentsCurrentStepFoldsItsSubsteps(t *testing.T) {
	statusFile := writeStatusAndSubagentFiles(t, "# Steps\n- [>] Port → porter\n",
		map[string]string{"porter": "# Steps\n- [x] Harness\n- [>] Status tests\n  - [>] the clock\n- [ ] Changes tests\n"})
	text, _ := os.ReadFile(statusFile)
	s := Parse(string(text))
	s.ReadSubagentFiles(statusFile)
	port, tests := StepFoldKey("Port → porter"), StepFoldKey(StepItem("Status tests", "porter"))

	open := Layout(s, LayoutOptions{Width: 80})
	if clock := lineWith(t, open, "▶ the clock"); clock.EnclosingStepFold != tests {
		t.Fatalf("the subagent's substep is in %q", clock.EnclosingStepFold)
	}
	if harness := lineWith(t, open, "✓ Harness"); harness.EnclosingStepFold != port {
		t.Fatalf("the subagent's step is in %q", harness.EnclosingStepFold)
	}

	inner := Layout(s, LayoutOptions{Width: 80, FoldedSteps: map[string]bool{tests: true}})
	if step := lineWith(t, inner, "▶ Status tests"); step.SubstepsDoneNote != " · 0 of 1 done" {
		t.Fatalf("inner fold %+v", step)
	}

	outer := Layout(s, LayoutOptions{Width: 80, FoldedSteps: map[string]bool{port: true}})
	var texts []string
	for _, line := range outer {
		texts = append(texts, strings.TrimSpace(line.Text))
	}
	if !slices.Equal(texts, []string{"▶ Port → porter", "porter"}) {
		t.Fatalf("folded %q", texts)
	}
	if step := lineWith(t, outer, "▶ Port → porter"); step.SubstepsDoneNote != " · 1 of 3 done" {
		t.Fatalf("outer fold %+v", step)
	}
}

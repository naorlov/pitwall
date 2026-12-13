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
	if d := lineWith(t, open, "○ D"); d.FoldKey != StepFoldKey("D") || d.SubstepsDoneNote != " · 0 of 1 done" || d.MarginNote != "▶" {
		t.Fatalf("a step that isn't current isn't folded by default: %+v", d)
	}
	opened := Layout(s, LayoutOptions{Width: 80, StepFoldOverrides: map[string]bool{StepFoldKey("D"): false}})
	if line := lineWith(t, opened, "○ not shown"); line.EnclosingStepFold != StepFoldKey("D") {
		t.Fatalf("a step opened by hand doesn't show its substeps: %+v", line)
	}

	folded := Layout(s, LayoutOptions{Width: 80, StepFoldOverrides: map[string]bool{key: true}})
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

	inner := Layout(s, LayoutOptions{Width: 80, StepFoldOverrides: map[string]bool{tests: true}})
	if step := lineWith(t, inner, "▶ Status tests"); step.SubstepsDoneNote != " · 0 of 1 done" {
		t.Fatalf("inner fold %+v", step)
	}

	outer := Layout(s, LayoutOptions{Width: 80, StepFoldOverrides: map[string]bool{port: true}})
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

func TestEachSubstepLevelIsThreeColumnsInAndACurrentSubstepShowsItsSubsteps(t *testing.T) {
	s := Parse("# Steps\n- [>] Copy\n  - [x] list\n  - [~] each\n    - [x] photos\n    - [>] archive\n      - [ ] half\n  - [ ] check\n    - [ ] not shown\n- [ ] Delete\n")
	copying, each, archive := StepFoldKey("Copy"), StepFoldKey("each"), StepFoldKey("archive")
	var texts []string
	for _, line := range Layout(s, LayoutOptions{Width: 80}) {
		texts = append(texts, line.Text+" in "+StepOfFold(line.EnclosingStepFold))
	}
	if !slices.Equal(texts, []string{"▶ Copy in Copy", "   ✓ list in Copy", "   ▷ each in each", "      ✓ photos in each",
		"      ▶ archive in archive", "         ○ half in archive", "   ○ check in check", "○ Delete in "}) {
		t.Fatalf("laid out %q", texts)
	}
	open := Layout(s, LayoutOptions{Width: 80})
	for text, key := range map[string]string{"▶ Copy": copying, "▷ each": each, "▶ archive": archive, "○ check": StepFoldKey("check"), "○ Delete": ""} {
		if line := lineWith(t, open, text); line.FoldKey != key {
			t.Fatalf("%q folds by %q", text, line.FoldKey)
		}
	}
}

func TestAFoldedSubstepCountsItsSubstepsAndAnOuterFoldHidesTheInnerFoldsLines(t *testing.T) {
	s := Parse("# Steps\n- [>] Copy\n  - [x] list\n  - [~] each\n    - [x] photos\n    - [>] archive\n      - [ ] half\n- [ ] Delete\n")
	copying, each := StepFoldKey("Copy"), StepFoldKey("each")

	inner := Layout(s, LayoutOptions{Width: 80, StepFoldOverrides: map[string]bool{each: true}})
	var texts []string
	for _, line := range inner {
		texts = append(texts, strings.TrimSpace(line.Text))
	}
	if !slices.Equal(texts, []string{"▶ Copy", "✓ list", "▷ each", "○ Delete"}) {
		t.Fatalf("folded %q", texts)
	}
	if step := lineWith(t, inner, "▷ each"); step.SubstepsDoneNote != " · 1 of 2 done" || !slices.Equal(step.HiddenKeys, []string{"photos", "archive", "half"}) {
		t.Fatalf("inner fold %+v", step)
	}

	both := Layout(s, LayoutOptions{Width: 80, StepFoldOverrides: map[string]bool{copying: true, each: true}})
	if step := lineWith(t, both, "▶ Copy"); step.SubstepsDoneNote != " · 1 of 2 done" || !slices.Equal(step.HiddenKeys, []string{"list", "each", "photos", "archive", "half"}) {
		t.Fatalf("outer fold %+v", step)
	}
}

func TestAContradictedStepShowsItsSubstepsUntilFoldedAndOnlyAPlannedOneIsWarnedNotMarkedCurrent(t *testing.T) {
	s := Parse("# Steps\n- [>] Copy\n- [ ] Delete\n  - [x] list\n- [x] Clean\n  - [~] temp\n")
	open := Layout(s, LayoutOptions{Width: 80})
	for text, enclosing := range map[string]string{"✓ list": "Delete", "▷ temp": "Clean"} {
		if line := lineWith(t, open, text); line.EnclosingStepFold != StepFoldKey(enclosing) {
			t.Fatalf("%q isn't shown under %q: %+v", text, enclosing, line)
		}
	}
	if line := lineWith(t, open, "! Delete"); line.NotMarkedCurrentNote != " · started but not marked current" {
		t.Fatalf("%+v", line)
	}
	if line := lineWith(t, open, "! Clean"); line.NotMarkedCurrentNote != "" {
		t.Fatalf("a step [x] too early is no started step: %+v", line)
	}
	folded := Layout(s, LayoutOptions{Width: 80, StepFoldOverrides: map[string]bool{StepFoldKey("Delete"): true}})
	if line := lineWith(t, folded, "! Delete"); line.SubstepsDoneNote != " · 1 of 1 done" {
		t.Fatalf("a contradicted step doesn't fold by hand: %+v", line)
	}
	current := Parse("# Steps\n- [>] Copy\n  - [x] list\n")
	if found := current.Contradictions(); len(found) != 1 || found[0] != "`Copy` is not [x] although all its substeps are [x]" {
		t.Fatalf("a current step with every substep done: %v", found)
	}
	if line := lineWith(t, Layout(current, LayoutOptions{Width: 80}), "! Copy"); line.NotMarkedCurrentNote != "" {
		t.Fatalf("a current step is marked current: %+v", line)
	}
}

func TestASubstepIsCheckedForContradictionsAtEveryLevel(t *testing.T) {
	s := Parse("# Steps\n- [>] Copy\n  - [~] each\n    - [x] photos\n    - [~] archive\n      - [x] half\n  - [x] clean\n    - [>] temp\n")
	for _, text := range []string{"! archive", "! clean"} {
		if line := lineWith(t, Layout(s, LayoutOptions{Width: 80}), text); !line.Contradicted {
			t.Fatalf("%+v", line)
		}
	}
	if line := lineWith(t, Layout(s, LayoutOptions{Width: 80}), "▷ each"); line.Contradicted {
		t.Fatalf("%+v", line)
	}
	if got := s.Contradictions(); len(got) != 2 || !strings.HasPrefix(got[0], "`archive`") || !strings.HasPrefix(got[1], "`clean`") {
		t.Fatalf("contradictions %q", got)
	}
	if got := s.Progress(); got != "0/1 ◼ Copy › each › archive" {
		t.Fatalf("progress %q", got)
	}
}

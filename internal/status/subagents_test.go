package status

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeStatusAndSubagentFiles(t *testing.T, main string, subagents map[string]string) string {
	t.Helper()
	statusFile := filepath.Join(t.TempDir(), "s.md")
	if err := os.WriteFile(statusFile, []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, text := range subagents {
		path := SubagentFile(statusFile, name)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return statusFile
}

func TestAHandedOverStepTakesItsSubstepsAndStateFromItsSubagentsFile(t *testing.T) {
	statusFile := writeStatusAndSubagentFiles(t, "# Steps\n- [>] Mine\n- [ ] Port → porter\n- [ ] Review → reviewer\n- [>] Docs → writer\n  - [ ] mine, not the writer's\n- [ ] Unstarted → nobody\n",
		map[string]string{
			"porter":   "# Steps\n- [x] Harness\n- [>] Status tests\n  - [>] the clock\n- [ ] Changes tests\n",
			"reviewer": "# Steps\n- [x] Read\n- [x] Report\n",
			"writer":   "# Goal\nNo steps yet\n",
		})
	s := Parse(mustRead(t, statusFile))
	s.ReadSubagentFiles(statusFile)
	port, review, docs, unstarted := s.Steps[1], s.Steps[2], s.Steps[3], s.Steps[4]
	if port.State != ">" || len(port.Substeps) != 3 || port.Substeps[1].Substeps[0].Text != "the clock" || port.SubagentFileMtime.IsZero() {
		t.Errorf("the porter's step reads %+v", port)
	}
	if review.State != "x" {
		t.Errorf("a step whose subagent ticked all its steps is %q, not done", review.State)
	}
	if docs.State != ">" || docs.Substeps[0].Text != "mine, not the writer's" || docs.SubagentFileMtime.IsZero() {
		t.Errorf("a subagent file with no steps should leave the step as the main agent wrote it: %+v", docs)
	}
	if unstarted.State != " " || !unstarted.SubagentFileMtime.IsZero() {
		t.Errorf("a step whose subagent has no file reads %+v", unstarted)
	}
	if current := s.CurrentSteps(); len(current) != 1 || current[0].Text != "Mine" {
		t.Errorf("the main agent's current steps are %v", current)
	}
	if found := s.Contradictions(); len(found) != 0 {
		t.Errorf("handed-over steps current beside the main agent's own are no contradiction: %v", found)
	}
}

func TestASubagentsStepsAreCheckedForContradictionsSeparately(t *testing.T) {
	statusFile := writeStatusAndSubagentFiles(t, "# Steps\n- [>] Mine\n- [>] Port → porter\n",
		map[string]string{"porter": "# Steps\n- [>] Status tests\n- [~] Changes tests\n- [ ] Docs\n  - [x] README\n"})
	s := Parse(mustRead(t, statusFile))
	s.ReadSubagentFiles(statusFile)
	var drawn []string
	for _, line := range Layout(s, LayoutOptions{Width: 80}) {
		drawn = append(drawn, line.Text)
	}
	want := []string{"▶ Mine", "▶ Port → porter", "   porter", "   ! Status tests", "   ! Changes tests", "   ! Docs", "      ✓ README"}
	if strings.Join(drawn, "\n") != strings.Join(want, "\n") {
		t.Errorf("drawn as\n%s\nnot\n%s", strings.Join(drawn, "\n"), strings.Join(want, "\n"))
	}
	subagent := Parse(mustRead(t, SubagentFile(statusFile, "porter")))
	if found := subagent.Contradictions(); len(found) != 2 {
		t.Errorf("the subagent's own file should contradict itself twice: %v", found)
	}
}

func mustRead(t *testing.T, path string) string {
	t.Helper()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func TestASubagentMayNotStopWithAStepInProgressOrStepsThatContradictThemselves(t *testing.T) {
	reasons := Parse("# Steps\n- [x] Harness\n- [>] Status tests\n- [ ] Docs\n  - [x] README\n").SubagentStopReasons()
	want := []string{
		"`Docs` is started but not marked current: all its substeps are [x]",
		"`Status tests` is still [>]: tick it [x] if it is done, or mark it [~] with a substep saying why you stopped",
	}
	if strings.Join(reasons, "\n") != strings.Join(want, "\n") {
		t.Errorf("reasons:\n%s", strings.Join(reasons, "\n"))
	}
	if reasons := Parse("# Steps\n- [x] Harness\n- [~] Status tests\n  - [ ] Stopped: the fixtures are missing\n").SubagentStopReasons(); len(reasons) != 0 {
		t.Errorf("a paused step is how a subagent stops early: %v", reasons)
	}
}

func TestASubagentsStepsKeepTheirOwnNestingUnderTheHandedOverStep(t *testing.T) {
	statusFile := writeStatusAndSubagentFiles(t, "# Steps\n- [>] Port → porter\n",
		map[string]string{"porter": "# Steps\n- [>] Status tests\n  - [>] the clock\n    - [~] its zone\n      - [ ] summer time\n"})
	s := Parse(mustRead(t, statusFile))
	s.ReadSubagentFiles(statusFile)
	var texts []string
	for _, line := range Layout(s, LayoutOptions{Width: 80}) {
		texts = append(texts, line.Text)
	}
	if strings.Join(texts, "\n") != "▶ Port → porter\n   porter\n   ▶ Status tests\n      ▶ the clock\n         ▷ its zone\n            ○ summer time" {
		t.Fatalf("laid out\n%s", strings.Join(texts, "\n"))
	}
	if got := s.Progress(); got != "0/1 ◼ Port → porter › Status tests › the clock › its zone" {
		t.Fatalf("progress %q", got)
	}
}

func TestAStepHandedOverBelowTheTopLevelTakesItsSubstepsFromItsSubagentsFile(t *testing.T) {
	statusFile := writeStatusAndSubagentFiles(t, "# Steps\n- [>] Mine\n- [ ] Waiting on the photos\n  - [ ] Step 28 → photos\n  - [ ] Group\n    - [ ] Deepest → deep\n",
		map[string]string{
			"photos": "# Steps\n- [x] Copy\n- [>] Index\n",
			"deep":   "# Steps\n- [>] Only\n",
		})
	s := Parse(mustRead(t, statusFile))
	s.ReadSubagentFiles(statusFile)
	group := s.Steps[1]
	photos, deep := group.Substeps[0], group.Substeps[1].Substeps[0]
	if photos.Subagent != "photos" || photos.State != ">" || len(photos.Substeps) != 2 || photos.SubagentFileMtime.IsZero() {
		t.Errorf("the step handed over at the second level reads %+v", photos)
	}
	if deep.Subagent != "deep" || deep.State != ">" || len(deep.Substeps) != 1 {
		t.Errorf("the step handed over at the third level reads %+v", deep)
	}
	if found := s.Contradictions(); len(found) != 0 {
		t.Errorf("nested handed-over steps are no contradiction: %v", found)
	}
}

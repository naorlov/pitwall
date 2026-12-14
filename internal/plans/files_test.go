package plans

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
)

const plan = `# Plan

## Decision
Keep the plan apart from the status.

## Open questions
- [ ] Keep every approved plan?
- [x] Name of the file
`

func write(t *testing.T, file, text string, age time.Duration) {
	t.Helper()
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	if err := os.Chtimes(file, at, at); err != nil {
		t.Fatal(err)
	}
}

func TestDraftsAreFoundTheLastWrittenFirst(t *testing.T) {
	dir := t.TempDir()
	status := filepath.Join(dir, "s.md")
	write(t, filepath.Join(dir, "s.plan.draft.1"), "one\n", 3*time.Minute)
	write(t, filepath.Join(dir, "s.plan.draft.10"), "ten\n", 1*time.Minute)
	write(t, filepath.Join(dir, "s.plan.draft.2"), "two\n", 2*time.Minute)
	for _, other := range []string{"s.plan.draft.last", "s.plan.draft.2.idea", "t.plan.draft.3", "s.plan.thoughts"} {
		write(t, filepath.Join(dir, other), "x\n", 0)
	}
	want := []string{filepath.Join(dir, "s.plan.draft.10"), filepath.Join(dir, "s.plan.draft.2"), filepath.Join(dir, "s.plan.draft.1")}
	if got := SessionDraftFiles(status); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestADraftsNumberIsUsedUpByItsFirstWrite(t *testing.T) {
	dir := t.TempDir()
	status := filepath.Join(dir, "s.md")
	draft := NextSessionDraftFile(status)
	if draft != filepath.Join(dir, "s.plan.draft.1") {
		t.Fatalf("first draft %q", draft)
	}
	// Nothing written yet: the number is still free.
	if again := NextSessionDraftFile(status); again != draft {
		t.Errorf("unwritten draft's number taken: %q", again)
	}
	if err := SaveDraft(draft, []string{"First thought", "", "* an item"}); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(draft); string(text) != "First thought\n\n* an item\n" {
		t.Errorf("draft %q", text)
	}
	if text, _ := os.ReadFile(LastDraftNumberFile(draft)); string(text) != "1\n" {
		t.Errorf("counter %q", text)
	}
	if err := SaveDraft(draft, nil); err != nil {
		t.Fatal(err)
	}
	if exists(draft) {
		t.Error("an empty draft should have no file")
	}
	// Deleted, its number stays used.
	if next := NextSessionDraftFile(status); next != filepath.Join(dir, "s.plan.draft.2") {
		t.Errorf("next draft %q", next)
	}
}

func TestNextDraftFileSkipsNumbersInUse(t *testing.T) {
	dir := t.TempDir()
	counter := filepath.Join(dir, "s.plan.draft.last")
	pathFor := func(n int) string { return filepath.Join(dir, "s.plan.draft."+strconv.Itoa(n)) }
	write(t, filepath.Join(dir, "s.plan.draft.4"), "x\n", 0)
	for text, want := range map[string]string{"3\n": "s.plan.draft.5", "": "s.plan.draft.1", "junk": "s.plan.draft.1", " 7 ": "s.plan.draft.8"} {
		write(t, counter, text, 0)
		if got := NextDraftFile(counter, pathFor); got != filepath.Join(dir, want) {
			t.Errorf("counter %q: %q, want %q", text, got, want)
		}
	}
	os.Remove(counter)
	if got := NextDraftFile(counter, pathFor); got != filepath.Join(dir, "s.plan.draft.1") {
		t.Errorf("without a counter: %q", got)
	}
}

func TestDraftTitleIsItsHeadingElseItsNumber(t *testing.T) {
	dir := t.TempDir()
	titled, untitled := filepath.Join(dir, "s.plan.draft.2"), filepath.Join(dir, "s.plan.draft.3")
	write(t, titled, "# Cache\n\nAn idea\n", 0)
	write(t, untitled, "An idea\n", 0)
	for file, want := range map[string]string{titled: "Cache", untitled: "Draft 3", filepath.Join(dir, "s.plan.draft.12"): "Draft 12"} {
		if got := DraftTitle(file); got != want {
			t.Errorf("DraftTitle(%q) = %q, want %q", file, got, want)
		}
	}
}

func TestThoughtsFile(t *testing.T) {
	for plan, want := range map[string]string{
		"/d/s.plan":            "/d/s.plan.thoughts",
		"/d/s.plan.1.approved": "/d/s.plan.1.thoughts",
		"/d/s.plan.2.rejected": "/d/s.plan.2.thoughts",
	} {
		if got := ThoughtsFile(plan); got != want {
			t.Errorf("ThoughtsFile(%q) = %q, want %q", plan, got, want)
		}
	}
}

func TestSessionPlanFilesPutTheOneUnderReviewFirst(t *testing.T) {
	dir := t.TempDir()
	status := filepath.Join(dir, "s.md")
	write(t, filepath.Join(dir, "s.plan.1.approved"), plan, 2*time.Minute)
	write(t, filepath.Join(dir, "s.plan.1.rejected"), plan, 1*time.Minute)
	for _, other := range []string{"s.plan.thoughts", "s.plan.1.thoughts", "s.plan.draft.1", "t.plan.1.approved"} {
		write(t, filepath.Join(dir, other), plan, 0)
	}
	decided := []string{filepath.Join(dir, "s.plan.1.rejected"), filepath.Join(dir, "s.plan.1.approved")}
	if got := SessionPlanFiles(status); !reflect.DeepEqual(got, decided) {
		t.Errorf("without a plan under review: %q", got)
	}
	write(t, filepath.Join(dir, "s.plan"), plan, 5*time.Minute)
	if got := SessionPlanFiles(status); !reflect.DeepEqual(got, append([]string{filepath.Join(dir, "s.plan")}, decided...)) {
		t.Errorf("with one: %q", got)
	}
}

func TestDecidedPlanFilesAreNumbered(t *testing.T) {
	dir := t.TempDir()
	statusFile, planFile := filepath.Join(dir, "s.md"), filepath.Join(dir, "s.plan")
	if got := DecidedPlanFile(statusFile, planFile, "approved"); got != filepath.Join(dir, "s.plan.1.approved") {
		t.Errorf("first: %q", got)
	}
	write(t, filepath.Join(dir, "s.plan.1.approved"), plan, 0)
	if got := DecidedPlanFile(statusFile, planFile, "approved"); got != filepath.Join(dir, "s.plan.2.approved") {
		t.Errorf("second: %q", got)
	}
	if got := DecidedPlanFile(statusFile, planFile, "rejected"); got != filepath.Join(dir, "s.plan.1.rejected") {
		t.Errorf("rejected: %q", got)
	}
}

func TestTitleIsTheFirstHeadingElseTheFilesName(t *testing.T) {
	dir := t.TempDir()
	titled, untitled := filepath.Join(dir, "s.plan"), filepath.Join(dir, "s.plan.1.approved")
	write(t, titled, "Intro\n## First heading \n# Second\n", 0)
	write(t, untitled, "No heading\n", 0)
	for file, want := range map[string]string{titled: "First heading", untitled: "s.plan.1.approved", filepath.Join(dir, "missing.plan"): "missing.plan"} {
		if got := Title(file); got != want {
			t.Errorf("Title(%q) = %q, want %q", file, got, want)
		}
	}
}

func TestOpenQuestionCountCountsUncheckedItemsUnderOpenQuestions(t *testing.T) {
	if got := OpenQuestionCount(plan); got != 1 {
		t.Errorf("got %d", got)
	}
	text := "## Open Questions \n- [ ] one\n  * [ ] two\n- [x] done\n- [ ]no space\n## Next\n- [ ] elsewhere\n"
	if got := OpenQuestionCount(text); got != 2 {
		t.Errorf("got %d", got)
	}
}

func TestStateOf(t *testing.T) {
	for file, want := range map[string]State{"s.plan": {"●", "Under review"}, "s.plan.1.approved": {"✓", "Approved"}, "s.plan.2.rejected": {"✗", "Rejected"}} {
		if got, ok := StateOf(file); !ok || got != want {
			t.Errorf("StateOf(%q) = %v %v", file, got, ok)
		}
	}
	if _, ok := StateOf("s.plan.thoughts"); ok {
		t.Error("thoughts have no state")
	}
}

func TestAnArchivedPlanKeepsItsNumberAndWhatIsKeptBesideIt(t *testing.T) {
	project := t.TempDir()
	statusFile := filepath.Join(project, "s1", "status.md")
	plansDir := filepath.Join(project, "plans")
	if err := os.MkdirAll(plansDir, 0o755); err != nil {
		t.Fatal(err)
	}
	decided := filepath.Join(plansDir, "3-cache.approved.md")
	write(t, decided, plan, 0)
	write(t, filepath.Join(plansDir, "3-cache.approved.answered"), "1\n", 0)
	write(t, filepath.Join(plansDir, "3-cache.approved.thoughts"), "a cache\n", 0)
	if !CanArchive(statusFile, decided) || CanArchive(statusFile, filepath.Join(plansDir, "cache.md")) {
		t.Fatal("only a decided plan can be archived")
	}
	archived, err := ToggleArchived(decided)
	if err != nil || archived != filepath.Join(plansDir, "archive", "3-cache.approved.md") {
		t.Fatalf("archived to %q: %v", archived, err)
	}
	if got := SessionPlanFiles(statusFile); len(got) != 0 {
		t.Errorf("an archived plan is still listed: %q", got)
	}
	if got := PlansBeingWritten(statusFile); len(got) != 0 {
		t.Errorf("an archived plan's thoughts make it a plan being written: %q", got)
	}
	if got := ArchivedPlans(statusFile); !reflect.DeepEqual(got, []string{archived}) {
		t.Errorf("archived plans: %q", got)
	}
	if got := AnsweredFile(archived); got != filepath.Join(plansDir, "3-cache.approved.answered") {
		t.Errorf("what is kept beside it moved: %q", got)
	}
	if got := DecidedPlanFile(statusFile, filepath.Join(plansDir, "ui.md"), "approved"); got != filepath.Join(plansDir, "4-ui.approved.md") {
		t.Errorf("the next decided plan is %q, taking the archived one's number", got)
	}
	if got := FreePlanFileFor(statusFile, "Cache"); got != filepath.Join(plansDir, "cache-2.md") {
		t.Errorf("a new plan takes the archived one's name: %q", got)
	}
	if back, err := ToggleArchived(archived); err != nil || back != decided {
		t.Errorf("brought back to %q: %v", back, err)
	}
}

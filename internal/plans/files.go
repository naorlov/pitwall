package plans

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/state"
)

// State is what the list of plans marks a plan with, and the label before its name.
type State struct{ Mark, Label string }

// States are each plan's state, by its file's suffix: a plan under review is plans/<name>.md in its
// project, once decided plans/<n>-<name>.approved.md or .rejected.md. A session from before session
// folders kept its own: <session id>.plans/<name>.md, the older single-plan file <session id>.plan,
// and <session id>.plan.<n>.approved or .rejected once decided.
var States = map[string]State{
	".plan":     {"●", "Under review"},
	".md":       {"●", "Under review"},
	".approved": {"✓", "Approved"},
	".rejected": {"✗", "Rejected"},
}

func StateOf(file string) (State, bool) {
	if decision := decisionOf(file); decision != "" {
		return States["."+decision], true
	}
	state, ok := States[suffix(file)]
	return state, ok
}

// decisionOf is "approved" or "rejected" for a decided plan's file, "" for any other.
func decisionOf(file string) string {
	for _, decision := range []string{"approved", "rejected"} {
		if suffix(file) == "."+decision || strings.HasSuffix(filepath.Base(file), "."+decision+".md") {
			return decision
		}
	}
	return ""
}

// SessionPlanFiles are the plans the session's Plan tab lists: its own under review first, then
// the project's decided ones, from every session, the session's own first and each the last
// decided first; deciding a plan touches its file.
func SessionPlanFiles(statusFile string) []string {
	return append(PlansUnderReview(statusFile), decidedPlans(statusFile)...)
}

func decidedPlans(statusFile string) []string {
	if !state.InSessionFolder(statusFile) {
		return sessionFiles(statusFile, ".plan.", func(file string) bool { return decisionOf(file) != "" })
	}
	return decidedPlansIn(statusFile, PlansDir(statusFile))
}

// ArchivedPlans are the project's archived decided plans, in the order SessionPlanFiles has them.
func ArchivedPlans(statusFile string) []string {
	if !state.InSessionFolder(statusFile) {
		return nil
	}
	return decidedPlansIn(statusFile, ArchiveDir(statusFile))
}

func decidedPlansIn(statusFile, dir string) []string {
	named, _ := filepath.Glob(filepath.Join(dir, "*.md"))
	type decided struct {
		file string
		own  bool
		at   time.Time
	}
	var found []decided
	for _, file := range named {
		if info, err := os.Stat(file); err == nil && decisionOf(file) != "" {
			found = append(found, decided{file, state.Owner(OwnerFile(file)) == state.SessionIDOf(statusFile), info.ModTime()})
		}
	}
	slices.SortStableFunc(found, func(x, y decided) int {
		if x.own != y.own {
			if x.own {
				return -1
			}
			return 1
		}
		return y.at.Compare(x.at)
	})
	files := make([]string, len(found))
	for i, f := range found {
		files[i] = f.file
	}
	return files
}

// PlansDir is where plans are kept, each as <name>.md: the project's plans/, or a session's own
// <session id>.plans from before session folders.
func PlansDir(statusFile string) string {
	if project := state.ProjectDirOf(statusFile); project != "" {
		return filepath.Join(project, "plans")
	}
	return withSuffix(statusFile, ".plans")
}

// ArchiveDir is where archived decided plans are kept, the plans' archive/. What is kept beside an
// archived plan stays in the plans' directory.
func ArchiveDir(statusFile string) string { return filepath.Join(PlansDir(statusFile), "archive") }

func IsArchived(plan string) bool { return filepath.Base(filepath.Dir(plan)) == "archive" }

// ToggleArchived moves a plan or an artifact into its archive/, or back out of it, and gives where
// it is now.
func ToggleArchived(file string) (string, error) {
	moved := filepath.Join(filepath.Dir(file), "archive", filepath.Base(file))
	if IsArchived(file) {
		moved = unarchivedPath(file)
	}
	if exists(moved) {
		return file, os.ErrExist
	}
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		return file, err
	}
	return moved, os.Rename(file, moved)
}

// CanArchive is whether plan can be archived, or brought back: a decided plan in a project's plans.
func CanArchive(statusFile, plan string) bool {
	return state.InSessionFolder(statusFile) && decisionOf(plan) != "" && strings.HasSuffix(plan, ".md")
}

// unarchivedPath is the plan's path outside archive/, where its sidecars are kept; the plan itself when not archived.
func unarchivedPath(plan string) string {
	if IsArchived(plan) {
		return filepath.Join(filepath.Dir(filepath.Dir(plan)), filepath.Base(plan))
	}
	return plan
}

// OwnerFile names the session that wrote the plan, whose agent its comments go to: <name>.owner
// beside it.
func OwnerFile(plan string) string {
	if suffix(plan) == ".md" {
		return withSuffix(unarchivedPath(plan), ".owner")
	}
	return plan + ".owner"
}

// PlansUnderReview are the session's plans under review, by name: in the project's plans, those
// the session wrote, or that no running session owns, which a comment on it then claims. Before session folders, the older
// single-plan file <session id>.plan first, then those in the session's PlansDir.
func PlansUnderReview(statusFile string) []string {
	var files []string
	if legacyPlan := state.SessionFile(statusFile, "plan"); !state.InSessionFolder(statusFile) && exists(legacyPlan) {
		files = append(files, legacyPlan)
	}
	named, _ := filepath.Glob(filepath.Join(PlansDir(statusFile), "*.md"))
	slices.Sort(named)
	for _, file := range named {
		if owner := state.Owner(OwnerFile(file)); decisionOf(file) == "" && (owner == "" || owner == state.SessionIDOf(statusFile) || !agents.SessionRunning(owner)) {
			files = append(files, file)
		}
	}
	return files
}

// PlansBeingWritten are the plans a draft was handed over for and the agent hasn't written yet: each
// as the plan file its thoughts are kept beside, the file not there yet.
func PlansBeingWritten(statusFile string) []string {
	var files []string
	if legacyPlan := state.SessionFile(statusFile, "plan"); !state.InSessionFolder(statusFile) && !exists(legacyPlan) && exists(ThoughtsFile(legacyPlan)) {
		files = append(files, legacyPlan)
	}
	thoughts, _ := filepath.Glob(filepath.Join(PlansDir(statusFile), "*.thoughts"))
	slices.Sort(thoughts)
	for _, file := range thoughts {
		// A decided plan's thoughts stay here when the plan is archived.
		if plan := withSuffix(file, ".md"); !exists(plan) && !exists(filepath.Join(filepath.Dir(plan), "archive", filepath.Base(plan))) {
			files = append(files, plan)
		}
	}
	return files
}

// FreePlanFileFor is a file in PlansDir for a plan titled title that no plan under review, nor any
// thoughts kept for one, has: its title's words in lowercase, joined by -, numbered when taken. In a
// project, no decided plan nor artifact has its name either.
func FreePlanFileFor(statusFile, title string) string {
	name := NameFor(title)
	for n := 1; ; n++ {
		candidate := name
		if n > 1 {
			candidate = fmt.Sprintf("%s-%d", name, n)
		}
		file := filepath.Join(PlansDir(statusFile), candidate+".md")
		if !exists(file) && !exists(ThoughtsFile(file)) && !NameTakenInProject(statusFile, candidate) {
			return file
		}
	}
}

// NameFor is the name of a plan titled title: its title's words in lowercase, joined by -, at most
// 40 characters long.
func NameFor(title string) string {
	words := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	})
	name := cmp.Or(strings.Join(words, "-"), "plan")
	if len(name) > 40 {
		name = strings.TrimRight(name[:40], "-")
	}
	return name
}

// NameTakenInProject is whether a decided plan, archived or not, or an artifact of the session's project has name.
func NameTakenInProject(statusFile, name string) bool {
	project := state.ProjectDirOf(statusFile)
	if project == "" {
		return false
	}
	decided, _ := filepath.Glob(filepath.Join(PlansDir(statusFile), "*.md"))
	archived, _ := filepath.Glob(filepath.Join(ArchiveDir(statusFile), "*.md"))
	for _, file := range append(decided, archived...) {
		if decision := decisionOf(file); decision != "" && Name(file) == name {
			return true
		}
	}
	return exists(filepath.Join(project, "artifacts", name+".md")) || exists(filepath.Join(project, "artifacts", "archive", name+".md"))
}

// Name is how requests name a plan under review: its file's name without .md, or "plan" for
// <session id>.plan.
func Name(plan string) string {
	if suffix(plan) == ".plan" {
		return "plan"
	}
	name := strings.TrimSuffix(filepath.Base(plan), ".md")
	if decision := decisionOf(plan); decision != "" {
		name = strings.TrimSuffix(name, "."+decision)
		if number, rest, ok := strings.Cut(name, "-"); ok && number != "" && strings.Trim(number, "0123456789") == "" {
			name = rest
		}
	}
	return name
}

// AnsweredFile is where the agent marks a comment on a plan under review answered: <name>.answered
// beside it, or <session id>.plan.answered; and where those marks are kept beside a decided plan.
func AnsweredFile(plan string) string {
	if s := suffix(plan); s == ".md" || s == ".approved" || s == ".rejected" {
		return withSuffix(unarchivedPath(plan), ".answered")
	}
	return plan + ".answered"
}

// DecidedPlanFile is where a plan under review goes once decided ("approved" or "rejected"):
// plans/<n>-<name>.<decision>.md in its project, <n> the project's next number, so that no decided
// plan replaces another; before session folders, <session id>.plan.<n>.<decision> beside statusFile.
func DecidedPlanFile(statusFile, plan, decision string) string {
	if state.InSessionFolder(statusFile) {
		return filepath.Join(PlansDir(statusFile), fmt.Sprintf("%d-%s.%s.md", LastDecidedNumber(PlansDir(statusFile))+1, Name(plan), decision))
	}
	for n := 1; ; n++ {
		if file := state.SessionFile(statusFile, fmt.Sprintf("plan.%d.%s", n, decision)); !exists(file) {
			return file
		}
	}
}

// LastDecidedNumber is the highest number a decided plan in plansDir or its archive has, 0 with none.
func LastDecidedNumber(plansDir string) int {
	last := 0
	named, _ := filepath.Glob(filepath.Join(plansDir, "*.md"))
	archived, _ := filepath.Glob(filepath.Join(plansDir, "archive", "*.md"))
	named = append(named, archived...)
	for _, file := range named {
		if decisionOf(file) != "" {
			last = max(last, DecidedNumber(file))
		}
	}
	return last
}

// DecidedNumber is the number a decided plan's file starts with, <n>-; 0 if it has none.
func DecidedNumber(file string) int {
	number, _, _ := strings.Cut(filepath.Base(file), "-")
	n, _ := strconv.Atoi(number)
	return n
}

// Title is a plan's first heading, or its file's name when it has none.
func Title(file string) string {
	text, err := os.ReadFile(file)
	if err != nil {
		return filepath.Base(file)
	}
	for _, source := range SplitLines(string(text)) {
		if heading := HeadingPattern.FindStringSubmatch(source); heading != nil {
			return strip(heading[2])
		}
	}
	return filepath.Base(file)
}

// OpenQuestionCount is how many unchecked `- [ ]` items are under the plan's Open questions heading.
func OpenQuestionCount(text string) int {
	count, inSection := 0, false
	for _, source := range SplitLines(text) {
		if heading := HeadingPattern.FindStringSubmatch(source); heading != nil {
			inSection = strings.ToLower(strip(heading[2])) == "open questions"
		} else if inSection && OpenQuestionPattern.MatchString(source) {
			count++
		}
	}
	return count
}

// ThoughtsFile is where the draft a plan was made from is kept: <name>.thoughts beside a plan under
// review, <session id>.plan.thoughts, or .plan.<n>.thoughts beside a decided plan.
func ThoughtsFile(plan string) string {
	if s := suffix(plan); s == ".approved" || s == ".rejected" || s == ".md" {
		return withSuffix(unarchivedPath(plan), ".thoughts")
	}
	return plan + ".thoughts"
}

// RoundsFile is where the rounds of comments on a plan are kept: <name>.rounds.json beside a plan
// under review, <session id>.plan.rounds.json, or .plan.<n>.rounds.json beside a decided plan.
func RoundsFile(plan string) string {
	if s := suffix(plan); s == ".approved" || s == ".rejected" || s == ".md" {
		return withSuffix(unarchivedPath(plan), ".rounds.json")
	}
	return plan + ".rounds.json"
}

// DraftTitle is a draft's first heading, else Draft <n>.
func DraftTitle(file string) string {
	title := ""
	if exists(file) {
		title = Title(file)
	}
	if title != "" && title != filepath.Base(file) {
		return title
	}
	return fmt.Sprintf("Draft %d", DraftNumber(file))
}

// DraftNumber is the number a draft's name ends with; 0 if it ends with none.
func DraftNumber(file string) int {
	name := filepath.Base(file)
	digits := name[len(strings.TrimRight(name, "0123456789")):]
	number, _ := strconv.Atoi(digits)
	return number
}

// SessionDraftFiles are the session's drafts, the last written first.
func SessionDraftFiles(statusFile string) []string {
	return sessionFiles(statusFile, ".plan.draft.", func(file string) bool {
		number := strings.TrimPrefix(suffix(file), ".")
		return number != "" && strings.Trim(number, "0123456789") == ""
	})
}

// LastDraftNumberFile is where the last number handed out to a draft in draft's directory is kept,
// so none is used twice.
func LastDraftNumberFile(draft string) string {
	if strings.HasPrefix(filepath.Base(draft), "plan.draft.") {
		return filepath.Join(filepath.Dir(draft), "plan.draft.last")
	}
	name, _, _ := strings.Cut(filepath.Base(draft), ".plan.draft.")
	return filepath.Join(filepath.Dir(draft), name+".plan.draft.last")
}

// NextDraftFile is the next draft's file, pathForNumber of its number, past the last number counter
// handed out and any file there is.
func NextDraftFile(counter string, pathForNumber func(int) string) string {
	last := 0
	if text, err := os.ReadFile(counter); err == nil {
		if number, err := strconv.Atoi(cmp.Or(strip(string(text)), "0")); err == nil {
			last = number
		}
	}
	for n := last + 1; ; n++ {
		if file := pathForNumber(n); !exists(file) {
			return file
		}
	}
}

// NextSessionDraftFile is the session's next draft, <session id>.plan.draft.<n>.
func NextSessionDraftFile(statusFile string) string {
	return NextDraftFile(state.SessionFile(statusFile, "plan.draft.last"), func(n int) string {
		return state.SessionFile(statusFile, fmt.Sprintf("plan.draft.%d", n))
	})
}

// SaveDraft writes the draft's lines, or with none, deletes it; its first write also uses up its number.
func SaveDraft(draft string, lines []string) error {
	if !exists(draft) {
		if err := os.MkdirAll(filepath.Dir(draft), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(LastDraftNumberFile(draft), fmt.Appendf(nil, "%d\n", DraftNumber(draft)), 0o644); err != nil {
			return err
		}
	}
	if len(lines) > 0 {
		return os.WriteFile(draft, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
	}
	if err := os.Remove(draft); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// sessionFiles are the session's files named <infix>... in its folder, or <session id><infix>...
// beside a status file from before session folders, that keep, the last written first.
func sessionFiles(statusFile, infix string, keep func(string) bool) []string {
	prefix := strings.TrimSuffix(filepath.Base(statusFile), suffix(statusFile)) + infix
	if state.InSessionFolder(statusFile) {
		prefix = strings.TrimPrefix(infix, ".")
	}
	entries, _ := os.ReadDir(filepath.Dir(statusFile))
	type written struct {
		file string
		at   time.Time
	}
	var found []written
	for _, entry := range entries {
		file := filepath.Join(filepath.Dir(statusFile), entry.Name())
		if !strings.HasPrefix(entry.Name(), prefix) || !keep(file) {
			continue
		}
		if info, err := os.Stat(file); err == nil {
			found = append(found, written{file, info.ModTime()})
		}
	}
	slices.SortStableFunc(found, func(x, y written) int { return y.at.Compare(x.at) })
	files := make([]string, len(found))
	for i, f := range found {
		files[i] = f.file
	}
	return files
}

// suffix is a file's last extension as Python's Path.suffix has it: none for a name that starts
// with its only dot or ends with a dot.
func suffix(file string) string {
	name := filepath.Base(file)
	dot := strings.LastIndex(name, ".")
	if dot <= 0 || dot == len(name)-1 {
		return ""
	}
	return name[dot:]
}

func withSuffix(file, newSuffix string) string {
	return strings.TrimSuffix(file, suffix(file)) + newSuffix
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

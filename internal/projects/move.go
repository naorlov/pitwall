// Package projects moves what pitwall keeps under the state dir from one project to another: a
// session, with the plans and artifacts it wrote, or a whole project into another, as when its
// repo's origin changes, merging the two.
package projects

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"pitwall/internal/agents"
	"pitwall/internal/later"
	"pitwall/internal/plans"
	"pitwall/internal/state"
)

// Moves are the paths moved, by where each was.
type Moves map[string]string

// sidecars are what is kept beside a plan or an artifact under its name, as <name><suffix>.
var sidecars = []string{".owner", ".rounds.json", ".answered", ".thoughts", ".reviewed", ".seen", ".versions"}

// decidedPlanName is a decided plan's file: its number, name and decision.
var decidedPlanName = regexp.MustCompile(`^(\d+)-(.+)\.(approved|rejected)\.md$`)

// MoveSession moves the session whose status file this is into the project at toProjectDir, with
// the plans and artifacts it owns, and leaves a link where its folder was, so that paths to it still
// lead there. It gives the session's new status file.
func MoveSession(statusFile, toProjectDir string) (string, Moves, error) {
	if !state.InSessionFolder(statusFile) {
		return "", nil, errors.New("the session has no folder of its own yet: run pitwall migrate first")
	}
	id := state.SessionIDOf(statusFile)
	from, fromProject := filepath.Dir(statusFile), state.ProjectDirOf(statusFile)
	to := filepath.Join(toProjectDir, id)
	if fromProject == toProjectDir {
		return statusFile, Moves{}, nil
	}
	if _, err := os.Lstat(to); err == nil {
		return "", nil, fmt.Errorf("%s is there already", to)
	}
	if err := os.MkdirAll(toProjectDir, 0o755); err != nil {
		return "", nil, err
	}
	if err := os.Rename(from, to); err != nil {
		return "", nil, err
	}
	state.ForgetSessionDir(id)
	moves := Moves{from: to}
	if err := os.Symlink(to, from); err != nil {
		return "", moves, err
	}
	owned := func(ownerFile string) bool { return state.Owner(ownerFile) == id }
	err := errors.Join(movePlans(fromProject, toProjectDir, owned, moves), moveArtifacts(fromProject, toProjectDir, owned, moves))
	return filepath.Join(to, state.StatusFileName), moves, err
}

// MoveProject moves everything the project at fromDir keeps into the one at toDir, merging them: a
// plan, artifact or idea whose name is taken there gets -2, -3 and so on, and decided plans take the
// next numbers there, oldest first. Each session folder leaves a link where it was, and fromDir a
// moved-to file naming the project, which ProjectDir follows; ideas naming a moved path name it
// where it went.
func MoveProject(fromDir, toDir string) (Moves, error) {
	if fromDir == toDir {
		return nil, errors.New("a project can't move into itself")
	}
	if err := os.MkdirAll(toDir, 0o755); err != nil {
		return nil, err
	}
	moves := Moves{}
	errs := []error{moveSharedFiles(fromDir, toDir, moves)}
	entries, _ := os.ReadDir(fromDir)
	for _, entry := range entries {
		name := entry.Name()
		path := filepath.Join(fromDir, name)
		switch {
		case name == state.ProjectFile || name == state.MovedToFile:
			os.Remove(path)
		case isSessionFolder(path):
			destination := filepath.Join(toDir, name)
			if _, err := os.Lstat(destination); err == nil {
				errs = append(errs, fmt.Errorf("both projects have the session %s", name))
				continue
			}
			if err := os.Rename(path, destination); err != nil {
				errs = append(errs, err)
				continue
			}
			state.ForgetSessionDir(name)
			moves[path] = destination
			if target, err := filepath.EvalSymlinks(destination); err == nil {
				errs = append(errs, os.Symlink(target, path))
			}
		default:
			destination, err := moveAside(path, toDir)
			errs = append(errs, err)
			if err == nil {
				moves[path] = destination
			}
		}
	}
	errs = append(errs, os.WriteFile(filepath.Join(fromDir, state.MovedToFile), []byte(filepath.Base(toDir)+"\n"), 0o644))
	errs = append(errs, RewriteIdeas(filepath.Join(toDir, later.Directory), moves))
	return moves, errors.Join(errs...)
}

// moveSharedFiles moves the plans, artifacts and ideas of the project at fromDir into the one at
// toDir, and adds its record's checkouts to that one's.
func moveSharedFiles(fromDir, toDir string, moves Moves) error {
	all := func(string) bool { return true }
	errs := []error{movePlans(fromDir, toDir, all, moves), moveArtifacts(fromDir, toDir, all, moves),
		moveIdeas(filepath.Join(fromDir, later.Directory), filepath.Join(toDir, later.Directory), moves)}
	from, to := state.ReadProjectRecord(fromDir), state.ReadProjectRecord(toDir)
	if to.NamedFrom == "" {
		to.NamedFrom = from.NamedFrom
	}
	for host, checkouts := range from.Checkouts {
		for _, checkout := range checkouts {
			if !slices.Contains(to.Checkouts[host], checkout) {
				to.Checkouts[host] = append(to.Checkouts[host], checkout)
			}
		}
	}
	if from.NamedFrom != "" || len(from.Checkouts) > 0 {
		errs = append(errs, state.WriteProjectRecord(toDir, to))
	}
	return errors.Join(errs...)
}

// ApplyMovedTo moves what syncs between machines of the project at fromDir, which another machine
// moved into another, into the project its moved-to file names: the plans, artifacts and ideas this
// machine still has there, and its record's checkouts. Its session folders stay where they are.
func ApplyMovedTo(fromDir string) (Moves, error) {
	toDir := state.ProjectDirIn(filepath.Dir(fromDir), filepath.Base(fromDir))
	moves := Moves{}
	if toDir == fromDir {
		return moves, nil
	}
	hasShared := false
	for _, name := range []string{"plans", "artifacts", later.Directory, state.ProjectFile} {
		hasShared = hasShared || exists(filepath.Join(fromDir, name))
	}
	if !hasShared {
		return moves, nil
	}
	if err := os.MkdirAll(toDir, 0o755); err != nil {
		return moves, err
	}
	err := moveSharedFiles(fromDir, toDir, moves)
	if err == nil {
		os.Remove(filepath.Join(fromDir, state.ProjectFile))
	}
	return moves, errors.Join(err, RewriteIdeas(filepath.Join(toDir, later.Directory), moves))
}

// isSessionFolder is whether path is a session's folder, or the link a moved one left.
func isSessionFolder(path string) bool {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	return state.Exists(filepath.Join(path, state.StatusFileName))
}

// movePlans moves the plans in fromProject's plans/ whose owner file shouldMove accepts into toProject's,
// each with what is kept beside it; moving every plan, the rest of plans/ follows.
func movePlans(fromProject, toProject string, shouldMove func(ownerFile string) bool, moves Moves) error {
	fromDir, toDir := filepath.Join(fromProject, "plans"), filepath.Join(toProject, "plans")
	files, _ := filepath.Glob(filepath.Join(fromDir, "*.md"))
	archived, _ := filepath.Glob(filepath.Join(fromDir, "archive", "*.md"))
	var decided []string
	var errs []error
	for _, file := range append(files, archived...) {
		if !shouldMove(plans.OwnerFile(file)) {
			continue
		}
		if decidedPlanName.MatchString(filepath.Base(file)) {
			decided = append(decided, file)
			continue
		}
		if plans.IsArchived(file) {
			continue
		}
		name := freeName(toProject, strings.TrimSuffix(filepath.Base(file), ".md"))
		errs = append(errs, moveDocument(fromDir, strings.TrimSuffix(filepath.Base(file), ".md"), toDir, name, toDir, moves))
	}
	slices.SortFunc(decided, func(a, b string) int { return plans.DecidedNumber(a) - plans.DecidedNumber(b) })
	for _, file := range decided {
		parts := decidedPlanName.FindStringSubmatch(filepath.Base(file))
		name := freeName(toProject, parts[2])
		stem := strings.TrimSuffix(filepath.Base(file), ".md")
		newStem := strconv.Itoa(plans.LastDecidedNumber(toDir)+1) + "-" + name + "." + parts[3]
		if plans.IsArchived(file) {
			// What is kept beside an archived plan stays in plans/.
			errs = append(errs, moveFile(file, filepath.Join(toDir, "archive", newStem+".md"), moves), moveDocument(fromDir, stem, toDir, newStem, "", moves))
			continue
		}
		errs = append(errs, moveDocument(fromDir, stem, toDir, newStem, toDir, moves))
	}
	if shouldMove("") {
		errs = append(errs, moveRest(filepath.Join(fromDir, "archive"), filepath.Join(toDir, "archive"), moves), moveRest(fromDir, toDir, moves))
	}
	return errors.Join(errs...)
}

// moveArtifacts moves the artifacts in fromProject's artifacts/, archived or not, whose owner file
// shouldMove accepts into toProject's; moving every artifact, the rest of artifacts/ follows.
func moveArtifacts(fromProject, toProject string, shouldMove func(ownerFile string) bool, moves Moves) error {
	fromDir, toDir := filepath.Join(fromProject, "artifacts"), filepath.Join(toProject, "artifacts")
	var errs []error
	for _, archive := range []string{"", "archive"} {
		files, _ := filepath.Glob(filepath.Join(fromDir, archive, "*.md"))
		for _, file := range files {
			stem := strings.TrimSuffix(filepath.Base(file), ".md")
			if shouldMove(filepath.Join(fromDir, stem+".owner")) {
				// What is kept beside an archived artifact stays in artifacts/.
				if err := moveFile(file, filepath.Join(toDir, archive, freeName(toProject, stem)+".md"), moves); err != nil {
					errs = append(errs, err)
					continue
				}
				newStem := strings.TrimSuffix(filepath.Base(moves[file]), ".md")
				errs = append(errs, moveDocument(fromDir, stem, toDir, newStem, "", moves))
			}
		}
	}
	if shouldMove("") {
		errs = append(errs, moveRest(filepath.Join(fromDir, "archive"), filepath.Join(toDir, "archive"), moves), moveRest(fromDir, toDir, moves))
	}
	return errors.Join(errs...)
}

// moveDocument moves stem's sidecars from fromDir to toDir as newStem's, and its .md into mdDir
// unless that is "".
func moveDocument(fromDir, stem, toDir, newStem, mdDir string, moves Moves) error {
	var errs []error
	if mdDir != "" {
		errs = append(errs, moveFile(filepath.Join(fromDir, stem+".md"), filepath.Join(mdDir, newStem+".md"), moves))
	}
	for _, suffix := range sidecars {
		if source := filepath.Join(fromDir, stem+suffix); exists(source) {
			errs = append(errs, moveFile(source, filepath.Join(toDir, newStem+suffix), moves))
		}
	}
	return errors.Join(errs...)
}

// moveRest moves whatever is left in fromDir into toDir, under a name free there.
func moveRest(fromDir, toDir string, moves Moves) error {
	entries, _ := os.ReadDir(fromDir)
	var errs []error
	for _, entry := range entries {
		if entry.Name() == "archive" && entry.IsDir() {
			continue
		}
		destination, err := moveAside(filepath.Join(fromDir, entry.Name()), toDir)
		if err == nil {
			moves[filepath.Join(fromDir, entry.Name())] = destination
		}
		errs = append(errs, err)
	}
	err := errors.Join(errs...)
	if err == nil {
		os.Remove(filepath.Join(fromDir, "archive"))
		os.Remove(fromDir)
	}
	return err
}

// moveIdeas moves the Later list at fromDir into the one at toDir: each idea under its name, or
// -2, -3 and so on when that is taken, with the plan stashed as it beside it, and the dropped ones
// into dropped/.
func moveIdeas(fromDir, toDir string, moves Moves) error {
	entries, _ := os.ReadDir(fromDir)
	var errs []error
	for _, entry := range entries {
		name, path := entry.Name(), filepath.Join(fromDir, entry.Name())
		switch {
		case entry.IsDir() && name == later.DroppedDirectory:
			errs = append(errs, moveIdeas(path, filepath.Join(toDir, name), moves))
		case strings.HasSuffix(name, ".md"):
			stem := strings.TrimSuffix(name, ".md")
			newStem := freeStem(toDir, stem, ".md", ".plan")
			errs = append(errs, moveFile(path, filepath.Join(toDir, newStem+".md"), moves))
			if stashed := filepath.Join(fromDir, stem+".plan"); exists(stashed) {
				errs = append(errs, moveFile(stashed, filepath.Join(toDir, newStem+".plan"), moves))
			}
		}
	}
	errs = append(errs, moveRest(fromDir, toDir, moves))
	return errors.Join(errs...)
}

// RewriteIdeas makes each idea in the Later list at dir that names a path moved name it where it
// went: as written, or with the home as ~.
func RewriteIdeas(dir string, moves Moves) error {
	if len(moves) == 0 {
		return nil
	}
	var pairs []string
	olds := make([]string, 0, len(moves))
	for old := range moves {
		olds = append(olds, old)
	}
	// The longest first, so that a file moved is rewritten before the folder it was in.
	slices.SortFunc(olds, func(a, b string) int { return len(b) - len(a) })
	for _, old := range olds {
		pairs = append(pairs, old, moves[old])
		if tilde := state.TildePath(old); tilde != old {
			pairs = append(pairs, tilde, state.TildePath(moves[old]))
		}
	}
	replacer := strings.NewReplacer(pairs...)
	var errs []error
	filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".md") {
			return nil
		}
		text, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if rewritten := replacer.Replace(string(text)); rewritten != string(text) {
			errs = append(errs, os.WriteFile(path, []byte(rewritten), 0o644))
		}
		return nil
	})
	return errors.Join(errs...)
}

// freeName is name, or name-2, name-3 and so on, whichever no plan nor artifact of the project at
// projectDir has, nor anything kept beside one.
func freeName(projectDir, name string) string {
	plansDir, artifactsDir := filepath.Join(projectDir, "plans"), filepath.Join(projectDir, "artifacts")
	decided := map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(plansDir, "*.md"))
	archived, _ := filepath.Glob(filepath.Join(plansDir, "archive", "*.md"))
	for _, file := range append(files, archived...) {
		if parts := decidedPlanName.FindStringSubmatch(filepath.Base(file)); parts != nil {
			decided[parts[2]] = true
		}
	}
	taken := func(candidate string) bool {
		if decided[candidate] || exists(filepath.Join(artifactsDir, "archive", candidate+".md")) {
			return true
		}
		for _, suffix := range append([]string{".md"}, sidecars...) {
			if exists(filepath.Join(plansDir, candidate+suffix)) || exists(filepath.Join(artifactsDir, candidate+suffix)) {
				return true
			}
		}
		return false
	}
	candidate := name
	for n := 2; taken(candidate); n++ {
		candidate = name + "-" + strconv.Itoa(n)
	}
	return candidate
}

// freeStem is stem, or stem-2, stem-3 and so on, whichever dir has no file of with any of suffixes.
func freeStem(dir, stem string, suffixes ...string) string {
	candidate := stem
	for n := 2; slices.ContainsFunc(suffixes, func(suffix string) bool { return exists(filepath.Join(dir, candidate+suffix)) }); n++ {
		candidate = stem + "-" + strconv.Itoa(n)
	}
	return candidate
}

// moveAside moves path into dir under its name, or one with -2, -3 and so on before its extension
// when that is taken, and gives where it went.
func moveAside(path, dir string) (string, error) {
	name := filepath.Base(path)
	extension := filepath.Ext(name)
	if strings.HasPrefix(name, ".") && extension == name {
		extension = ""
	}
	destination := filepath.Join(dir, freeStem(dir, strings.TrimSuffix(name, extension), extension)+extension)
	return destination, moveFile(path, destination, nil)
}

func moveFile(source, destination string, moves Moves) error {
	if _, err := os.Lstat(destination); err == nil {
		return fmt.Errorf("%s is there already", destination)
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	if err := os.Rename(source, destination); err != nil {
		return err
	}
	if moves != nil {
		moves[source] = destination
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// scpLikeRemote is a remote written as host:path, as git@github.com:team/app.git.
var scpLikeRemote = regexp.MustCompile(`^[^/:\\]{2,}:`)

// ProjectNameFromArg is the name of the project arg names: a project's name, a remote's URL, or the path of a
// checkout, whose project the repo's origin names.
func ProjectNameFromArg(arg string) (string, error) {
	switch {
	case arg == "":
		return "", errors.New("no project named")
	case strings.Contains(arg, "://") || scpLikeRemote.MatchString(arg) && !strings.HasPrefix(arg, "~"):
		return state.ProjectNameOfRemote(arg), nil
	case !strings.ContainsAny(arg, `/\`) && arg != "." && arg != "..":
		return arg, nil
	}
	path, err := filepath.Abs(state.LocalPath(arg))
	if err != nil {
		return "", err
	}
	if !exists(path) {
		return "", fmt.Errorf("%s: no such checkout", arg)
	}
	name := state.ProjectName(path)
	if name == "" {
		return "", fmt.Errorf("%s: git couldn't say which repo it is in", arg)
	}
	return name, nil
}

// TellMovedSessions queues a request for the agent of each session moved out of the project at
// fromDir that still runs, saying where its files are now.
func TellMovedSessions(fromDir string, moves Moves) {
	for old, moved := range moves {
		statusFile := filepath.Join(moved, state.StatusFileName)
		if filepath.Dir(old) != fromDir || !state.Exists(statusFile) || !agents.SessionRunning(filepath.Base(moved)) {
			continue
		}
		request := fmt.Sprintf("The project %s moved into %s: this session's status file is now %s, and its project's plans, artifacts and Later list are in %s.%s Use the new paths from now on.",
			filepath.Base(fromDir), filepath.Base(filepath.Dir(moved)), statusFile, filepath.Dir(moved), MovedDocuments(moves))
		if inbox, err := os.OpenFile(state.SessionFile(statusFile, "inbox"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
			inbox.WriteString(request + "\n")
			inbox.Close()
		}
	}
}

// MovedDocuments says, for an agent, where each plan and artifact moved went.
func MovedDocuments(moves Moves) string {
	var moved []string
	for old, now := range moves {
		if kept := filepath.Base(filepath.Dir(old)); strings.HasSuffix(old, ".md") && (kept == "plans" || kept == "artifacts" || kept == "archive") {
			moved = append(moved, old+" is now "+now)
		}
	}
	if len(moved) == 0 {
		return ""
	}
	slices.Sort(moved)
	return " " + strings.Join(moved, "; ") + "."
}

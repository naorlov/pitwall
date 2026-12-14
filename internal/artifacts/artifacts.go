// Package artifacts keeps a project's artifacts: Markdown documents an agent edits in place as work
// goes on, in artifacts/<name>.md in the project, which the user reads, comments on and ticks off in
// the pane. Beside each, under its name, are the session that wrote it (.owner), the comments on it
// (.rounds.json), the ones the agent has answered (.answered), the text the user last looked at
// (.seen) and every version the pane has seen (.versions/). An archived artifact is moved to
// archive/; what is kept beside it stays where it was. A session from before session folders kept
// its own, in <session id>.artifacts/.
package artifacts

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"pitwall/internal/plans"
	"pitwall/internal/state"
)

var namePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// Dir is where the session's artifacts are kept: its project's artifacts/.
func Dir(statusFile string) string {
	if project := state.ProjectDirOf(statusFile); project != "" {
		return filepath.Join(project, "artifacts")
	}
	return state.SessionFile(statusFile, "artifacts")
}

func ArchiveDir(statusFile string) string { return filepath.Join(Dir(statusFile), "archive") }

// filesIn are the artifacts in dir, those of the session sessionID first, then the others, each the
// one changed last first. An artifact no session has claimed counts as the session's.
func filesIn(dir, sessionID string) []string {
	entries, _ := os.ReadDir(dir)
	type found struct {
		path    string
		own     bool
		modTime time.Time
	}
	var files []found
	for _, entry := range entries {
		name, isMarkdown := strings.CutSuffix(entry.Name(), ".md")
		if entry.IsDir() || !isMarkdown || !namePattern.MatchString(name) {
			continue
		}
		if info, err := entry.Info(); err == nil {
			path := filepath.Join(dir, entry.Name())
			owner := state.Owner(OwnerFile(path))
			files = append(files, found{path, owner == "" || owner == sessionID, info.ModTime()})
		}
	}
	slices.SortStableFunc(files, func(a, b found) int {
		if a.own != b.own {
			if a.own {
				return -1
			}
			return 1
		}
		return b.modTime.Compare(a.modTime)
	})
	paths := make([]string, len(files))
	for i, file := range files {
		paths[i] = file.path
	}
	return paths
}

// Files are the project's artifacts not archived, the session's own first, each the one changed last first.
func Files(statusFile string) []string {
	return filesIn(Dir(statusFile), state.SessionIDOf(statusFile))
}

// ArchivedFiles are the project's archived artifacts, in the order Files has them.
func ArchivedFiles(statusFile string) []string {
	return filesIn(ArchiveDir(statusFile), state.SessionIDOf(statusFile))
}

func IsArchived(file string) bool { return filepath.Base(filepath.Dir(file)) == "archive" }

// Name is an artifact's name: its file's, without .md.
func Name(file string) string { return strings.TrimSuffix(filepath.Base(file), ".md") }

// Title is an artifact's first heading, else its name.
func Title(file string) string {
	if title := plans.Title(file); title != filepath.Base(file) {
		return title
	}
	return Name(file)
}

// besideFile is a file kept beside the artifact, under its name, in the artifacts' directory even
// when the artifact is archived.
func besideFile(file, suffix string) string {
	dir := filepath.Dir(file)
	if IsArchived(file) {
		dir = filepath.Dir(dir)
	}
	return filepath.Join(dir, Name(file)+suffix)
}

func RoundsFile(file string) string   { return besideFile(file, ".rounds.json") }
func AnsweredFile(file string) string { return besideFile(file, ".answered") }
func ReviewedFile(file string) string { return besideFile(file, ".reviewed") }
func VersionsDir(file string) string  { return besideFile(file, ".versions") }

// OwnerFile names the session that wrote the artifact, whose agent its comments go to.
func OwnerFile(file string) string { return besideFile(file, ".owner") }

// ToggleArchived moves an artifact into the archive, or back out of it, and gives where it is now.
func ToggleArchived(file string) (string, error) { return plans.ToggleArchived(file) }

// Version is a text of an artifact and when the pane first saw it.
type Version struct {
	Time time.Time
	Text string
}

// Versions are the versions of an artifact the pane has kept, oldest first.
func Versions(file string) []Version {
	dir := VersionsDir(file)
	entries, _ := os.ReadDir(dir)
	var versions []Version
	for _, entry := range entries {
		stamp, ok := strings.CutSuffix(entry.Name(), ".md")
		nanos, err := strconv.ParseInt(stamp, 10, 64)
		if !ok || err != nil {
			continue
		}
		if text, err := os.ReadFile(filepath.Join(dir, entry.Name())); err == nil {
			versions = append(versions, Version{time.Unix(0, nanos), string(text)})
		}
	}
	slices.SortFunc(versions, func(a, b Version) int { return a.Time.Compare(b.Time) })
	return versions
}

type lastKeptStat struct {
	size    int64
	modTime time.Time
}

// The artifacts whose versions are kept as they are now, by path: the pane looks every frame.
var (
	lastKeptStats   = map[string]lastKeptStat{}
	lastKeptStatsMu sync.Mutex
)

// KeepVersion keeps the artifact's text as a version, unless it is the last kept already.
func KeepVersion(file string, now time.Time) {
	info, err := os.Stat(file)
	if err != nil {
		return
	}
	current := lastKeptStat{info.Size(), info.ModTime()}
	lastKeptStatsMu.Lock()
	kept, ok := lastKeptStats[file]
	lastKeptStatsMu.Unlock()
	if ok && kept == current {
		return
	}
	text, err := os.ReadFile(file)
	if err != nil {
		return
	}
	versions := Versions(file)
	if len(versions) == 0 || versions[len(versions)-1].Text != string(text) {
		dir := VersionsDir(file)
		os.MkdirAll(dir, 0o755)
		if os.WriteFile(filepath.Join(dir, strconv.FormatInt(now.UnixNano(), 10)+".md"), text, 0o644) != nil {
			return
		}
	}
	lastKeptStatsMu.Lock()
	lastKeptStats[file] = current
	lastKeptStatsMu.Unlock()
}

// Reviewed is the artifact's text as the user last marked it reviewed, and whether they have. Before
// marking took a key, leaving the artifact counted as reviewing it, kept in <name>.seen.
func Reviewed(file string) (string, bool) {
	text, err := os.ReadFile(ReviewedFile(file))
	if err != nil {
		text, err = os.ReadFile(besideFile(file, ".seen"))
	}
	return string(text), err == nil
}

func MarkReviewed(file, text string) error {
	return os.WriteFile(ReviewedFile(file), []byte(text), 0o644)
}

var checkboxPattern = regexp.MustCompile(`^(\s*[-*+] \[)([ xX])(\] )`)

// ToggleBox ticks the box of the list item item, an artifact line as the pane selects it, in the file, or
// unticks it, and says whether it found one.
func ToggleBox(file, item string) (bool, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return false, err
	}
	lines := strings.Split(string(data), "\n")
	// The item's own line, else the first line of an item whose text goes on over the next lines.
	for _, matches := range []func(start string) bool{
		func(start string) bool { return start == item },
		func(start string) bool { return strings.HasPrefix(item, start) },
	} {
		for i, line := range lines {
			box := checkboxPattern.FindStringSubmatchIndex(line)
			if box == nil || !matches(strings.TrimSpace(line)) {
				continue
			}
			mark := "x"
			if line[box[4]:box[5]] != " " {
				mark = " "
			}
			lines[i] = line[:box[4]] + mark + line[box[5]:]
			return true, os.WriteFile(file, []byte(strings.Join(lines, "\n")), 0o644)
		}
	}
	return false, nil
}

// IsCheckbox is whether an artifact line is a list item with a box to tick.
func IsCheckbox(item string) bool { return checkboxPattern.MatchString(item) }

// IsTicked is whether an artifact line's box is ticked.
func IsTicked(item string) bool {
	box := checkboxPattern.FindStringSubmatch(item)
	return box != nil && box[2] != " "
}

// Request is the line the agent gets for a comment on an artifact: the artifact's name, the
// comment's number, then the comment.
func Request(name string, number int, comment string) string {
	return "@artifact-comment " + name + " " + strconv.Itoa(number) + ": " + comment
}

package changes

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/state"
)

// A transcript record's working directory, found without parsing the record.
var cwdFieldPattern = regexp.MustCompile(`"cwd":\s*"((?:[^"\\]|\\.)*)"`)

// BranchRange is what the Branch scope compares in a repo: from the commit its source forked from
// BaseRef at, or BaseRef itself when Exact, to the source; BaseCommit is "" when the repo lacks the
// base or the source, MissingRevision naming the one it lacks.
type BranchRange struct {
	BaseRef         string
	BaseCommit      string
	MissingRevision string
	// The source as /source named it, and its commit; both "" for the working copy.
	Source       string
	SourceCommit string
	Exact        bool
	// Whether the repo's range was chosen, by /base, /source or /scope branch exact, rather than the defaults.
	Chosen bool
}

// Snapshot is what a Session's last read found.
type Snapshot struct {
	Repos []RepoChanges
	// Each repo's starting commit, by its root, as kept in <session id>.repos.
	StartCommits map[string]string
	// Each repo's range for the Branch scope, by its root.
	BranchRanges map[string]BranchRange
	FirstCwd     string
	// Where the session works now, which a Claude Code session can move from its first directory; the Later tab follows it.
	// A directory inside the state dir is ignored: an agent cd's there only to edit its own files.
	LatestCwd string
	// Of the repos hidden in <session id>.hidden-repos, those the session touched; the others are left out.
	HiddenRepos []string
	// Whether a read has finished, so an empty Repos means no changes rather than none read yet.
	HasRead bool
	// Counts the reads, so what is drawn from them is redone only after a new one.
	Generation int
}

// Session follows which files the session wrote or edited, from its transcript, and what changed
// in their repos since it first touched each: the uncommitted files and the commits made since.
// Each repo's starting commit is kept in <session id>.repos, so it holds as history moves on.
type Session struct {
	ID     string
	IsKimi bool
	Dirs   Dirs
	// The clock a refresh goes by, time.Now but in tests.
	Now func() time.Time

	// Held through a read; what only a read touches needs no other lock.
	readMu           sync.Mutex
	transcript       string
	transcriptOffset int64
	startedAt        string
	firstTouched     map[string]string
	rootOfDirectory  map[string]string
	// What the last full read was made from, and when: a read finding the same reads git no further.
	lastFingerprint string
	fullReadAt      time.Time

	mu            sync.Mutex
	readAt        time.Time
	readerRunning bool
	readsInFlight sync.WaitGroup
	// Set by MarkStale, for the next read to be a full one.
	stale    bool
	snapshot Snapshot
}

func NewSession(id string, isKimi bool, dirs Dirs) *Session {
	return &Session{ID: id, IsKimi: isKimi, Dirs: dirs, Now: time.Now, firstTouched: map[string]string{}, rootOfDirectory: map[string]string{}}
}

func (s *Session) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshot
}

func (s *Session) update(change func(*Snapshot)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.snapshot)
}

// Refresh starts reading the changes again in the background, at most once a second; State holds
// the last read.
func (s *Session) Refresh(statusFile string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readerRunning || s.Now().Sub(s.readAt) < time.Second {
		return
	}
	s.readerRunning = true
	s.readsInFlight.Add(1)
	go func() {
		defer s.readsInFlight.Done()
		s.Read(statusFile, s.Now())
		s.mu.Lock()
		s.readerRunning = false
		s.mu.Unlock()
	}()
}

// WaitForRead waits for the read started by Refresh to finish.
func (s *Session) WaitForRead() { s.readsInFlight.Wait() }

// MarkStale lets the next Refresh read again however recent the last read, and read everything.
func (s *Session) MarkStale() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.readAt, s.stale = time.Time{}, true
}

func hiddenReposFile(statusFile string) string { return state.SessionFile(statusFile, "hidden-repos") }

// HiddenRepos are the repos hidden from the session's changes, one root a line in <session id>.hidden-repos.
func HiddenRepos(statusFile string) []string {
	text, _ := os.ReadFile(hiddenReposFile(statusFile))
	return splitLines(string(text), false)
}

// HideRepo leaves the repo out of the session's changes: its files, its commits and their counts.
func HideRepo(statusFile, root string) error {
	if slices.Contains(HiddenRepos(statusFile), root) {
		return nil
	}
	file, err := os.OpenFile(hiddenReposFile(statusFile), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = file.WriteString(root + "\n")
	return err
}

// ShowHiddenRepos puts every repo hidden back in the session's changes.
func ShowHiddenRepos(statusFile string) error {
	if err := os.Remove(hiddenReposFile(statusFile)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// A full read happens at least this often, for what the fingerprint misses, such as a base branch that moved.
const fullReadInterval = 30 * time.Second

// fingerprint is what a full read depends on that is cheap to look at: each repo's status, with the
// time and size of each file it lists, and the session's own files that a read takes in.
func fingerprint(statusFile string, firstTouchByRoot map[string]string, touchedFileCount int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%d files touched\n", touchedFileCount)
	for _, name := range []string{"reviewed", "ranges", "range-reviewed", "repos"} {
		if info, err := os.Stat(state.SessionFile(statusFile, name)); err == nil {
			fmt.Fprintf(&b, "%s %d %d\n", name, info.ModTime().UnixNano(), info.Size())
		}
	}
	for _, root := range slices.SortedFunc(maps.Keys(firstTouchByRoot), comparePaths) {
		// Without optional locks, so the check never holds the index lock the agent's git may want.
		gitStatus := Git(root, "--no-optional-locks", "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all")
		fmt.Fprintf(&b, "%s %s\x00%s", root, firstTouchByRoot[root], gitStatus)
		for _, path := range gitStatusPaths(gitStatus) {
			if info, err := os.Stat(filepath.Join(root, path)); err == nil {
				fmt.Fprintf(&b, "%s %d %d\x00", path, info.ModTime().UnixNano(), info.Size())
			}
		}
	}
	return b.String()
}

// gitStatusPaths are the paths `git status --porcelain=v2 -z` lists, renamed files by their new path.
func gitStatusPaths(gitStatus string) []string {
	var paths []string
	entries := strings.Split(gitStatus, "\x00")
	for i := 0; i < len(entries); i++ {
		entry := entries[i]
		switch {
		case strings.HasPrefix(entry, "1 "):
			if fields := strings.SplitN(entry, " ", 9); len(fields) == 9 {
				paths = append(paths, fields[8])
			}
		case strings.HasPrefix(entry, "2 "):
			if fields := strings.SplitN(entry, " ", 10); len(fields) == 10 {
				paths = append(paths, fields[9])
			}
			// The path it was renamed from comes next.
			i++
		case strings.HasPrefix(entry, "u "):
			if fields := strings.SplitN(entry, " ", 11); len(fields) == 11 {
				paths = append(paths, fields[10])
			}
		case strings.HasPrefix(entry, "? "):
			paths = append(paths, entry[2:])
		}
	}
	return paths
}

func branchRangeOf(root string, chosen ChosenRange) BranchRange {
	candidates := []string{chosen.Base}
	if chosen.Base == "" {
		remoteDefault := strings.TrimSpace(Git(root, "symbolic-ref", "-q", "--short", "refs/remotes/origin/HEAD"))
		candidates = append(slices.Clone(DefaultBaseBranches), remoteDefault)
	}
	branchRange := BranchRange{BaseRef: candidates[0], Source: chosen.Source, Exact: chosen.Exact, Chosen: chosen != (ChosenRange{})}
	source := "HEAD"
	if chosen.Source != "" {
		if branchRange.SourceCommit = resolveRevision(root, chosen.Source); branchRange.SourceCommit == "" {
			branchRange.MissingRevision = chosen.Source
			return branchRange
		}
		source = branchRange.SourceCommit
	}
	for _, ref := range candidates {
		commit := ""
		if ref != "" {
			commit = resolveRevision(root, ref)
		}
		if commit != "" && !chosen.Exact {
			commit = strings.TrimSpace(Git(root, "merge-base", commit, source))
		}
		if commit != "" {
			branchRange.BaseRef, branchRange.BaseCommit = ref, commit
			return branchRange
		}
	}
	branchRange.MissingRevision = candidates[0]
	return branchRange
}

// withNewFiles is changed and the new files of uncommitted it lacks.
func withNewFiles(changed, uncommitted []ChangedFile) []ChangedFile {
	known := map[string]bool{}
	for _, file := range changed {
		known[file.Path] = true
	}
	for _, file := range uncommitted {
		if file.Added == "new" && !known[file.Path] {
			changed = append(changed, file)
		}
	}
	return changed
}

func newScopedFile(root string, file ChangedFile, base string) *ScopedFile {
	if file.Added == "new" {
		base = ""
	}
	return &ScopedFile{Root: root, Path: file.Path, Added: file.Added, Removed: file.Removed, Base: base}
}

// readBranchFiles is the repo's files that differ from the merge base, uncommitted ones too, each
// marked reviewed if it is as last reviewed.
func readBranchFiles(root, mergeBase string, uncommitted []ChangedFile, reviewed map[string]string) []*ScopedFile {
	var files, everReviewed []*ScopedFile
	for _, file := range withNewFiles(numstatFiles(Git(root, "diff", "--numstat", "--no-renames", mergeBase)), uncommitted) {
		files = append(files, newScopedFile(root, file, mergeBase))
		if _, ok := reviewed[root+"\t"+file.Path]; ok {
			everReviewed = append(everReviewed, files[len(files)-1])
		}
	}
	onDisk := StoreFileBlobs(everReviewed)
	for _, file := range everReviewed {
		blob, ok := onDisk[file.Key()]
		file.EverReviewed, file.Reviewed = true, ok && blob == reviewed[root+"\t"+file.Path]
	}
	return files
}

// readFilesSinceReview is the repo's files changed since the session's start, each diffed from its
// last reviewed version if it has one.
func readFilesSinceReview(root, start string, uncommitted []ChangedFile, reviewed map[string]string) []*ScopedFile {
	var changed []ChangedFile
	if start != "" {
		changed = numstatFiles(Git(root, "diff", "--numstat", "--no-renames", start))
	}
	// Every file's review and its content on disk are looked up in one git call each, not one a file.
	var reviewedBlobs []string
	var onDisk []*ScopedFile
	for _, file := range withNewFiles(changed, uncommitted) {
		if blob, ok := reviewed[root+"\t"+file.Path]; ok {
			reviewedBlobs = append(reviewedBlobs, blob)
			onDisk = append(onDisk, &ScopedFile{Root: root, Path: file.Path})
		}
	}
	stored, currentBlobs := storedBlobs(root, reviewedBlobs), StoreFileBlobs(onDisk)
	var files []*ScopedFile
	for _, file := range withNewFiles(changed, uncommitted) {
		blob, ok := reviewed[root+"\t"+file.Path]
		if !ok || !stored[blob] {
			files = append(files, newScopedFile(root, file, start))
			continue
		}
		current := currentBlobs[FileKey{root, file.Path}]
		if current == blob {
			files = append(files, &ScopedFile{Root: root, Path: file.Path, Added: "0", Removed: "0", Base: blob, Reviewed: true, EverReviewed: true})
			continue
		}
		numstat := []string{"0", "?"}
		if current != "" {
			numstat = blobNumstat(root, blob, current)
		}
		removed := "0"
		if len(numstat) > 1 {
			removed = numstat[1]
		}
		files = append(files, &ScopedFile{Root: root, Path: file.Path, Added: numstat[0], Removed: removed, Base: blob, EverReviewed: true})
	}
	return files
}

// Two blobs' numstat never changes, so each is read once, not on every read of the changes.
var (
	blobNumstatCache   = map[[3]string][]string{}
	blobNumstatCacheMu sync.Mutex
)

const maxKeptNumstats = 10000

func blobNumstat(root, from, to string) []string {
	key := [3]string{root, from, to}
	blobNumstatCacheMu.Lock()
	numstat, ok := blobNumstatCache[key]
	blobNumstatCacheMu.Unlock()
	if ok {
		return numstat
	}
	numstat = strings.Split(Git(root, "diff", "--numstat", from, to), "\t")
	blobNumstatCacheMu.Lock()
	if len(blobNumstatCache) >= maxKeptNumstats {
		clear(blobNumstatCache)
	}
	blobNumstatCache[key] = numstat
	blobNumstatCacheMu.Unlock()
	return numstat
}

func (s *Session) recordFirstTouch(path, timestamp string) {
	path = filepath.Clean(path)
	if _, ok := s.firstTouched[path]; !ok {
		s.firstTouched[path] = timestamp
	}
}

func (s *Session) readKimiTranscript() {
	if s.transcript == "" {
		sessionDir, ok := kimiSessionDir(s.Dirs.KimiHome, s.ID)
		if !ok {
			return
		}
		state := readJSON(filepath.Join(sessionDir, "state.json"))
		if cwd, _ := state["cwd"].(string); cwd != "" {
			s.startedAt = kimiTimeToISO(state["createdAt"])
			s.update(func(snapshot *Snapshot) {
				snapshot.FirstCwd, snapshot.LatestCwd = filepath.Clean(cwd), filepath.Clean(cwd)
			})
		}
		s.transcript = filepath.Join(sessionDir, "agents", "main", "wire.jsonl")
	}
	var records []map[string]any
	records, s.transcriptOffset = readNewRecords(s.transcript, s.transcriptOffset)
	for _, record := range records {
		call := kimiToolCall(record)
		name, _ := call["name"].(string)
		// display.path is the path resolved, where args.path is as the model passed it.
		display, _ := call["display"].(map[string]any)
		filePath, _ := display["path"].(string)
		if (agents.Kimi{}).EditingTools()[name] && filePath != "" && !isWithin(filePath, s.Dirs.State) {
			s.recordFirstTouch(filePath, kimiTimeToISO(record["time"]))
		}
	}
}

func (s *Session) readTranscript() {
	if s.IsKimi {
		s.readKimiTranscript()
		return
	}
	if s.transcript == "" {
		found, _ := filepath.Glob(filepath.Join(s.Dirs.ClaudeProjects, "*", s.ID+".jsonl"))
		if len(found) == 0 {
			return
		}
		s.transcript = found[0]
	}
	complete, end, err := readCompleteLines(s.transcript, s.transcriptOffset)
	if errors.Is(err, fs.ErrNotExist) {
		s.transcript, s.transcriptOffset = "", 0
		return
	} else if err != nil {
		return
	}
	s.transcriptOffset = end
	for _, line := range splitByteLines(complete) {
		var latestCwd string
		if found := cwdFieldPattern.FindSubmatch(line); found != nil && json.Unmarshal(slices.Concat([]byte(`"`), found[1], []byte(`"`)), &latestCwd) == nil && !state.Within(latestCwd, s.Dirs.State) {
			s.update(func(snapshot *Snapshot) { snapshot.LatestCwd = filepath.Clean(latestCwd) })
		}
		if !bytes.Contains(line, []byte(`"file_path"`)) && s.snapshot.FirstCwd != "" {
			continue
		}
		var record map[string]any
		if json.Unmarshal(line, &record) != nil {
			continue
		}
		timestamp, _ := record["timestamp"].(string)
		if cwd, _ := record["cwd"].(string); s.snapshot.FirstCwd == "" && cwd != "" {
			s.startedAt = timestamp
			s.update(func(snapshot *Snapshot) { snapshot.FirstCwd = filepath.Clean(cwd) })
		}
		message, _ := record["message"].(map[string]any)
		content, _ := message["content"].([]any)
		for _, part := range content {
			part, _ := part.(map[string]any)
			name, _ := part["name"].(string)
			if part["type"] != "tool_use" || !(agents.Claude{}).EditingTools()[name] {
				continue
			}
			input, _ := part["input"].(map[string]any)
			// The viewer's own files are no change of the session's, though ~/.claude is often a repo.
			if filePath, _ := input["file_path"].(string); filePath != "" && !isWithin(filePath, s.Dirs.State) {
				s.recordFirstTouch(filePath, timestamp)
			}
		}
	}
}

func (s *Session) rootOf(directory string) string {
	for !exists(directory) && directory != filepath.Dir(directory) {
		directory = filepath.Dir(directory)
	}
	root, ok := s.rootOfDirectory[directory]
	if !ok {
		root = strings.TrimSpace(Git(directory, "rev-parse", "--show-toplevel"))
		s.rootOfDirectory[directory] = root
	}
	return root
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Read reads the changes again, at most once a second, and returns them.
func (s *Session) Read(statusFile string, now time.Time) []RepoChanges {
	s.readMu.Lock()
	defer s.readMu.Unlock()
	s.mu.Lock()
	if now.Sub(s.readAt) < time.Second {
		defer s.mu.Unlock()
		return s.snapshot.Repos
	}
	s.readAt = now
	s.mu.Unlock()
	s.readTranscript()
	firstTouchByRoot := map[string]string{}
	for file, timestamp := range s.firstTouched {
		if root := s.rootOf(filepath.Dir(file)); root != "" {
			if earlier, ok := firstTouchByRoot[root]; !ok || timestamp < earlier {
				firstTouchByRoot[root] = timestamp
			}
		}
	}
	// Claude often edits through Bash, which the transcript names no file for, so the working
	// directory's repo counts as touched from the session's start.
	if s.snapshot.FirstCwd != "" && s.startedAt != "" {
		if root := s.rootOf(s.snapshot.FirstCwd); root != "" {
			firstTouchByRoot[root] = s.startedAt
		}
	}
	var hidden []string
	for _, root := range HiddenRepos(statusFile) {
		if _, ok := firstTouchByRoot[root]; ok {
			hidden = append(hidden, root)
			delete(firstTouchByRoot, root)
		}
	}
	s.mu.Lock()
	stale, hasRead := s.stale, s.snapshot.HasRead
	s.stale = false
	s.mu.Unlock()
	currentFingerprint := fingerprint(statusFile, firstTouchByRoot, len(s.firstTouched))
	if !stale && hasRead && currentFingerprint == s.lastFingerprint && now.Sub(s.fullReadAt) < fullReadInterval {
		return s.Snapshot().Repos
	}
	s.lastFingerprint, s.fullReadAt = currentFingerprint, now
	reposFile := state.SessionFile(statusFile, "repos")
	starts := map[string]string{}
	if text, err := os.ReadFile(reposFile); err != nil || json.Unmarshal(text, &starts) != nil || starts == nil {
		starts = map[string]string{}
	}
	added := false
	for root, timestamp := range firstTouchByRoot {
		if _, ok := starts[root]; ok {
			continue
		}
		// HEAD as it was when the session first touched the repo, from the reflog.
		start := strings.TrimSpace(Git(root, "rev-parse", "--verify", "-q", "HEAD@{"+reflogTime(timestamp)+"}"))
		if start == "" {
			start = strings.TrimSpace(Git(root, "rev-parse", "HEAD"))
		}
		starts[root], added = start, true
	}
	if added {
		writeJSON(reposFile, starts)
	}
	ranges, rangeReviews := ReadChosenRanges(statusFile), CommitRangeReviews(statusFile)
	var repos []RepoChanges
	branchRanges := map[string]BranchRange{}
	for _, root := range slices.SortedFunc(maps.Keys(firstTouchByRoot), comparePaths) {
		uncommitted := numstatFiles(Git(root, "diff", "--numstat", "--no-renames", "HEAD"))
		// Of the untracked files, only the session's own: others are often build output or scratch files.
		for _, path := range splitLines(Git(root, "ls-files", "--others", "--exclude-standard"), false) {
			if _, ok := s.firstTouched[filepath.Join(root, path)]; ok {
				uncommitted = append(uncommitted, ChangedFile{Path: path, Added: "new"})
			}
		}
		var commits []Commit
		start := starts[root]
		if start != "" {
			for _, entry := range strings.Split(Git(root, "log", "--numstat", "--format=%x1e%h%x09%s", start+"..HEAD"), "\x1e")[1:] {
				header, files, _ := strings.Cut(entry, "\n")
				hash, subject, _ := strings.Cut(header, "\t")
				commits = append(commits, Commit{hash, subject, numstatFiles(files)})
			}
		}
		reviewed := ReviewedVersions(statusFile)
		branchRanges[root] = branchRangeOf(root, ranges[root])
		var branchFiles []*ScopedFile
		switch branchRange := branchRanges[root]; {
		case branchRange.BaseCommit != "" && branchRange.SourceCommit != "":
			branchFiles = readCommitRangeFiles(root, branchRange.BaseCommit, branchRange.SourceCommit, rangeReviews)
		case branchRange.BaseCommit != "":
			branchFiles = readBranchFiles(root, branchRange.BaseCommit, uncommitted, reviewed)
		}
		if len(uncommitted) > 0 || len(commits) > 0 || len(branchFiles) > 0 {
			repos = append(repos, RepoChanges{root, uncommitted, commits, readFilesSinceReview(root, start, uncommitted, reviewed), branchFiles})
		}
	}
	s.update(func(snapshot *Snapshot) {
		snapshot.Repos, snapshot.BranchRanges, snapshot.StartCommits, snapshot.HasRead = repos, branchRanges, starts, true
		snapshot.HiddenRepos = hidden
		snapshot.Generation++
	})
	return repos
}

// ShownPath is path as the agent reads it best: from the session's directory if inside it, else
// from ~.
func (s *Session) ShownPath(path string) string { return ShownPathFrom(s.Snapshot().FirstCwd, path) }

// ShownPathFrom is path as an agent working in dir reads it best: from dir if inside it, else from ~.
func ShownPathFrom(dir, path string) string {
	if dir != "" && isWithin(path, dir) {
		relative, _ := filepath.Rel(dir, path)
		return relative
	}
	return TildePath(path)
}

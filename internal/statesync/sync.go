package statesync

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/artifacts"
	"pitwall/internal/plans"
	"pitwall/internal/projects"
	"pitwall/internal/state"
)

// ErrBusy is what a sync fails with while another runs.
var ErrBusy = errors.New("another pitwall sync is running")

// emptyTree is git's hash for a tree with no files, which every repo knows.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// attempts is how many times a sync starts over when files change under it, or the remote moves on
// between its fetch and its push, before it gives up until the next.
const attempts = 5

// sessionRunning is whether a session's agent still runs, to be told where its files went; tests set it.
var sessionRunning = agents.SessionRunning

// Outcome is what a sync did.
type Outcome struct {
	// Committed is whether this machine had changes to commit.
	Committed bool
	// Changed are the files the remote's changes added, changed or removed here.
	Changed     []string
	Pushed      bool
	MergeResult MergeResult
	// ProjectMoves are the files this machine moved into projects another machine moved theirs into,
	// by where each was.
	ProjectMoves projects.Moves
}

// Summary says what the sync did, a line each, or that there was nothing to do.
func (o Outcome) Summary() string {
	var lines []string
	if o.Committed {
		lines = append(lines, "Committed this machine's changes.")
	}
	switch len(o.Changed) {
	case 0:
	case 1:
		lines = append(lines, "Took 1 file from the remote.")
	default:
		lines = append(lines, fmt.Sprintf("Took %d files from the remote.", len(o.Changed)))
	}
	for _, moves := range []map[string]string{o.MergeResult.Renamed, o.MergeResult.Renumbered, o.ProjectMoves} {
		for _, old := range slices.Sorted(maps.Keys(moves)) {
			if strings.HasSuffix(old, ".md") {
				lines = append(lines, fmt.Sprintf("Moved %s to %s.", old, moves[old]))
			}
		}
	}
	if o.Pushed {
		lines = append(lines, "Pushed.")
	}
	if len(lines) == 0 {
		return "Up to date.\n"
	}
	return strings.Join(lines, "\n") + "\n"
}

// Sync commits what changed in the state dir, takes the remote's changes, merged with this
// machine's, and pushes the result; one sync at a time. A remote it can't reach leaves this
// machine's commits for the next. It records how it went for the Later tab.
func Sync(stateDir string) (Outcome, error) {
	if !IsRepo(stateDir) {
		return Outcome{}, ErrNotARepo
	}
	lock, err := os.OpenFile(filepath.Join(stateDir, ".git", "pitwall-sync.lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return Outcome{}, err
	}
	defer lock.Close()
	err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	for errors.Is(err, syscall.EINTR) {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	}
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return Outcome{}, ErrBusy
	}
	if err != nil {
		return Outcome{}, err
	}
	// Unlocked before it is closed: a process started meanwhile may hold a copy of the descriptor
	// until it execs, which would keep the lock past the close.
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	outcome, err := newRepo(stateDir).sync()
	recordLastSync(stateDir, err, time.Now())
	return outcome, err
}

func (r repo) sync() (Outcome, error) {
	var outcome Outcome
	if err := writeIgnoreRules(r.dir); err != nil {
		return outcome, err
	}
	var lastErr error
	for range attempts {
		committed, err := r.commitChanges()
		if err != nil {
			return outcome, err
		}
		outcome.Committed = outcome.Committed || committed
		if _, err := r.git(nil, "fetch", "--quiet", "origin"); err != nil {
			return outcome, fmt.Errorf("couldn't reach the remote, so this machine's changes wait for the next sync: %w", err)
		}
		head, _ := r.git(nil, "rev-parse", "--verify", "--quiet", "HEAD")
		remote, _ := r.git(nil, "rev-parse", "--verify", "--quiet", "refs/remotes/origin/"+Branch)
		if remote == "" || head == remote || head != "" && r.isAncestor(remote, head) {
			if head == "" || head == remote {
				return outcome, nil
			}
			if lastErr = r.push(head); lastErr != nil {
				continue
			}
			outcome.Pushed = true
			return outcome, nil
		}
		next, merged, changed, err := r.merge(head, remote)
		if err != nil {
			return outcome, err
		}
		if lastErr = r.checkout(head, next); lastErr != nil {
			continue
		}
		outcome.Changed = append(outcome.Changed, changed...)
		outcome.MergeResult = collectMoves(outcome.MergeResult, merged)
		r.tellOwners(merged)
		moved, err := r.applyProjectMoves()
		if outcome.ProjectMoves == nil {
			outcome.ProjectMoves = projects.Moves{}
		}
		maps.Copy(outcome.ProjectMoves, moved)
		if err != nil {
			return outcome, err
		}
		if len(moved) > 0 {
			continue
		}
		if next != remote {
			if lastErr = r.push(next); lastErr != nil {
				continue
			}
			outcome.Pushed = true
		}
		return outcome, nil
	}
	return outcome, fmt.Errorf("the state dir or the remote kept changing while syncing, so the next sync tries again: %w", lastErr)
}

func collectMoves(into, merged MergeResult) MergeResult {
	if into.Renamed == nil {
		into.Renamed, into.Renumbered = map[string]string{}, map[string]string{}
	}
	maps.Copy(into.Renamed, merged.Renamed)
	maps.Copy(into.Renumbered, merged.Renumbered)
	return into
}

// commitChanges commits whatever changed in the files that sync, and whether anything had.
func (r repo) commitChanges() (bool, error) {
	if _, err := r.git(nil, "add", "--all"); err != nil {
		return false, err
	}
	if _, err := r.git(nil, "diff", "--cached", "--quiet"); err == nil {
		return false, nil
	}
	_, err := r.git(nil, "commit", "--quiet", "--no-verify", "-m", "Changes on "+state.Hostname())
	return err == nil, err
}

func (r repo) isAncestor(ancestor, of string) bool {
	_, err := r.git(nil, "merge-base", "--is-ancestor", ancestor, of)
	return err == nil
}

func (r repo) push(commit string) error {
	_, err := r.git(nil, "push", "--quiet", "origin", commit+":refs/heads/"+Branch)
	return err
}

// merge makes the commit this machine's changes since it last synced give on top of the remote's,
// the remote's commit itself when they add nothing to it; and the files that differ from head.
func (r repo) merge(head, remote string) (string, MergeResult, []string, error) {
	base := ""
	if head != "" {
		base, _ = r.git(nil, "merge-base", head, remote)
	}
	var trees [3]Tree
	for i, revision := range []string{base, head, remote} {
		tree, err := r.readTree(revision)
		if err != nil {
			return "", MergeResult{}, nil, err
		}
		trees[i] = tree
	}
	merged, err := Merge(trees[0], trees[1], trees[2], r, func(p string) bool {
		_, err := os.Lstat(filepath.Join(r.dir, filepath.FromSlash(p)))
		return err == nil
	})
	if err != nil {
		return "", MergeResult{}, nil, err
	}
	var changed []string
	for p := range merged.Tree {
		if trees[1][p] != merged.Tree[p] {
			changed = append(changed, p)
		}
	}
	for p := range trees[1] {
		if _, ok := merged.Tree[p]; !ok {
			changed = append(changed, p)
		}
	}
	slices.Sort(changed)
	if maps.Equal(merged.Tree, trees[2]) {
		return remote, merged, changed, nil
	}
	tree, err := r.writeTree(merged.Tree)
	if err != nil {
		return "", MergeResult{}, nil, err
	}
	next, err := r.git(nil, "commit-tree", tree, "-p", remote, "-m", "Changes on "+state.Hostname())
	return next, merged, changed, err
}

func (r repo) readTree(revision string) (Tree, error) {
	tree := Tree{}
	if revision == "" {
		return tree, nil
	}
	listing, err := r.git(nil, "ls-tree", "-r", "-z", "--full-tree", revision)
	if err != nil {
		return nil, err
	}
	for _, record := range strings.Split(listing, "\x00") {
		info, p, ok := strings.Cut(record, "\t")
		fields := strings.Fields(info)
		if ok && len(fields) == 3 && fields[1] == "blob" {
			tree[p] = Entry{fields[0], fields[2]}
		}
	}
	return tree, nil
}

func (r repo) writeTree(tree Tree) (string, error) {
	index := filepath.Join(r.dir, ".git", "pitwall-merge-index")
	os.Remove(index)
	defer os.Remove(index)
	withIndex := repo{dir: r.dir, env: append(slices.Clone(r.env), "GIT_INDEX_FILE="+index)}
	var records strings.Builder
	for _, p := range slices.Sorted(maps.Keys(tree)) {
		fmt.Fprintf(&records, "%s %s\t%s\x00", tree[p].Mode, tree[p].Hash, p)
	}
	if _, err := withIndex.git([]byte(records.String()), "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	return withIndex.git(nil, "write-tree")
}

// Read and Write make the repo the merge's Blobs.
func (r repo) Read(hash string) ([]byte, error) {
	return r.run(nil, "cat-file", "blob", hash)
}

func (r repo) Write(data []byte) (string, error) {
	return r.git(data, "hash-object", "-w", "--stdin")
}

// checkout makes the working tree and the branch next's, from head's: git refuses where a file it
// would change has changed since head was committed, and the sync starts over.
func (r repo) checkout(head, next string) error {
	r.git(nil, "update-index", "-q", "--refresh")
	from := head
	if from == "" {
		from = emptyTree
	}
	if _, err := r.git(nil, "read-tree", "-m", "-u", from, next); err != nil {
		return err
	}
	args := []string{"update-ref", "-m", "pitwall sync", "refs/heads/" + Branch, next}
	if head != "" {
		args = append(args, head)
	}
	_, err := r.git(nil, args...)
	return err
}

// tellOwners tells the agent of each session on this machine that still runs, whose plan or
// artifact the merge moved, where it is now.
func (r repo) tellOwners(merged MergeResult) {
	for old, moved := range merged.Renamed {
		r.tellOwner(moved, fmt.Sprintf("Another machine has a different document at %s, so pitwall sync moved this session's to %s. Use the new path from now on.",
			filepath.Join(r.dir, old), filepath.Join(r.dir, moved)))
	}
	for old, moved := range merged.Renumbered {
		r.tellOwner(moved, fmt.Sprintf("Another machine decided a plan under the same number as %s, so pitwall sync renumbered it %s. Use the new path from now on.",
			filepath.Join(r.dir, old), filepath.Join(r.dir, moved)))
	}
}

// tellOwner queues request in the inbox of the session that owns the plan or artifact at p, a path
// in the state dir, if it is on this machine and its agent still runs.
func (r repo) tellOwner(p, request string) {
	file := filepath.Join(r.dir, filepath.FromSlash(p))
	ownerFile := plans.OwnerFile(file)
	if dir := filepath.Dir(file); filepath.Base(dir) == "artifacts" || plans.IsArchived(file) && filepath.Base(filepath.Dir(dir)) == "artifacts" {
		ownerFile = artifacts.OwnerFile(file)
	}
	owner := state.Owner(ownerFile)
	dir := state.SessionDirIn(r.dir, owner)
	if dir == "" || !sessionRunning(owner) {
		return
	}
	if inbox, err := os.OpenFile(filepath.Join(dir, "inbox"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		inbox.WriteString(request + "\n")
		inbox.Close()
	}
}

// applyProjectMoves moves what syncs of each project that another machine moved into another, as the
// moved-to file it pulled says, and this machine still has files of, into that project; and tells the
// owners of the plans and artifacts it moved.
func (r repo) applyProjectMoves() (projects.Moves, error) {
	entries, _ := os.ReadDir(r.dir)
	applied := projects.Moves{}
	var errs []error
	for _, entry := range entries {
		from := filepath.Join(r.dir, entry.Name())
		if !entry.IsDir() || !state.Exists(filepath.Join(from, state.MovedToFile)) {
			continue
		}
		moves, err := projects.ApplyMovedTo(from)
		errs = append(errs, err)
		for old, moved := range moves {
			relativeOld, _ := filepath.Rel(r.dir, old)
			relativeMoved, _ := filepath.Rel(r.dir, moved)
			applied[filepath.ToSlash(relativeOld)] = filepath.ToSlash(relativeMoved)
			if kept := filepath.Base(filepath.Dir(old)); strings.HasSuffix(old, ".md") && (kept == "plans" || kept == "artifacts" || kept == "archive") {
				r.tellOwner(filepath.ToSlash(relativeMoved), fmt.Sprintf("The project %s moved into %s on another machine, so pitwall sync moved %s to %s. Use the new path from now on.",
					entry.Name(), filepath.Base(state.ProjectDirIn(r.dir, entry.Name())), old, moved))
			}
		}
	}
	return applied, errors.Join(errs...)
}

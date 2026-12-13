package changes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"pitwall/internal/state"
)

// WorkingCopy is the source a range has until /source names another: the files as they are on disk.
const WorkingCopy = "working-copy"

// ChosenRange is what the Branch scope compares in a repo, as /base, /source and /scope branch exact chose
// it; a zero chosen range is the scope's defaults.
type ChosenRange struct {
	Base   string `json:"base,omitempty"`
	Source string `json:"source,omitempty"`
	// Whether the diff starts from Base itself rather than from where the source forked from it.
	Exact bool `json:"exact,omitempty"`
}

// ReadChosenRanges is each repo's chosen range, by its root, as kept in <session id>.ranges.
func ReadChosenRanges(statusFile string) map[string]ChosenRange {
	ranges := map[string]ChosenRange{}
	text, err := os.ReadFile(state.SessionFile(statusFile, "ranges"))
	if err != nil || json.Unmarshal(text, &ranges) != nil || ranges == nil {
		return map[string]ChosenRange{}
	}
	return ranges
}

// ChangeChosenRange changes the repo's chosen range and keeps it, dropping it once it is back to the defaults.
func ChangeChosenRange(statusFile, root string, change func(*ChosenRange)) error {
	ranges := ReadChosenRanges(statusFile)
	chosen := ranges[root]
	change(&chosen)
	if chosen.Source == WorkingCopy {
		chosen.Source = ""
	}
	if chosen == (ChosenRange{}) {
		delete(ranges, root)
	} else {
		ranges[root] = chosen
	}
	return writeJSON(state.SessionFile(statusFile, "ranges"), ranges)
}

// Revision is something a range can start or end at: a branch, a jj bookmark, a tag or a recent
// commit, whose Label is then its subject.
type Revision struct {
	Name  string
	Label string
}

// Revisions is what the repo offers to compare: its branches, then its jj bookmarks, then its tags,
// then its recent commits.
func Revisions(root string) []Revision {
	var bookmarks []string
	if isJJRepo(root) {
		output, _, _ := run(root, "", 5*time.Second, "jj", "bookmark", "list", "--ignore-working-copy", "-T", `name ++ "\n"`)
		for _, name := range splitLines(output, false) {
			if !slices.Contains(bookmarks, name) {
				bookmarks = append(bookmarks, name)
			}
		}
	}
	var found []Revision
	for _, name := range splitLines(Git(root, "for-each-ref", "--format=%(refname:short)", "--sort=-committerdate", "refs/heads"), false) {
		// jj keeps its bookmarks as git branches too, listed as bookmarks.
		if !slices.Contains(bookmarks, name) {
			found = append(found, Revision{name, "branch"})
		}
	}
	for _, name := range bookmarks {
		found = append(found, Revision{name, "bookmark"})
	}
	for _, name := range splitLines(Git(root, "for-each-ref", "--format=%(refname:short)", "--sort=-creatordate", "--count=20", "refs/tags"), false) {
		found = append(found, Revision{name, "tag"})
	}
	for _, row := range splitLines(Git(root, "log", "-n", "20", "--format=%h%x09%s"), false) {
		hash, subject, _ := strings.Cut(row, "\t")
		found = append(found, Revision{hash, subject})
	}
	return found
}

// OfferedRevisions is what the menu for rangeSide, "base" or "source", offers: the repo's revisions,
// with the files on disk first for the source.
func OfferedRevisions(root, rangeSide string) []Revision {
	offered := Revisions(root)
	if rangeSide == "source" {
		offered = append([]Revision{{Name: WorkingCopy, Label: "the files as they are on disk"}}, offered...)
	}
	return offered
}

// Swap swaps the range's base and source, baseRef being the base it compares with now; the working
// copy, never a base, swaps as HEAD.
func (r *ChosenRange) Swap(baseRef string) {
	source := r.Source
	if source == "" {
		source = "HEAD"
	}
	r.Base, r.Source = source, baseRef
}

// BaseRefOf is the base the chosen range compares with in the repo: the one chosen, else the first
// of the defaults that the repo has.
func BaseRefOf(root string, chosen ChosenRange) string {
	return branchRangeOf(root, chosen).BaseRef
}

func isJJRepo(root string) bool {
	_, err := os.Stat(filepath.Join(root, ".jj"))
	return err == nil
}

// resolveRevision is the commit revision names, as git reads it or else jj; "" when neither can.
func resolveRevision(root, revision string) string {
	if commit := strings.TrimSpace(Git(root, "rev-parse", "--verify", "-q", revision+"^{commit}")); commit != "" {
		return commit
	}
	if !isJJRepo(root) {
		return ""
	}
	output, exitCode, ok := run(root, "", 5*time.Second, "jj", "log", "--ignore-working-copy", "--no-graph", "--limit", "1", "-r", revision, "-T", "commit_id")
	if !ok || exitCode != 0 {
		return ""
	}
	return strings.TrimSpace(output)
}

// commitRangeReviewKey names a file of a range between two commits, so a review of it holds only while
// the range's ends stay those commits.
func commitRangeReviewKey(file *ScopedFile) string {
	return strings.Join([]string{file.Root, file.Base, file.Source, file.Path}, "\t")
}

// CommitRangeReviews is the files of ranges between two commits marked reviewed, kept in
// <session id>.range-reviewed apart from the reviews of files on disk.
func CommitRangeReviews(statusFile string) map[string]bool {
	reviewed := map[string]bool{}
	text, err := os.ReadFile(state.SessionFile(statusFile, "range-reviewed"))
	if err != nil || json.Unmarshal(text, &reviewed) != nil || reviewed == nil {
		return map[string]bool{}
	}
	return reviewed
}

// MarkCommitRangeReviewed marks files, each of a range between two commits, reviewed.
func MarkCommitRangeReviewed(statusFile string, files []*ScopedFile) error {
	reviewed := CommitRangeReviews(statusFile)
	for _, file := range files {
		reviewed[commitRangeReviewKey(file)] = true
	}
	return writeJSON(state.SessionFile(statusFile, "range-reviewed"), reviewed)
}

// readCommitRangeFiles is the files that differ between two commits, each marked reviewed if it was for
// these two.
func readCommitRangeFiles(root, baseCommit, sourceCommit string, reviewed map[string]bool) []*ScopedFile {
	var files []*ScopedFile
	for _, changed := range numstatFiles(Git(root, "diff", "--numstat", "--no-renames", baseCommit, sourceCommit)) {
		file := &ScopedFile{Root: root, Path: changed.Path, Added: changed.Added, Removed: changed.Removed, Base: baseCommit, Source: sourceCommit}
		file.Reviewed = reviewed[commitRangeReviewKey(file)]
		file.EverReviewed = file.Reviewed
		files = append(files, file)
	}
	return files
}

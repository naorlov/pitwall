package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/artifacts"
	"pitwall/internal/changes"
	"pitwall/internal/handover"
	"pitwall/internal/plans"
	"pitwall/internal/rounds"
	"pitwall/internal/state"
	"pitwall/internal/status"
)

// LineComment is a comment on lines of a file, as an editor sends it with pitwall queue.
type LineComment struct {
	// File is the file's absolute path.
	File        string
	First, Last int
	// Old is whether the lines are on a diff's old side.
	Old bool
	// RangeName names the revisions the diff compares, base..source; "" for none.
	RangeName string
	// FirstLineText is the first line's text as the editor shows it; "" reads it from File.
	FirstLineText string
	Comment       string
}

// QueueComment queues the comment for the session as the pane queues one typed on the lines it is
// on: on a plan under review or an artifact, in its rounds, for the session that owns it, which gets it
// in its turn, taken over by the session when that one no longer runs; on any other file, in the
// session's inbox, as @file <path>:<line> ("<the line>") <comment>.
func QueueComment(sessionID string, comment LineComment) error {
	if strings.TrimSpace(comment.Comment) == "" {
		return errors.New("the comment is empty")
	}
	if document, ok := planOrArtifactAt(comment.File); ok {
		return document.queue(sessionID, comment, time.Now())
	}
	statusFile, err := statusFileOf(sessionID)
	if err != nil {
		return err
	}
	state.AppendRequest(state.SessionFile(statusFile, "inbox"), fileCommentRequest(state.StartDir(statusFile), comment))
	return nil
}

func statusFileOf(sessionID string) (string, error) {
	if sessionID == "" {
		return "", errors.New("no session given")
	}
	dir := state.SessionDir(sessionID)
	if dir == "" {
		return "", fmt.Errorf("no session %s", sessionID)
	}
	return filepath.Join(dir, state.StatusFileName), nil
}

// planOrArtifact is a plan under review or an artifact, whose comments are handed over one at a time.
type planOrArtifact struct {
	file   string
	isPlan bool
}

// planOrArtifactAt is the plan under review or the artifact file is, in a project's folder; false
// for any other file, a decided plan's or an archived artifact's among them.
func planOrArtifactAt(file string) (planOrArtifact, bool) {
	dir := filepath.Dir(file)
	stateDir, err := os.Stat(state.Dir())
	if projectsDir, statErr := os.Stat(filepath.Dir(filepath.Dir(dir))); err != nil || statErr != nil || !os.SameFile(stateDir, projectsDir) || filepath.Ext(file) != ".md" {
		return planOrArtifact{}, false
	}
	switch filepath.Base(dir) {
	case "plans":
		planState, _ := plans.StateOf(file)
		return planOrArtifact{file, true}, planState == plans.States[".md"]
	case "artifacts":
		return planOrArtifact{file, false}, true
	}
	return planOrArtifact{}, false
}

func (d planOrArtifact) ownerFile() string {
	if d.isPlan {
		return plans.OwnerFile(d.file)
	}
	return artifacts.OwnerFile(d.file)
}

func (d planOrArtifact) roundsFile() string {
	if d.isPlan {
		return plans.RoundsFile(d.file)
	}
	return artifacts.RoundsFile(d.file)
}

// queue adds the comment to the document's rounds: for the session that owns it while that one runs,
// else for the session given, which takes it over.
func (d planOrArtifact) queue(sessionID string, comment LineComment, now time.Time) error {
	if owner := state.Owner(d.ownerFile()); owner != "" && agents.SessionRunning(owner) {
		sessionID = owner
	}
	statusFile, err := statusFileOf(sessionID)
	if err != nil {
		return err
	}
	text, err := os.ReadFile(d.file)
	if err != nil {
		return err
	}
	sent, line, ok := documentCommentRequest(statusFile, string(text), comment)
	if !ok {
		return fmt.Errorf("line %d of %s takes no comment", comment.First, filepath.Base(d.file))
	}
	owns, tookOver := handover.ClaimIfOwnerNotRunning(statusFile, d.ownerFile(), agents.SessionRunning)
	if !owns {
		return fmt.Errorf("%s belongs to a session that still runs", filepath.Base(d.file))
	}
	answered := rounds.AnsweredNumbersIn(artifacts.AnsweredFile(d.file))
	if d.isPlan {
		answered = planCommentNumbersUsed(statusFile, plans.PlansUnderReview(statusFile))
	}
	moved := false
	_, err = rounds.UpdateRoundsFile(d.roundsFile(), func(r *rounds.Rounds) bool {
		// A plan decided meanwhile has moved, with its rounds.
		if moved = !state.Exists(d.file); moved {
			return false
		}
		if tookOver {
			r.RequeueAnswering()
		}
		r.Queue(sent, line, string(text), answered, now)
		return true
	})
	if err == nil && moved {
		return fmt.Errorf("%s was decided or removed meanwhile", filepath.Base(d.file))
	}
	if err == nil {
		handover.Comments(statusFile, now)
	}
	return err
}

// documentCommentRequest is the comment on lines of a plan or an artifact as the pane sends it, its
// @N or @N-M followed by the text of its first line, and that line; false when no line of them takes a
// comment. The items numbered before the document's are the goal and the questions in statusFile.
func documentCommentRequest(statusFile, text string, comment LineComment) (sent, line string, ok bool) {
	var selectable []string
	first, last := -1, -1
	for i, line := range CommentableLines(text) {
		selectable = append(selectable, line.Text)
		if line.LineNumber <= comment.Last && line.LastLineNumber >= comment.First {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return "", "", false
	}
	numberedItems := GoalAndWaitingOnYouItems(statusFile)
	reference := "@" + strconv.Itoa(len(numberedItems)+first+1)
	if last > first {
		reference += "-" + strconv.Itoa(len(numberedItems)+last+1)
	}
	shortQuotes := map[string]string{}
	for _, item := range selectable {
		if quote := plans.ShortQuote(item); quote != item {
			shortQuotes[item] = quote
		}
	}
	return ExpandReferences(reference+" "+comment.Comment, append(numberedItems, selectable...), shortQuotes), selectable[first], true
}

// CommentableLine is a line of a plan or an artifact that takes a comment, as the Plan and Artifacts
// tabs select it: its text, and the lines of the file it spans, from 1, more than one for a paragraph
// wrapped over several.
type CommentableLine struct {
	LineNumber, LastLineNumber int
	Text                       string
}

// CommentableLines are the lines of a plan or an artifact that take a comment, in order, which @N
// numbers on from GoalAndWaitingOnYouItems.
func CommentableLines(text string) []CommentableLine {
	selectable := selectablePlanLines(text)
	var found []CommentableLine
	for _, line := range plans.Lines(text, true) {
		if len(found) < len(selectable) && strings.TrimSpace(line.Text) == selectable[len(found)] {
			found = append(found, CommentableLine{line.Start + 1, line.End, selectable[len(found)]})
		}
	}
	return found
}

// GoalAndWaitingOnYouItems are what the @N before a plan's or an artifact's lines name: the session's
// goal, then each question waiting on the user and its options, as the Plan and Artifacts tabs show
// them above the document.
func GoalAndWaitingOnYouItems(statusFile string) []string {
	text, _ := os.ReadFile(statusFile)
	shown := status.Parse(string(text))
	return RenderStatus(status.Status{Goal: shown.Goal, WaitingOnYou: shown.WaitingOnYou}, StatusRenderOptions{}).NumberedItems
}

// fileCommentRequest is the request a comment on lines of a file is sent as, its path shown from startDir.
func fileCommentRequest(startDir string, comment LineComment) string {
	path := changes.ShownPathFrom(startDir, comment.File)
	text := comment.FirstLineText
	if text == "" && !comment.Old {
		text = fileLine(comment.File, comment.First)
	}
	reference := changes.FileLineReference(path, comment.First, comment.Old, comment.RangeName, text)
	if comment.Last > comment.First {
		last := changes.FileLineReference(path, comment.Last, comment.Old, comment.RangeName, "")
		reference, _ = changes.RangeReference(reference, last)
	}
	return reference + " " + comment.Comment
}

// fileLine is the text of the file's line number, "" when it has none.
func fileLine(file string, number int) string {
	text, err := os.ReadFile(file)
	if lines := splitLines(string(text)); err == nil && number >= 1 && number <= len(lines) {
		return lines[number-1]
	}
	return ""
}

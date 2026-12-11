package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"pitwall/internal/changes"
	"pitwall/internal/state"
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

// QueueComment queues the comment for the session as the pane queues one typed on a line of the
// changes: in its inbox, as @file <path>:<line> ("<the line>") <comment>.
func QueueComment(sessionID string, comment LineComment) error {
	if strings.TrimSpace(comment.Comment) == "" {
		return errors.New("the comment is empty")
	}
	dir := state.SessionDir(sessionID)
	if dir == "" {
		return fmt.Errorf("no session %s", sessionID)
	}
	statusFile := filepath.Join(dir, state.StatusFileName)
	appendLine(state.SessionFile(statusFile, "inbox"), fileCommentRequest(state.StartDir(statusFile), comment))
	return nil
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

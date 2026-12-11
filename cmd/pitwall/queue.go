package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"pitwall/internal/ui"
)

// queue queues the comment on stdin, on lines of a file, for a session, as an editor sends it.
func queue(args []string, stdin io.Reader) int {
	flags := flag.NewFlagSet("queue", flag.ContinueOnError)
	sessionID := flags.String("session", "", "")
	old := flags.Bool("old", false, "")
	rangeName := flags.String("range", "", "")
	firstLineText := flags.String("line-text", "", "")
	flags.SetOutput(io.Discard)
	if flags.Parse(args) != nil || flags.NArg() != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	comment, err := lineComment(flags.Arg(0))
	if err != nil {
		fmt.Fprintln(os.Stderr, "pitwall queue:", err)
		return 2
	}
	text, _ := io.ReadAll(stdin)
	comment.Old, comment.RangeName, comment.FirstLineText = *old, *rangeName, *firstLineText
	comment.Comment = strings.TrimRight(string(text), "\n")
	if err := ui.QueueComment(*sessionID, comment); err != nil {
		fmt.Fprintln(os.Stderr, "pitwall queue:", err)
		return 1
	}
	return 0
}

// lineComment is the comment on the lines <file>:<line> or <file>:<first>-<last> name.
func lineComment(lines string) (ui.LineComment, error) {
	file, numbers, found := cutLast(lines, ":")
	first, last, isRange := strings.Cut(numbers, "-")
	if !isRange {
		last = first
	}
	firstNumber, firstErr := strconv.Atoi(first)
	lastNumber, lastErr := strconv.Atoi(last)
	if !found || file == "" || firstErr != nil || lastErr != nil || firstNumber < 1 || lastNumber < firstNumber {
		return ui.LineComment{}, fmt.Errorf("%q names no lines: give <file>:<line> or <file>:<first>-<last>", lines)
	}
	absolute, err := filepath.Abs(file)
	return ui.LineComment{File: absolute, First: firstNumber, Last: lastNumber}, err
}

func cutLast(s, separator string) (before, after string, found bool) {
	if i := strings.LastIndex(s, separator); i >= 0 {
		return s[:i], s[i+len(separator):], true
	}
	return s, "", false
}

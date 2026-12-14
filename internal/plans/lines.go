// Package plans is a session's plans and drafts: their files under the state dir, and their text
// read as Markdown, line by line, as the Plan tab shows it.
package plans

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"pitwall/internal/difflib"
	"pitwall/internal/memo"
)

var (
	FencePattern   = regexp.MustCompile("^" + space + "*(```|~~~)")
	HeadingPattern = regexp.MustCompile(`^(#{1,6})` + space + `+(.*)$`)
	// A bullet item: its indent, its checkbox's mark if it has one, and its text.
	ListItemPattern = regexp.MustCompile(`^(` + space + `*)[-*+] (?:\[([ xX])\] )?(.*)$`)
	// A list item's start, as Enter in a draft continues it: indent, marker (a number counts on) and checkbox.
	ListItemStartPattern = regexp.MustCompile(`^(` + space + `*)([-*+]|(\p{Nd}+)([.)])) (\[[ xX]\] )?`)
	OpenQuestionPattern  = regexp.MustCompile(`^` + space + `*[-*+] \[ \] `)
	// The characters of a commit graph's rows; a plan line starting with one keeps its indent.
	CommitGraphRowPattern = regexp.MustCompile(`^[│├┤╯╰╮╭─◉○◆@×~]`)

	firstSentencePattern = regexp.MustCompile(`^(.+?[.!?])` + space + `+` + nonSpace)
	referencePattern     = regexp.MustCompile(`@([0-9]+)`)
)

// Line is a plan line without code fences: a blank one is empty. Start and End are the range of
// source lines it came from, more than one when it was joined. A line in a code block has the
// language its opening fence names, if any.
type Line struct {
	Text       string
	InCode     bool
	Language   string
	Start, End int
}

// Lines are the plan's lines. With joinWrapped, a line continuing a paragraph or a list item, as
// Markdown reads it, is joined to it, unless the line before it ends in a line break.
func Lines(text string, joinWrapped bool) []Line {
	var found []Line
	inCode, language := false, ""
	previousEndsWithBreak := false
	for index, source := range SplitLines(text) {
		if fence := FencePattern.FindStringIndex(source); fence != nil {
			inCode, language = !inCode, ""
			if fields := strings.Fields(source[fence[1]:]); inCode && len(fields) > 0 {
				language = fields[0]
			}
			continue
		}
		endsWithBreak := strings.HasSuffix(source, "  ") || strings.HasSuffix(source, "\\")
		source = rstrip(source)
		previous := ""
		if len(found) > 0 && found[len(found)-1].End == index && !previousEndsWithBreak {
			previous = found[len(found)-1].Text
		}
		previousEndsWithBreak = endsWithBreak
		if joinWrapped && !inCode && strip(source) != "" && acceptsContinuation(previous) && !found[len(found)-1].InCode && !startsBlock(source) {
			last := &found[len(found)-1]
			last.Text, last.End = previous+" "+strip(source), index+1
		} else {
			found = append(found, Line{source, inCode, language, index, index + 1})
		}
	}
	return found
}

// UnderTickedItemByLine is, for each line, whether it is nested under a ticked list item: indented
// deeper than the item, before the next line outside code that is not. Blank and code lines are
// never marked.
func UnderTickedItemByLine(lines []Line) []bool {
	under := make([]bool, len(lines))
	tickedIndent := -1
	for index, line := range lines {
		if line.InCode || strip(line.Text) == "" {
			continue
		}
		indent := len(line.Text) - len(lstrip(line.Text))
		if tickedIndent >= 0 && indent > tickedIndent {
			under[index] = true
			continue
		}
		tickedIndent = -1
		if item := ListItemPattern.FindStringSubmatch(line.Text); item != nil && strings.ToLower(item[2]) == "x" {
			tickedIndent = len(item[1])
		}
	}
	return under
}

// startsBlock is whether a line starts something of its own in Markdown, rather than continuing the paragraph above it.
func startsBlock(source string) bool {
	return HeadingPattern.MatchString(source) || ListItemStartPattern.MatchString(source) || quoteOrTableRow(source) || CommitGraphRowPattern.MatchString(source)
}

// acceptsContinuation is whether a line after previous can be part of it: a paragraph's or a list
// item's text, not a heading, a quote or a table row.
func acceptsContinuation(previous string) bool {
	return strip(previous) != "" && !(HeadingPattern.MatchString(previous) || quoteOrTableRow(previous) || CommitGraphRowPattern.MatchString(previous))
}

func quoteOrTableRow(source string) bool {
	trimmed := lstrip(source)
	return strings.HasPrefix(trimmed, ">") || strings.HasPrefix(trimmed, "|")
}

// ShortQuote is how an @N comment quotes a plan line: up to the end of its first sentence, when it has more than one.
func ShortQuote(item string) string { return shortQuoteCache.Get(item, shortQuote) }

var shortQuoteCache = memo.New[string, string](10000)

func shortQuote(item string) string {
	if first := firstSentencePattern.FindStringSubmatch(item); first != nil {
		return first[1] + " …"
	}
	return item
}

// LineMovedTo is where the plan line text, last at index, is in a rewritten plan: the same text
// nearest index, else the closest edited version of it; false when there is neither.
func LineMovedTo(text string, index int, items []string) (int, bool) {
	wanted := text
	if !slices.Contains(items, text) {
		closest := difflib.CloseMatches(text, items, 1, 0.6)
		if len(closest) == 0 {
			return 0, false
		}
		wanted = closest[0]
	}
	best, found := 0, false
	for i, item := range items {
		if item == wanted && (!found || abs(i-index) < abs(best-index)) {
			best, found = i, true
		}
	}
	return best, found
}

// MentionedLines are the indexes of the plan lines the draft names with @N, in plan order; the
// plan's first line is @firstNumber.
func MentionedLines(draft string, firstNumber, lineCount int) []int {
	mentioned := make([]bool, max(lineCount, 0))
	for _, match := range referencePattern.FindAllStringSubmatch(draft, -1) {
		number, err := strconv.Atoi(match[1])
		if index := number - firstNumber; err == nil && 0 <= index && index < lineCount {
			mentioned[index] = true
		}
	}
	var indexes []int
	for index, named := range mentioned {
		if named {
			indexes = append(indexes, index)
		}
	}
	return indexes
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

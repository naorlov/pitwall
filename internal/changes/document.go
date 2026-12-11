package changes

import (
	"fmt"
	"iter"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// pythonSpace is the characters Python's \s matches in a str pattern, for a character class.
const pythonSpace = `\t\n\v\f\r \x1c-\x1f\x{85}\x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}`

var (
	// ChangeReferencePattern begins a request about the session's changes, followed by what it names.
	ChangeReferencePattern = regexp.MustCompile(`^@(file|commit|uncommitted|repo) `)
	hunkPattern            = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@ ?(.*)`)
	fencePattern           = regexp.MustCompile("^[" + pythonSpace + "]*(```|~~~)")
)

// SideBySideMark starts a row of a side-by-side diff, so the viewer colours its halves apart.
const (
	SideBySideMark    = Glue
	SideBySideDivider = " │ "
)

func NoChangesText(agent string) string {
	return "No changes in this session yet: none in its working directory's repo or a repo " + agent + " edited a file in."
}

// ChangeLine is a line of the changes view: the reference a comment on it is sent with, and what
// Enter opens.
type ChangeLine struct {
	Reference string
	Root      string
	// The commit Enter opens, "" for the uncommitted changes; Enter opens nothing unless CanOpen.
	Commit  string
	CanOpen bool
	// The file Enter opens the commit at.
	Path string
}

// LineKey names a line of the changes view by the text of its heading, its own text, and how many
// lines with that same text come before it under that heading.
type LineKey struct {
	Heading    string
	Item       string
	Occurrence int
}

// ChangeLines is what each line of a changes document is, in the order the lines were added.
type ChangeLines struct {
	keys        []LineKey
	lines       map[LineKey]ChangeLine
	occurrences map[[2]string]int
}

func (c *ChangeLines) Add(heading, item string, line ChangeLine) {
	if c.lines == nil {
		c.lines, c.occurrences = map[LineKey]ChangeLine{}, map[[2]string]int{}
	}
	key := LineKey{heading, item, c.occurrences[[2]string{heading, item}]}
	c.occurrences[[2]string{heading, item}]++
	c.keys = append(c.keys, key)
	c.lines[key] = line
}

func (c ChangeLines) Get(key LineKey) (ChangeLine, bool) {
	line, ok := c.lines[key]
	return line, ok
}

func (c ChangeLines) Len() int { return len(c.keys) }

func (c ChangeLines) All() iter.Seq2[LineKey, ChangeLine] {
	return func(yield func(LineKey, ChangeLine) bool) {
		for _, key := range c.keys {
			if !yield(key, c.lines[key]) {
				return
			}
		}
	}
}

// ItemsByReference is the text of the line each reference is sent from, the last such line.
func (c ChangeLines) ItemsByReference() map[string]string {
	items := map[string]string{}
	for key, line := range c.All() {
		items[line.Reference] = key.Item
	}
	return items
}

// Document is a changes view as Markdown for the plan renderer, and what each of its lines is.
type Document struct {
	Text  string
	Lines ChangeLines
}

// DiffDocument is a commit, or with commit "" the uncommitted changes, as Markdown: the message
// and a commit's files, then a heading for each file and for each of its hunks, the hunk's lines in
// a code block; and what each line is, so a comment names the file and line it is on.
func DiffDocument(root, commit string, shownPath func(string) string) Document {
	where := TildePath(root)
	var title, commitReference, diff string
	var body []string
	if commit != "" {
		title = "# " + commit + " " + strip(Git(root, "log", "-1", "--format=%s", commit))
		body = splitLines(strip(Git(root, "log", "-1", "--format=%b", commit)), false)
		diff = Git(root, "show", "--format=", "--no-renames", commit)
		commitReference = "@commit " + commit
	} else {
		title, commitReference = "# "+filepath.Base(root)+": uncommitted", "@uncommitted "+where
		diff = Git(root, "diff", "--no-renames", "HEAD")
		for _, path := range splitLines(Git(root, "ls-files", "--others", "--exclude-standard"), false) {
			diff += Git(root, "diff", "--no-index", "/dev/null", path)
		}
	}
	text := []string{title, ""}
	var lines ChangeLines
	lines.Add(title, title, ChangeLine{Reference: commitReference, Root: root})
	for _, bodyLine := range body {
		text = append(text, bodyLine)
		if strip(bodyLine) != "" {
			lines.Add(title, strip(bodyLine), ChangeLine{Reference: commitReference, Root: root})
		}
	}
	if commit != "" {
		text = append(text, "")
		for _, file := range numstatFiles(Git(root, "diff-tree", "--root", "--no-commit-id", "--numstat", "-r", commit)) {
			fileItem := "- " + file.Path + " ·" + Glue + file.Counts()
			text = append(text, fileItem)
			lines.Add(title, fileItem, ChangeLine{Reference: commitReference + " " + shownPath(filepath.Join(root, file.Path)), Root: root})
		}
	}
	// The diff file by file: its paths come from the ---/+++ lines, since a new or deleted file has /dev/null on one side.
	for _, fileDiffText := range splitBeforeLinesStarting(diff, "diff --git ") {
		rows := splitLines(fileDiffText, false)
		var paths []string
		for _, row := range rows {
			// A file's headers all come before its first hunk; a --- or +++ line after it is a line of a hunk.
			if hunkPattern.MatchString(row) {
				break
			}
			if strings.HasPrefix(row, "--- ") && row[4:] != "/dev/null" {
				paths = append(paths, strings.TrimPrefix(row[4:], "a/"))
			} else if strings.HasPrefix(row, "+++ ") && row[4:] != "/dev/null" {
				paths = append(paths, strings.TrimPrefix(row[4:], "b/"))
			}
		}
		if len(paths) == 0 {
			continue
		}
		path := paths[len(paths)-1]
		fileReference := "@file " + shownPath(filepath.Join(root, path))
		if commit != "" {
			fileReference = commitReference + " " + shownPath(filepath.Join(root, path))
		}
		fileHeading := "## " + path
		text = append(text, "", fileHeading, "")
		lines.Add(fileHeading, fileHeading, ChangeLine{Reference: fileReference, Root: root})
		text = addHunks(text, &lines, rows, path, fileReference, root)
	}
	return Document{strings.Join(text, "\n"), lines}
}

// splitBeforeLinesStarting splits text before each line that starts with prefix.
func splitBeforeLinesStarting(text, prefix string) []string {
	var pieces []string
	start := 0
	for i := range len(text) {
		if (i == 0 || text[i-1] == '\n') && strings.HasPrefix(text[i:], prefix) {
			pieces = append(pieces, text[start:i])
			start = i
		}
	}
	return append(pieces, text[start:])
}

func isDiffLine(row string) bool {
	return strings.HasPrefix(row, " ") || strings.HasPrefix(row, "+") || strings.HasPrefix(row, "-")
}

// addHunks adds one file's hunks to text, each a heading over its lines in a code block, so a
// comment names the line it is on.
func addHunks(text []string, lines *ChangeLines, rows []string, path, fileReference, root string) []string {
	hunkHeading := ""
	oldLine, newLine := 0, 0
	inHunk := false
	for _, row := range rows {
		if hunk := hunkPattern.FindStringSubmatch(row); hunk != nil {
			if inHunk {
				text = append(text, "```", "")
			}
			oldLine, _ = strconv.Atoi(hunk[1])
			newLine, _ = strconv.Atoi(hunk[2])
			hunkHeading = rightStrip(fmt.Sprintf("### %s:%d %s", path, newLine, hunk[3]))
			text = append(text, hunkHeading, "```")
			lines.Add(hunkHeading, hunkHeading, ChangeLine{Reference: fmt.Sprintf("%s:%d", fileReference, newLine), Root: root})
			inHunk = true
		} else if inHunk && isDiffLine(row) {
			quoted := QuotedLine(row[1:])
			// A fence inside the diff would end the code block it is drawn in.
			if fencePattern.MatchString(row) {
				row = "\u200b" + row
			}
			text = append(text, row)
			kind := strings.TrimLeft(row, "\u200b")[:1]
			whereInFile := strconv.Itoa(newLine)
			if kind == "-" {
				whereInFile = fmt.Sprintf("%d (old)", oldLine)
			}
			if strip(row) != "" {
				lines.Add(hunkHeading, strip(row), ChangeLine{Reference: fmt.Sprintf(`%s:%s ("%s")`, fileReference, whereInFile, quoted), Root: root})
			}
			if kind != "+" {
				oldLine++
			}
			if kind != "-" {
				newLine++
			}
		}
	}
	if inHunk {
		text = append(text, "```", "")
	}
	return text
}

// SideBySideRow is a row of a side-by-side diff.
type SideBySideRow struct {
	Text string
	// Where a comment on it points: the new line, or the old one, marked (old), when the row has no new side.
	WhereInFile string
	// The text of the line it is about.
	LineText string
}

// SideBySideRows is a hunk's lines as rows of old beside new, each half halfWidth wide with its +/−
// mark first: a run of removed lines pairs with the run of added lines after it.
func SideBySideRows(rows []string, oldLine, newLine, halfWidth int) []SideBySideRow {
	type numberedLine struct {
		number int
		text   string
	}
	var paired []SideBySideRow
	var removed, added []numberedLine
	pairPendingRuns := func() {
		for i := range max(len(removed), len(added)) {
			left, right := spaces(halfWidth), ""
			var whereInFile, line string
			if i < len(removed) {
				left = leftJustify(prefixRunes("-"+removed[i].text, halfWidth), halfWidth)
				whereInFile, line = fmt.Sprintf("%d (old)", removed[i].number), removed[i].text
			}
			if i < len(added) {
				right = prefixRunes("+"+added[i].text, halfWidth)
				whereInFile, line = strconv.Itoa(added[i].number), added[i].text
			}
			paired = append(paired, SideBySideRow{SideBySideMark + left + SideBySideDivider + right, whereInFile, line})
		}
		removed, added = nil, nil
	}
	for _, row := range rows {
		kind := prefixRunes(row, 1)
		text := row[len(kind):]
		switch kind {
		case "-":
			if len(added) > 0 {
				pairPendingRuns()
			}
			removed = append(removed, numberedLine{oldLine, text})
			oldLine++
		case "+":
			added = append(added, numberedLine{newLine, text})
			newLine++
		case " ":
			pairPendingRuns()
			paired = append(paired, SideBySideRow{SideBySideMark + leftJustify(prefixRunes(" "+text, halfWidth), halfWidth) + SideBySideDivider + prefixRunes(" "+text, halfWidth), strconv.Itoa(newLine), text})
			oldLine++
			newLine++
		}
	}
	pairPendingRuns()
	return paired
}

// addSideBySideHunks adds one file's hunks to text as addHunks does, but old beside new.
func addSideBySideHunks(text []string, lines *ChangeLines, rows []string, path, fileReference, root string, halfWidth int) []string {
	var hunk, hunkRows []string
	emitHunk := func() {
		if hunk == nil {
			return
		}
		hunkHeading := rightStrip(fmt.Sprintf("### %s:%s %s", path, hunk[2], hunk[3]))
		text = append(text, hunkHeading, "```")
		lines.Add(hunkHeading, hunkHeading, ChangeLine{Reference: fileReference + ":" + hunk[2], Root: root})
		oldLine, _ := strconv.Atoi(hunk[1])
		newLine, _ := strconv.Atoi(hunk[2])
		for _, row := range SideBySideRows(hunkRows, oldLine, newLine, halfWidth) {
			// A fence inside the diff would end the code block it is drawn in; the zero-width space
			// goes after the mark, which the viewer finds the row by.
			if fencePattern.MatchString(row.Text) {
				row.Text = SideBySideMark + "\u200b" + strings.TrimPrefix(row.Text, SideBySideMark)
			}
			text = append(text, row.Text)
			quoted := QuotedLine(row.LineText)
			lines.Add(hunkHeading, strip(row.Text), ChangeLine{Reference: fmt.Sprintf(`%s:%s ("%s")`, fileReference, row.WhereInFile, quoted), Root: root})
		}
		text = append(text, "```", "")
	}
	for _, row := range rows {
		if found := hunkPattern.FindStringSubmatch(row); found != nil {
			emitHunk()
			hunk, hunkRows = found, nil
		} else if hunk != nil && isDiffLine(row) {
			hunkRows = append(hunkRows, row)
		}
	}
	emitHunk()
	return text
}

// FileDiffDocument is one file's diff as Markdown for the plan renderer: its path as the title,
// then its hunks, old beside new unless halfWidth is 0.
func FileDiffDocument(file *ScopedFile, diff string, shownPath func(string) string, halfWidth int, rangeName string) Document {
	reference := "@file " + shownPath(filepath.Join(file.Root, file.Path))
	title := "# " + file.Path
	text := []string{title, ""}
	var lines ChangeLines
	lines.Add(title, title, ChangeLine{Reference: reference, Root: file.Root})
	if halfWidth != 0 {
		text = addSideBySideHunks(text, &lines, splitLines(diff, false), file.Path, reference, file.Root, halfWidth)
	} else {
		text = addHunks(text, &lines, splitLines(diff, false), file.Path, reference, file.Root)
	}
	if len(text) == 2 {
		if file.Reviewed {
			text = append(text, "No changes since your review.")
		} else {
			text = append(text, "No changes to show.")
		}
	}
	if rangeName != "" {
		lines = withCommitRangeInReferences(lines, reference, rangeName)
	}
	return Document{strings.Join(text, "\n"), lines}
}

// QuotedLine is a line of a file as a comment on it quotes it: trimmed, its first 80 characters, with " as '.
func QuotedLine(line string) string {
	return strings.ReplaceAll(prefixRunes(strip(line), 80), `"`, "'")
}

// FileLineReference is what a comment on a line of a file is sent with, as a diff's line is: the
// file's path, the line's number, marked (old) on a diff's old side, the range the diff compares
// when it has one, and the line quoted: @file path:12 (old) (main..feature-x) ("the line").
func FileLineReference(path string, number int, old bool, rangeName, line string) string {
	whereInFile := strconv.Itoa(number)
	if old {
		whereInFile += " (old)"
	}
	if rangeName != "" {
		whereInFile += " (" + rangeName + ")"
	}
	return fmt.Sprintf(`@file %s:%s ("%s")`, path, whereInFile, QuotedLine(line))
}

var lineNumberPattern = regexp.MustCompile(`^:\d+(?: \(old\))?`)

// withCommitRangeInReferences is lines with the range their diff compares named after the place in the file of
// each that has one, as (old) is: @file path:12 (main..feature-x) ("line").
func withCommitRangeInReferences(lines ChangeLines, fileReference, rangeName string) ChangeLines {
	var named ChangeLines
	for key, line := range lines.All() {
		rest, ok := strings.CutPrefix(line.Reference, fileReference)
		if where := lineNumberPattern.FindString(rest); ok && where != "" {
			line.Reference = fileReference + where + " (" + rangeName + ")" + rest[len(where):]
		}
		named.Add(key.Heading, key.Item, line)
	}
	return named
}

// SelectedChangeLine is what the selected line of the changes view is, found by its heading, its
// text and how many like it come first; headingOf holds the index of each line's heading, -1 for
// a line under none.
func SelectedChangeLine(lines ChangeLines, planItems []string, headingOf []int, selected int) (ChangeLine, bool) {
	headingIndex, heading := headingOf[selected], ""
	if headingIndex >= 0 {
		heading = planItems[headingIndex]
	}
	item, occurrence := planItems[selected], 0
	for i := range selected {
		if planItems[i] == item && headingOf[i] == headingIndex {
			occurrence++
		}
	}
	return lines.Get(LineKey{heading, item, occurrence})
}

var (
	lineReferencePattern  = regexp.MustCompile(`^(.*?):(\d+(?: \(old\))?)((?: \([^()"]*\.\.[^()"]*\))?) (\(".*"\))$`)
	rangeReferencePattern = regexp.MustCompile(`^(@\S+ \S+:\d+(?: \(old\))?)-\d+(?: \(old\))?( \([^()"]*\.\.[^()"]*\))? \(`)
)

// RangeReference names the diff lines from first to last, references of two lines of one file, as
// the first does with the last's place in the file after its own: @file path:3-7 ("first line").
// ok is false when they aren't lines of one file.
func RangeReference(first, last string) (string, bool) {
	from, to := lineReferencePattern.FindStringSubmatch(first), lineReferencePattern.FindStringSubmatch(last)
	if from == nil || to == nil || from[1] != to[1] || from[3] != to[3] {
		return "", false
	}
	return from[1] + ":" + from[2] + "-" + to[2] + from[3] + " " + from[4], true
}

// CutRangeToFirstLine is the request with a range of lines it starts with, as RangeReference names
// it, cut to its first line.
func CutRangeToFirstLine(request string) string {
	return rangeReferencePattern.ReplaceAllString(request, "$1$2 (")
}

// ChangeReferenceOf is the longest of references the request starts with; ok is false for none.
func ChangeReferenceOf(request string, references iter.Seq[string]) (reference string, ok bool) {
	for candidate := range references {
		if (request == candidate || strings.HasPrefix(request, candidate+" ")) && (!ok || runeCount(candidate) > runeCount(reference)) {
			reference, ok = candidate, true
		}
	}
	return reference, ok
}

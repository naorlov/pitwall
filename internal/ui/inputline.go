package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"pitwall/internal/rounds"
	"pitwall/internal/state"
	"pitwall/internal/status"
)

// Key is a key pressed: text typed, or a key such as "enter", "up" or "ctrl+a", as Bubble Tea names it.
type Key struct {
	Name string
	Text string
}

func (k Key) Is(names ...string) bool {
	for _, name := range names {
		if k.Name == name {
			return true
		}
	}
	return false
}

func (k Key) IsEnter() bool { return k.Is("enter", "ctrl+j", "ctrl+m") }

// Printable is whether the key types text.
func (k Key) Printable() bool {
	if k.Text == "" {
		return false
	}
	for _, r := range k.Text {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}

// Terminals such as Rex paste an image as the path of a file they saved it to.
var imageFilePathPattern = regexp.MustCompile(`(?i)(?:file://)?(/\S+\.(?:png|jpe?g|webp|gif|bmp))(?:\s|$)`)

var applescriptPNGPattern = regexp.MustCompile(`«data PNGf([0-9A-Fa-f]+)»`)

// InputLine is what the user is typing. Enter queues it in the inbox for the agent, Shift+Enter or
// Alt+Enter starts a new line; up and down move between the rows the draft takes, and from its first
// or last walk back through what was queued in this session before; left and right move the cursor,
// which counts runes.
type InputLine struct {
	Inbox        string
	History      []string
	Draft        string
	HistoryIndex int
	Cursor       int
	// How many columns wide the draft is drawn, which up, down, Home and End go by.
	RowWidth int
	// The shorter text an @N of a long plan line is sent with, by the line's text.
	ShortQuotes map[string]string
	// QueuePlanComment, if set, queues a request that comments on the plan under review for the pane
	// to hand over in its turn, and says whether it did; the others go to the inbox.
	QueuePlanComment func(sent string) bool
}

func InputLineFor(statusFile string) *InputLine {
	var history []string
	if text, err := os.ReadFile(state.SessionFile(statusFile, "history")); err == nil {
		history = requestsIn(splitLines(string(text)))
	}
	draft, _ := os.ReadFile(state.SessionFile(statusFile, "draft"))
	return &InputLine{Inbox: state.SessionFile(statusFile, "inbox"), History: history, Draft: string(draft), HistoryIndex: len(history), Cursor: utf8.RuneCountInString(string(draft))}
}

// requestsIn joins the lines of the inbox or the history back into the requests they hold.
func requestsIn(lines []string) []string {
	var requests []string
	for _, line := range lines {
		if rest, ok := strings.CutPrefix(line, state.RequestLineIndent); ok && len(requests) > 0 {
			requests[len(requests)-1] += "\n" + rest
		} else {
			requests = append(requests, line)
		}
	}
	return requests
}

// splitLines splits as Python's splitlines does for the files pitwall writes: no empty last line.
func splitLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

func (l *InputLine) ImagesDir() string { return imagesDir(l.Inbox) }

func (l *InputLine) before() string { return string([]rune(l.Draft)[:l.Cursor]) }
func (l *InputLine) after() string  { return string([]rune(l.Draft)[l.Cursor:]) }

func (l *InputLine) Set(draft string, cursor int) {
	l.Draft, l.Cursor = draft, cursor
	l.SaveDraft()
}

func (l *InputLine) Clear() { l.Set("", 0) }

// SaveImage saves the image as the next <session id>.images/N.<extension> and returns its [Image #N].
func (l *InputLine) SaveImage(image []byte, extension string) string {
	os.MkdirAll(l.ImagesDir(), 0o755)
	entries, _ := os.ReadDir(l.ImagesDir())
	number := strconv.Itoa(len(entries) + 1)
	os.WriteFile(filepath.Join(l.ImagesDir(), number+"."+extension), image, 0o644)
	return "[Image #" + number + "]"
}

// A paste longer than these goes on the line as a chip, [Pasted text #N +L lines], which Backspace
// removes whole; the request is sent with the text in its place.
const (
	pasteChipLines      = 5
	pasteChipCharacters = 500
)

func IsLongPaste(text string) bool {
	return strings.Count(text, "\n")+1 > pasteChipLines || utf8.RuneCountInString(text) > pasteChipCharacters
}

func pasteChip(number, text string) string {
	if !strings.Contains(text, "\n") {
		return fmt.Sprintf("[Pasted text #%s, %d characters]", number, utf8.RuneCountInString(text))
	}
	return fmt.Sprintf("[Pasted text #%s +%d lines]", number, strings.Count(text, "\n")+1)
}

// PasteAsChip saves text as the next pastes/N.txt in the session's folder and puts its chip at the cursor.
func (l *InputLine) PasteAsChip(text string) {
	dir := besideInbox(l.Inbox, "pastes")
	os.MkdirAll(dir, 0o755)
	entries, _ := os.ReadDir(dir)
	number := strconv.Itoa(len(entries) + 1)
	os.WriteFile(filepath.Join(dir, number+".txt"), []byte(text), 0o644)
	chip := pasteChip(number, text)
	if before := l.before(); before != "" && !unicode.IsSpace([]rune(before)[len([]rune(before))-1]) {
		chip = " " + chip
	}
	l.Draft, l.Cursor = l.before()+chip+l.after(), l.Cursor+utf8.RuneCountInString(chip)
	l.SaveDraft()
}

// replaceImageFilePaths turns the path of an existing image file in the line, as a pasted image
// arrives in Rex, into its [Image #N].
func (l *InputLine) replaceImageFilePaths() {
	matches := imageFilePathPattern.FindAllStringSubmatchIndex(l.Draft, -1)
	for i := len(matches) - 1; i >= 0; i-- {
		start, end := matches[i][0], matches[i][3]
		image := l.Draft[matches[i][2]:matches[i][3]]
		if !fileExists(image) {
			continue
		}
		data, _ := os.ReadFile(image)
		placeholder := l.SaveImage(data, strings.ToLower(strings.TrimPrefix(filepath.Ext(image), ".")))
		startRune, endRune := utf8.RuneCountInString(l.Draft[:start]), utf8.RuneCountInString(l.Draft[:end])
		l.Draft = l.Draft[:start] + placeholder + l.Draft[end:]
		if l.Cursor >= endRune {
			l.Cursor += utf8.RuneCountInString(placeholder) - (endRune - startRune)
		}
	}
}

func (l *InputLine) Queue(typed string, numberedItems []string) {
	sent := ExpandPastes(ExpandReferences(ExpandImages(typed, l.ImagesDir()), numberedItems, l.ShortQuotes), besideInbox(l.Inbox, "pastes"))
	if l.QueuePlanComment != nil && l.QueuePlanComment(sent) {
		l.moveToHistory(typed)
		return
	}
	l.Send(sent, typed)
}

// Send queues sent for the agent, keeps typed in the history and empties the line.
func (l *InputLine) Send(sent, typed string) {
	state.AppendRequest(l.Inbox, sent)
	l.moveToHistory(typed)
}

// moveToHistory adds typed to the history and empties the line.
func (l *InputLine) moveToHistory(typed string) {
	state.AppendRequest(besideInbox(l.Inbox, "history"), typed)
	l.History = append(l.History, typed)
	l.HistoryIndex = len(l.History)
	l.Clear()
}

// UnqueueLastRequest takes the last request queued, which the agent hasn't read yet, out of the inbox
// and back onto the line to edit. A reference to an item still shown gets that item's number now;
// one to an item gone keeps its quoted text.
func (l *InputLine) UnqueueLastRequest(numberedItems []string) bool {
	text, err := os.ReadFile(l.Inbox)
	if err != nil {
		return false
	}
	queued := requestsIn(splitLines(string(text)))
	// A comment on the plan handed over in its turn is the agent's already: its round has started.
	if _, _, isPlanComment := rounds.ParsePlanComment(queued[max(len(queued)-1, 0)]); len(queued) == 0 || isPlanComment {
		return false
	}
	if len(queued) > 1 {
		rest := l.Inbox + ".editing"
		var kept strings.Builder
		for _, request := range queued[:len(queued)-1] {
			kept.WriteString(state.IndentRequestLines(request) + "\n")
		}
		os.WriteFile(rest, []byte(kept.String()), 0o644)
		os.Rename(rest, l.Inbox)
	} else {
		os.Remove(l.Inbox)
	}
	fullByQuote := map[string]string{}
	for item, quote := range l.ShortQuotes {
		fullByQuote[quote] = item
	}
	renumbered := expandedReferencePattern.ReplaceAllStringFunc(queued[len(queued)-1], func(reference string) string {
		quoted := expandedReferencePattern.FindStringSubmatch(reference)[2]
		full, ok := fullByQuote[quoted]
		if !ok {
			full = quoted
		}
		for i, item := range numberedItems {
			if status.ItemText(item) == full {
				return "@" + strconv.Itoa(i+1)
			}
		}
		return reference
	})
	l.Draft = WithoutExpansions(renumbered, map[string]bool{})
	l.Cursor = utf8.RuneCountInString(l.Draft)
	l.SaveDraft()
	return true
}

// DraftRows are the spans [start, end) of the runes of draft on each row it takes when width columns
// wide: a row breaks after a space where it can, mid-word where a word is wider than a row, and at a
// newline, which no row holds. A space that doesn't fit hangs at the end of its row.
func DraftRows(draft []rune, width int) [][2]int {
	width = max(width, 1)
	var rows [][2]int
	for start := 0; start <= len(draft); {
		end, used, lastBreak := start, 0, -1
		for end < len(draft) && draft[end] != '\n' && used+DisplayWidth(string(draft[end])) <= width {
			used += DisplayWidth(string(draft[end]))
			end++
			if draft[end-1] == ' ' {
				lastBreak = end
			}
		}
		switch {
		case end == len(draft) || draft[end] == '\n':
			rows = append(rows, [2]int{start, end})
			start = end + 1
			continue
		case draft[end] == ' ':
			end++
		case lastBreak > start:
			end = lastBreak
		case end == start:
			end++
		}
		rows = append(rows, [2]int{start, end})
		start = end
	}
	return rows
}

// CursorRow is the row of DraftRows the cursor is on, the last that starts at or before it.
func CursorRow(rows [][2]int, cursor int) int {
	row := 0
	for i, span := range rows {
		if span[0] <= cursor {
			row = i
		}
	}
	return row
}

func (l *InputLine) rows() ([][2]int, int) {
	rows := DraftRows([]rune(l.Draft), l.RowWidth)
	return rows, CursorRow(rows, l.Cursor)
}

// MovesWithinDraft is whether up or down moves the cursor to another row of the draft rather than
// walking the history.
func (l *InputLine) MovesWithinDraft(key Key) bool {
	rows, row := l.rows()
	return key.Is("up") && row > 0 || key.Is("down") && row < len(rows)-1
}

// moveRow moves the cursor to the row by rows away, as near the column it is at as that row allows.
func (l *InputLine) moveRow(by int) {
	runes := []rune(l.Draft)
	rows, row := l.rows()
	column := DisplayWidth(string(runes[rows[row][0]:l.Cursor]))
	l.Cursor = rows[row+by][0]
	for used := 0; l.Cursor < l.rowEnd(rows, row+by) && used+DisplayWidth(string(runes[l.Cursor])) <= column; l.Cursor++ {
		used += DisplayWidth(string(runes[l.Cursor]))
	}
}

// rowEnd is where the cursor goes at the end of the row: before the space it hangs at its end, which
// would put it on the next row.
func (l *InputLine) rowEnd(rows [][2]int, row int) int {
	if end := rows[row][1]; row < len(rows)-1 && rows[row+1][0] == end {
		return end - 1
	}
	return rows[row][1]
}

// WalkHistory puts on the line the request queued before the one shown, or after it with by 1.
func (l *InputLine) WalkHistory(by int) {
	if index := l.HistoryIndex + by; index >= 0 && index <= len(l.History) {
		l.HistoryIndex = index
		l.Draft = ""
		if index < len(l.History) {
			l.Draft = l.History[index]
		}
		l.Cursor = utf8.RuneCountInString(l.Draft)
	}
	l.SaveDraft()
}

func (l *InputLine) Press(key Key, numberedItems []string) {
	before, after := l.before(), l.after()
	runes := []rune(l.Draft)
	switch {
	case key.IsEnter() && strings.TrimSpace(l.Draft) != "":
		l.Queue(strings.TrimSpace(l.Draft), numberedItems)
		l.Draft, l.Cursor = "", 0
	case key.Is("shift+enter", "alt+enter"):
		l.Draft, l.Cursor = before+"\n"+after, l.Cursor+1
	case key.Is("up", "down") && l.MovesWithinDraft(key):
		l.moveRow(direction(key))
	case key.Is("up"):
		l.WalkHistory(-1)
	case key.Is("down"):
		l.WalkHistory(1)
	case key.Is("left"):
		l.Cursor = max(l.Cursor-1, 0)
	case key.Is("right"):
		l.Cursor = min(l.Cursor+1, len(runes))
	case key.Is("ctrl+left", "alt+left", "alt+b"):
		for l.Cursor > 0 && !isWordRune(runes[l.Cursor-1]) {
			l.Cursor--
		}
		for l.Cursor > 0 && isWordRune(runes[l.Cursor-1]) {
			l.Cursor--
		}
	case key.Is("ctrl+right", "alt+right", "alt+f"):
		for l.Cursor < len(runes) && !isWordRune(runes[l.Cursor]) {
			l.Cursor++
		}
		for l.Cursor < len(runes) && isWordRune(runes[l.Cursor]) {
			l.Cursor++
		}
	case key.Is("ctrl+v"):
		if image, extension, ok := clipboardImage(); ok {
			placeholder := l.SaveImage(image, extension)
			l.Draft, l.Cursor = before+placeholder+after, l.Cursor+utf8.RuneCountInString(placeholder)
		}
	case key.Is("home", "ctrl+a"):
		rows, row := l.rows()
		l.Cursor = rows[row][0]
	case key.Is("end", "ctrl+e"):
		rows, row := l.rows()
		l.Cursor = l.rowEnd(rows, row)
	case key.Is("backspace", "ctrl+h"):
		kept := []rune(before)
		kept = kept[:max(len(kept)-1, 0)]
		if chip := pastedTextAtEndPattern.FindStringIndex(before); chip != nil {
			kept = []rune(before[:chip[0]])
		}
		l.Draft, l.Cursor = string(kept)+after, len(kept)
	case key.Is("ctrl+w"):
		trimmed := strings.TrimRightFunc(before, unicode.IsSpace)
		kept := trimmed[:strings.LastIndex(trimmed, " ")+1]
		l.Draft, l.Cursor = kept+after, utf8.RuneCountInString(kept)
	case key.Printable():
		l.Draft, l.Cursor = before+key.Text+after, l.Cursor+utf8.RuneCountInString(key.Text)
		l.replaceImageFilePaths()
	}
	// Saved on every key, since closing the pane kills the viewer without a chance to save.
	l.SaveDraft()
}

func (l *InputLine) SaveDraft() {
	draftFile := besideInbox(l.Inbox, "draft")
	if l.Draft != "" {
		os.WriteFile(draftFile, []byte(l.Draft), 0o644)
	} else {
		os.Remove(draftFile)
	}
}

var clipboardImageTypes = []string{"png", "jpeg", "jpg", "webp", "gif", "bmp"}

// clipboardImage is the clipboard's image and its file extension, read with osascript, wl-paste or xclip.
func clipboardImage() ([]byte, string, bool) {
	if runtime.GOOS == "darwin" {
		script, _ := exec.Command("osascript", "-e", "the clipboard as «class PNGf»").Output()
		png := applescriptPNGPattern.FindSubmatch(script)
		if png == nil {
			return nil, "", false
		}
		image := make([]byte, len(png[1])/2)
		for i := range image {
			value, _ := strconv.ParseUint(string(png[1][2*i:2*i+2]), 16, 8)
			image[i] = byte(value)
		}
		return image, "png", true
	}
	return linuxClipboardImage()
}

// linuxClipboardImage is the clipboard's image read with wl-paste or xclip: the first of
// clipboardImageTypes it offers.
func linuxClipboardImage() ([]byte, string, bool) {
	var listTypes, readType []string
	if _, err := exec.LookPath("wl-paste"); err == nil && os.Getenv("WAYLAND_DISPLAY") != "" {
		listTypes, readType = []string{"wl-paste", "--list-types"}, []string{"wl-paste", "--type"}
	} else if _, err := exec.LookPath("xclip"); err == nil && os.Getenv("DISPLAY") != "" {
		listTypes = []string{"xclip", "-selection", "clipboard", "-t", "TARGETS", "-o"}
		readType = []string{"xclip", "-selection", "clipboard", "-o", "-t"}
	} else {
		return nil, "", false
	}
	offered, _ := exec.Command(listTypes[0], listTypes[1:]...).Output()
	fields := strings.Fields(string(offered))
	for _, kind := range clipboardImageTypes {
		for _, field := range fields {
			if field != "image/"+kind {
				continue
			}
			image, _ := exec.Command(readType[0], append(readType[1:], "image/"+kind)...).Output()
			if len(image) == 0 {
				return nil, "", false
			}
			if kind == "jpeg" {
				kind = "jpg"
			}
			return image, kind, true
		}
	}
	return nil, "", false
}

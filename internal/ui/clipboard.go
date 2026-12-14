package ui

import (
	"cmp"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"

	"pitwall/internal/changes"
	"pitwall/internal/status"
)

// tmux truncates an OSC 52 above about 100 kB, and a truncated copy is worse than none.
const (
	copyLimitBytes     = 1_000_000
	tmuxCopyLimitBytes = 100_000
)

func insideTmux() bool { return os.Getenv("TMUX") != "" }

var tmuxAllowsPassthrough = sync.OnceValue(func() bool {
	out, err := exec.Command("tmux", "show", "-gv", "allow-passthrough").Output()
	return err == nil && strings.TrimSpace(string(out)) != "off"
})

// osc52Sequences are the escape sequences that deliver an OSC 52 body, such as "52;c;<base64>", to the
// terminal the user looks at. Inside tmux it goes unwrapped, for tmux's set-clipboard, and wrapped for
// passthrough too where tmux allows it, since either may be turned off.
func osc52Sequences(body string) []string {
	sequence := "\x1b]" + body + "\a"
	if !insideTmux() {
		return []string{sequence}
	}
	writes := []string{sequence}
	if tmuxAllowsPassthrough() {
		writes = append(writes, "\x1bPtmux;"+strings.ReplaceAll(sequence, "\x1b", "\x1b\x1b")+"\x1b\\")
	}
	return writes
}

// copyToClipboard queues text for the terminal's clipboard and says in the footer what was copied,
// or why nothing was.
func (m *Model) copyToClipboard(text string) {
	limit := copyLimitBytes
	if insideTmux() {
		limit = tmuxCopyLimitBytes
	}
	switch {
	case text == "":
		m.footerNote = "nothing to copy"
	case len(text) > limit:
		m.footerNote = fmt.Sprintf("too long to copy: %d kB", (len(text)+999)/1000)
	default:
		m.pendingClipboardWrites = append(m.pendingClipboardWrites, osc52Sequences("52;c;"+base64.StdEncoding.EncodeToString([]byte(text)))...)
		lines := strings.Count(text, "\n") + 1
		m.footerNote = "copied " + countPhrase(lines, "line")
	}
	m.footerNoteUntil = m.now().Add(footerNoteDuration)
}

// textToCopy is the text of the lines selected as their file has it, or, with all or when the tab
// isn't selecting, the whole text shown.
func (m *Model) textToCopy(all bool) string {
	f := &m.frame
	switch {
	case m.tab == "Status" && f.document == nil:
		text := m.statusFileText
		if all || !f.selecting {
			return strings.TrimRight(text, "\n")
		}
		from := cmp.Or(m.statusRangeAnchorKey(f.selecting), m.selectedKey)
		return statusSourceLines(text, f.render.KeysBetween(from, m.selectedKey))
	case f.document == nil:
		return ""
	case all || !f.selecting || len(f.plan.SourceLineOf) == 0:
		return withoutChangeMarks(strings.TrimRight(*f.document, "\n"))
	}
	first, last, _ := m.selectedRange(f.selecting)
	from, to := -1, -1
	for i := first; i <= last && i < len(f.plan.SourceLineOf); i++ {
		if line := f.plan.SourceLineOf[i]; line >= 0 {
			if from < 0 {
				from = line
			}
			to = line
		}
	}
	if from < 0 {
		return ""
	}
	return withoutChangeMarks(strings.Join(f.plan.SourceLines[from:to+1], "\n"))
}

// withoutChangeMarks drops the zero-width marks the changes put on a diff's lines.
func withoutChangeMarks(text string) string {
	return strings.ReplaceAll(strings.ReplaceAll(text, changes.SideBySideMark, ""), "​", "")
}

// statusSourceLines are the status file's lines that say the items with keys, in order, as written;
// a fold line says none.
func statusSourceLines(text string, keys []string) string {
	lines := strings.Split(text, "\n")
	var found []string
	next := 0
	for _, key := range keys {
		item := status.ItemText(key)
		if item == "" || strings.HasPrefix(key, status.FoldSelectionKey("")) {
			continue
		}
		for i := next; i < len(lines); i++ {
			if strings.Contains(lines[i], item) {
				found, next = append(found, lines[i]), i+1
				break
			}
		}
	}
	return strings.Join(found, "\n")
}

package garage

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"pitwall/internal/sessionlist"
	"pitwall/internal/state"
	"pitwall/internal/ui"
)

// Columns of an entry's row: its mark, size, bar, share of the folder, age, comment mark and name.
const (
	sizeColumn    = 1
	barColumn     = 9
	barWidth      = 10
	shareColumn   = 20
	ageColumn     = 27
	commentColumn = 32
	nameColumn    = 34
)

var barEighths = []string{"", "▏", "▎", "▍", "▌", "▋", "▊", "▉"}

func (m *Model) draw() *ui.Screen {
	width, height := max(m.width, 30), max(m.height, listTop+3)
	screen := ui.NewScreen(width, height)
	now := m.now()
	if m.openFolders == nil {
		screen.AddStr(0, 0, "Scanning "+state.TildePath(m.Root)+"…", ui.Bold)
		if m.scanning != nil {
			screen.AddStr(1, 0, m.scanProgress(), ui.Dim)
		}
		m.drawBottom(screen, width, height)
		return screen
	}
	folder := m.current()
	path := state.TildePath(m.currentPath())
	if !strings.HasSuffix(path, "/") {
		path += "/"
	}
	free := FormatSize(m.free) + " free"
	path = cutStartToWidth(path, width-len(free)-12)
	screen.AddStr(0, 0, path, ui.Bold)
	screen.AddStr(0, ui.DisplayWidth(path)+2, FormatSize(folder.Size), ui.Pair(ui.CurrentColor)|ui.Bold)
	screen.AddStr(0, width-len(free), free, ui.Dim)
	info := "scanned " + sessionlist.Ago(m.scan.ScannedAt, now) + " ago"
	if m.scanning != nil {
		info = m.scanProgress()
	}
	if m.statusFile != "" {
		info += " · comments go to " + m.sessionName
	} else {
		info += " · no session for comments: c asks for one"
	}
	screen.AddStr(1, 0, info, ui.Dim)

	entries := folder.Entries
	shown := m.listHeight()
	m.firstShown = min(max(m.firstShown, m.choice-shown+1), m.choice)
	if len(entries) == 0 {
		screen.AddStr(listTop, nameColumn, "(empty)", ui.Dim)
	}
	var biggest int64
	for _, entry := range entries {
		biggest = max(biggest, entry.Size)
	}
	dir := m.currentPath()
	for i := m.firstShown; i < min(len(entries), m.firstShown+shown); i++ {
		y := listTop + i - m.firstShown
		entry := entries[i]
		if m.marked[entry.Name] {
			screen.AddStr(y, 0, "*", ui.Pair(ui.CurrentColor)|ui.Bold)
		}
		screen.AddStr(y, sizeColumn, fmt.Sprintf("%7s", FormatSize(entry.Size)), 0)
		screen.AddStr(y, barColumn, bar(entry.Size, biggest), ui.Pair(ui.ItemNumberColor))
		if folder.Size > 0 {
			screen.AddStr(y, shareColumn, fmt.Sprintf("%5.1f%%", float64(entry.Size)*100/float64(folder.Size)), ui.Dim)
		}
		screen.AddStr(y, ageColumn, fmt.Sprintf("%4s", age(entry.ChangedAt, now)), ui.Dim)
		if m.commented[filepath.Join(dir, entry.Name)] {
			screen.AddStr(y, commentColumn, "•", ui.Pair(ui.QueuedColor)|ui.Bold)
		}
		name, attr, note, noteAttr := displayName(entry), ui.Attr(0), "", ui.Dim
		switch {
		case entry.OtherDisk:
			attr, note = ui.Dim, "  other disk"
		case entry.Unreadable:
			note, noteAttr = "  unreadable", ui.Pair(ui.ContradictedColor)
		case entry.Folder:
			attr = ui.Bold
		}
		screen.AddStr(y, nameColumn, name, attr)
		screen.AddStr(y, nameColumn+ui.DisplayWidth(name), note, noteAttr)
		if i == m.choice {
			screen.SetAttr(y, 0, width, ui.Reverse)
		}
	}
	if m.picker != nil {
		ui.DrawBox(screen, m.picker.Rows(width-1, height-1, now), height-1)
	}
	m.drawBottom(screen, width, height)
	return screen
}

// drawBottom draws the last row, or the comment box standing on it: the y/n of a deletion, a message,
// else the keys.
func (m *Model) drawBottom(screen *ui.Screen, width, height int) {
	if m.commenting {
		box := ui.InputBox{Title: "Comment on " + m.describe(m.targets()) + " → " + m.sessionName, Glyph: "@",
			Placeholder: "what to do with it", Hints: "⏎ send · Esc closes", Focused: true}
		rows, cursorY, cursorX := ui.InputBoxRows(box, m.line.Draft, m.line.Cursor, width-1, max(height/3, 3))
		top := height - len(rows)
		for i, row := range rows {
			screen.AddStr(top+i, 0, row.Text, row.Attr)
		}
		screen.Move(top+cursorY, cursorX)
		return
	}
	switch {
	case m.pendingDelete != nil:
		var size int64
		for _, name := range m.pendingDelete {
			_, entry := m.entryNamed(name)
			size += entry.Size
		}
		screen.AddStr(height-1, 0, fmt.Sprintf("Delete %s, %s? y/n", m.describe(m.pendingDelete), FormatSize(size)), ui.Pair(ui.ContradictedColor)|ui.Bold)
	case m.message != "":
		screen.AddStr(height-1, 0, m.message, m.messageAttr)
	default:
		hints := "␣ mark · c comment · d delete · ⇥ sort: " + sortNames[m.order] + " · r rescan · s session · "
		if m.thin != nil {
			hints += "T thin snapshots · "
		}
		if m.openFolders == nil {
			hints = ""
		}
		screen.AddStr(height-1, 0, hints+"q quit", ui.Dim)
	}
}

// cutStartToWidth is text cut to width columns from its start, a … in place of what was cut.
func cutStartToWidth(text string, width int) string {
	if ui.DisplayWidth(text) <= width {
		return text
	}
	runes := []rune(text)
	for len(runes) > 0 && ui.DisplayWidth(string(runes))+1 > width {
		runes = runes[1:]
	}
	return "…" + string(runes)
}

func (m *Model) scanProgress() string {
	return fmt.Sprintf("scanning… %d entries, %s", m.scanning.Entries.Load(), FormatSize(m.scanning.Bytes.Load()))
}

// bar is size as a share of biggest, barWidth columns for all of it, to an eighth of a column.
func bar(size, biggest int64) string {
	if biggest <= 0 {
		return ""
	}
	eighths := int(size * barWidth * 8 / biggest)
	return strings.Repeat("█", eighths/8) + barEighths[eighths%8]
}

// age is how long ago a Unix time was, in its largest unit: 5m, 3h, 20d, 4mo, 2y.
func age(changed int64, now time.Time) string {
	when := time.Unix(changed, 0)
	days := now.Sub(when).Hours() / 24
	switch {
	case days < 60:
		return sessionlist.Ago(when, now)
	case days < 2*365:
		return strconv.Itoa(int(days/30)) + "mo"
	}
	return strconv.Itoa(int(days/365)) + "y"
}

// FormatSize is size in decimal units, as Finder shows sizes: 812 kB, 1.2 GB.
func FormatSize(size int64) string {
	units := []string{"B", "kB", "MB", "GB", "TB", "PB"}
	value, unit := float64(size), 0
	for value >= 1000 && unit < len(units)-1 {
		value, unit = value/1000, unit+1
	}
	switch {
	case unit == 0:
		return fmt.Sprintf("%d B", size)
	case value < 10:
		return fmt.Sprintf("%.1f %s", value, units[unit])
	}
	return fmt.Sprintf("%.0f %s", value, units[unit])
}

package garage

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"

	"pitwall/internal/sessionlist"
	"pitwall/internal/state"
	"pitwall/internal/ui"
)

type sortOrder int

const (
	bySize sortOrder = iota
	byName
	byAge
)

var sortNames = []string{"size", "name", "age"}

// Rows above the list: the folder and its total, what the scan and comments are, and a blank.
const listTop = 3

// Model is garage's screen: the folder open in the scan, the entry chosen, and what is being typed,
// picked or confirmed.
type Model struct {
	Root string
	scan SavedScan
	// openFolders are the folders open, the scan's root first, each an entry of the one before.
	openFolders []*Entry
	choice      int
	firstShown  int
	// marked are the names of the entries marked in the folder open.
	marked    map[string]bool
	order     sortOrder
	commented map[string]bool
	free      int64
	width     int
	height    int
	now       func() time.Time

	// statusFile is the session comments go to, "" until one is found or picked.
	statusFile  string
	sessionName string
	picker      *ui.SessionPicker
	// commentAfterPicking is a c pressed with no session to send to: the comment line opens once one
	// is picked.
	commentAfterPicking bool
	line                *ui.InputLine
	commenting          bool
	// pendingDelete are the names of the entries d asks to delete, until y or another key.
	pendingDelete []string
	message       string
	messageAttr   ui.Attr
	scanning      *Progress
	thinning      bool
	// thin thins Time Machine's local snapshots; nil where there are none.
	thin func() (string, error)
}

type scannedMsg struct {
	path string
	tree Entry
	err  error
}

type scanTickMsg struct{}

type thinnedMsg struct {
	output string
	err    error
}

// New opens the saved scan of root, if there is one, to send comments to the session whose status
// file is statusFile, or to none yet with "".
func New(root, statusFile string) *Model {
	m := &Model{Root: root, marked: map[string]bool{}, commented: CommentedPaths(), now: time.Now, thin: thinSnapshots,
		line: ui.InputLineFor(filepath.Join(Dir(), state.StatusFileName)), width: 80, height: 24}
	m.setSession(statusFile)
	if saved, ok := LoadScan(root); ok {
		m.scan = saved
		m.openFolders = []*Entry{&m.scan.Tree}
		m.sortOpen()
		m.choice = 0
	}
	m.free = freeSpace(root)
	return m
}

func (m *Model) Init() tea.Cmd {
	if m.openFolders == nil {
		return m.rescan(m.Root)
	}
	return nil
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		return m, m.press(ui.KeyOf(msg))
	case tea.PasteMsg:
		if m.commenting {
			m.line.Press(ui.Key{Text: strings.Join(strings.Fields(msg.Content), " ")}, nil)
		}
	case scanTickMsg:
		if m.scanning != nil {
			return m, scanTick()
		}
	case scannedMsg:
		m.applyScan(msg)
	case thinnedMsg:
		m.thinning = false
		m.free = freeSpace(m.Root)
		if msg.err != nil {
			first, _, _ := strings.Cut(cmp.Or(msg.output, msg.err.Error()), "\n")
			m.showMessage("tmutil: "+first, ui.Pair(ui.ContradictedColor))
		} else {
			m.showMessage("Snapshots thinned; "+FormatSize(m.free)+" free.", ui.Pair(ui.AddedColor))
		}
	}
	return m, nil
}

func (m *Model) View() tea.View {
	screen := m.draw()
	view := tea.NewView(screen.Render())
	view.AltScreen = true
	view.WindowTitle = "garage " + state.TildePath(m.currentPath())
	if m.commenting {
		view.Cursor = tea.NewCursor(screen.CursorX, screen.CursorY)
	}
	return view
}

func (m *Model) setSession(statusFile string) {
	m.statusFile, m.sessionName = statusFile, ""
	if statusFile != "" {
		session := sessionlist.SessionOf(statusFile, time.Time{})
		m.sessionName = cmp.Or(session.Title, session.Goal, session.ID)
	}
}

func (m *Model) showMessage(message string, attr ui.Attr) { m.message, m.messageAttr = message, attr }

func (m *Model) current() *Entry { return m.openFolders[len(m.openFolders)-1] }

func (m *Model) currentPath() string {
	path := m.Root
	for _, folder := range m.openFolders[min(len(m.openFolders), 1):] {
		path = filepath.Join(path, folder.Name)
	}
	return path
}

func (m *Model) rescan(path string) tea.Cmd {
	progress := &Progress{}
	m.scanning = progress
	return tea.Batch(scanTick(), func() tea.Msg {
		tree, err := Scan(path, progress)
		return scannedMsg{path, tree, err}
	})
}

func scanTick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(time.Time) tea.Msg { return scanTickMsg{} })
}

// applyScan puts a scan of the root, or of the folder open, in place of what was there, and saves it.
func (m *Model) applyScan(msg scannedMsg) {
	m.scanning = nil
	if msg.err != nil {
		m.showMessage("Couldn't scan: "+msg.err.Error(), ui.Pair(ui.ContradictedColor))
		return
	}
	first := m.openFolders == nil
	if first || msg.path == m.Root {
		m.scan = SavedScan{Root: m.Root, ScannedAt: m.now(), Tree: msg.tree}
		m.openFolders = []*Entry{&m.scan.Tree}
	} else {
		folder := m.current()
		msg.tree.Name = folder.Name
		m.addToOpenFolders(msg.tree.Size-folder.Size, msg.tree.ChangedAt)
		*folder = msg.tree
	}
	m.marked = map[string]bool{}
	m.sortOpen()
	if first {
		m.choice = 0
	}
	m.free = freeSpace(m.Root)
	if err := m.scan.Save(); err != nil {
		m.showMessage("Couldn't save the scan: "+err.Error(), ui.Pair(ui.ContradictedColor))
	}
}

// addToOpenFolders adds delta to the size of every folder open, and makes changed their last change if later.
func (m *Model) addToOpenFolders(delta, changed int64) {
	for _, folder := range m.openFolders {
		folder.Size += delta
		folder.ChangedAt = max(folder.ChangedAt, changed)
	}
}

// sortOpen sorts the folder open, keeping the entry chosen chosen.
func (m *Model) sortOpen() {
	entries := m.current().Entries
	chosen := ""
	if m.choice < len(entries) {
		chosen = entries[m.choice].Name
	}
	slices.SortStableFunc(entries, func(a, b Entry) int {
		switch m.order {
		case byName:
			return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Name, b.Name))
		case byAge:
			return cmp.Or(cmp.Compare(a.ChangedAt, b.ChangedAt), cmp.Compare(a.Name, b.Name))
		}
		return cmp.Or(cmp.Compare(b.Size, a.Size), cmp.Compare(a.Name, b.Name))
	})
	m.choose(chosen)
}

func (m *Model) choose(name string) {
	m.choice = max(slices.IndexFunc(m.current().Entries, func(e Entry) bool { return e.Name == name }), 0)
}

func (m *Model) moveChoice(by int) {
	m.choice = min(max(m.choice+by, 0), max(len(m.current().Entries)-1, 0))
}

// targets are the entries a comment or a deletion is about: those marked, else the one chosen.
func (m *Model) targets() []string {
	var names []string
	for _, entry := range m.current().Entries {
		if m.marked[entry.Name] {
			names = append(names, entry.Name)
		}
	}
	if len(names) == 0 && m.choice < len(m.current().Entries) {
		names = []string{m.current().Entries[m.choice].Name}
	}
	return names
}

func (m *Model) entryNamed(name string) (int, *Entry) {
	entries := m.current().Entries
	i := slices.IndexFunc(entries, func(e Entry) bool { return e.Name == name })
	if i < 0 {
		return -1, nil
	}
	return i, &entries[i]
}

// describe is what a comment or a deletion is about: an entry's name, or how many entries.
func (m *Model) describe(names []string) string {
	if len(names) == 1 {
		_, entry := m.entryNamed(names[0])
		return displayName(*entry)
	}
	return strconv.Itoa(len(names)) + " entries"
}

func displayName(entry Entry) string {
	if entry.Folder {
		return entry.Name + "/"
	}
	return entry.Name
}

func (m *Model) listHeight() int { return max(m.height-listTop-1, 1) }

func (m *Model) press(key ui.Key) tea.Cmd {
	switch {
	case key.Is("ctrl+c"):
		return tea.Quit
	case m.picker != nil:
		m.pressInPicker(key)
		return nil
	case m.commenting:
		m.pressInComment(key)
		return nil
	case m.pendingDelete != nil:
		m.answerDelete(key.Text == "y")
		return nil
	case m.scanning != nil || m.openFolders == nil:
		if key.Is("q") {
			return tea.Quit
		}
		return nil
	}
	m.message = ""
	folder := m.current()
	switch {
	case key.Is("q"):
		return tea.Quit
	case key.Is("j", "down"):
		m.moveChoice(1)
	case key.Is("k", "up"):
		m.moveChoice(-1)
	case key.Is("pgdown"):
		m.moveChoice(m.listHeight())
	case key.Is("pgup"):
		m.moveChoice(-m.listHeight())
	case key.Is("home"):
		m.choice = 0
	case key.Is("end"):
		m.moveChoice(len(folder.Entries))
	case key.Is("l", "right") || key.IsEnter():
		if m.choice < len(folder.Entries) && folder.Entries[m.choice].Folder && !folder.Entries[m.choice].OtherDisk {
			m.openFolders = append(m.openFolders, &folder.Entries[m.choice])
			m.firstShown, m.marked = 0, map[string]bool{}
			m.sortOpen()
			m.choice = 0
		}
	case key.Is("h", "left"):
		if len(m.openFolders) > 1 {
			left := folder.Name
			m.openFolders = m.openFolders[:len(m.openFolders)-1]
			m.marked = map[string]bool{}
			m.sortOpen()
			m.choose(left)
		}
	case key.Is("space"):
		if m.choice < len(folder.Entries) {
			name := folder.Entries[m.choice].Name
			m.marked[name] = !m.marked[name]
			m.moveChoice(1)
		}
	case key.Is("esc"):
		m.marked = map[string]bool{}
	case key.Is("tab"):
		m.order = (m.order + 1) % sortOrder(len(sortNames))
		m.sortOpen()
	case key.Is("c") && len(folder.Entries) > 0:
		if m.statusFile == "" {
			m.commentAfterPicking = true
			m.openPicker()
		} else {
			m.commenting = true
		}
	case key.Is("d", "backspace", "delete") && len(folder.Entries) > 0:
		m.pendingDelete = m.targets()
	case key.Is("r"):
		return m.rescan(m.currentPath())
	case key.Is("s"):
		m.openPicker()
	case key.Is("T") && m.thin != nil && !m.thinning:
		m.thinning = true
		m.showMessage("Thinning Time Machine's local snapshots…", ui.Dim)
		thin := m.thin
		return func() tea.Msg {
			output, err := thin()
			return thinnedMsg{output, err}
		}
	}
	return nil
}

func (m *Model) openPicker() {
	current := ""
	if m.statusFile != "" {
		current = state.SessionIDOf(m.statusFile)
	}
	m.picker = &ui.SessionPicker{Sessions: sessionlist.Newest(50), CurrentID: current,
		EmptyText: "No session has written its status yet.", Hint: "↑↓ choose · Enter sends comments there · Esc closes"}
	if m.commentAfterPicking {
		m.picker.Hint = "Pick the session comments go to · Enter picks it · Esc closes"
	}
	m.picker.Choice = max(slices.IndexFunc(m.picker.Sessions, func(s sessionlist.Session) bool { return s.ID == current }), 0)
}

func (m *Model) pressInPicker(key ui.Key) {
	switch {
	case key.Is("up", "k"):
		m.picker.Move(-1)
	case key.Is("down", "j"):
		m.picker.Move(1)
	case key.Is("esc", "q"):
		m.picker, m.commentAfterPicking = nil, false
	case key.IsEnter() && len(m.picker.Sessions) > 0:
		m.setSession(state.StatusFile(m.picker.Sessions[m.picker.Choice].ID))
		m.picker, m.commenting, m.commentAfterPicking = nil, m.commentAfterPicking, false
	}
}

func (m *Model) pressInComment(key ui.Key) {
	switch {
	case key.Is("esc"):
		m.commenting = false
	case key.IsEnter():
		if typed := strings.TrimSpace(m.line.Draft); typed != "" {
			m.sendComment(typed)
		}
	default:
		m.line.Press(key, nil)
	}
}

// sendComment queues the comment for the session as an @disk request, with a line for each entry it
// is about.
func (m *Model) sendComment(typed string) {
	request := "@disk " + typed
	var paths []string
	for _, name := range m.targets() {
		_, entry := m.entryNamed(name)
		path := filepath.Join(m.currentPath(), name)
		kind := "file"
		if entry.Folder {
			kind = "folder"
		}
		request += fmt.Sprintf("\n%s · %s · %s · changed %s", path, FormatSize(entry.Size), kind, time.Unix(entry.ChangedAt, 0).Format("2006-01-02"))
		paths = append(paths, path)
	}
	state.AppendRequest(state.SessionFile(m.statusFile, "inbox"), request)
	m.line.MoveToHistory(typed)
	m.line.SaveDraft()
	recordComments(paths, state.SessionIDOf(m.statusFile), typed, m.now())
	for _, path := range paths {
		m.commented[path] = true
	}
	m.commenting, m.marked = false, map[string]bool{}
	m.showMessage("Sent to "+m.sessionName+".", ui.Pair(ui.AddedColor))
}

// answerDelete takes the answer to the y/n line: on yes, it deletes the entries asked for, logging
// each, and takes them off the scan. A folder with another disk mounted inside isn't deleted, since
// deleting it would reach into that disk.
func (m *Model) answerDelete(yes bool) {
	names := m.pendingDelete
	m.pendingDelete = nil
	if !yes {
		m.showMessage("Nothing deleted.", ui.Dim)
		return
	}
	dir := m.currentPath()
	var deleted int
	var freed int64
	var problems []string
	for _, name := range names {
		i, entry := m.entryNamed(name)
		if entry == nil {
			continue
		}
		if holdsOtherDisk(*entry) {
			problems = append(problems, displayName(*entry)+" has another disk mounted inside")
			continue
		}
		path := filepath.Join(dir, name)
		err := os.RemoveAll(path)
		var left Entry
		if err != nil {
			problems = append(problems, displayName(*entry)+": "+errorReason(err))
			if _, statErr := os.Lstat(path); statErr == nil {
				left, _ = Scan(path, &Progress{})
				left.Name = name
			}
		}
		gone := entry.Size - left.Size
		if left.Name == "" {
			folder := m.current()
			folder.Entries = slices.Delete(folder.Entries, i, i+1)
			deleted++
		} else {
			*entry = left
		}
		if gone > 0 || left.Name == "" {
			recordDeletion(path, gone, m.now())
		}
		freed += gone
		m.addToOpenFolders(-gone, m.now().Unix())
	}
	m.marked = map[string]bool{}
	m.moveChoice(0)
	m.free = freeSpace(m.Root)
	message, attr := fmt.Sprintf("Deleted %d %s, %s; %s free.", deleted, plural(deleted, "entry", "entries"), FormatSize(freed), FormatSize(m.free)), ui.Pair(ui.AddedColor)
	if len(problems) > 0 {
		message, attr = message+" Couldn't delete: "+strings.Join(problems, "; ")+".", ui.Pair(ui.ContradictedColor)
	}
	if err := m.scan.Save(); err != nil {
		message, attr = message+" Couldn't save the scan: "+err.Error(), ui.Pair(ui.ContradictedColor)
	}
	m.showMessage(message, attr)
}

func holdsOtherDisk(entry Entry) bool {
	return entry.OtherDisk || slices.ContainsFunc(entry.Entries, holdsOtherDisk)
}

func errorReason(err error) string {
	if pathErr, ok := err.(*os.PathError); ok {
		return pathErr.Err.Error()
	}
	return err.Error()
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func freeSpace(path string) int64 {
	var disk syscall.Statfs_t
	if syscall.Statfs(path, &disk) != nil {
		return 0
	}
	return int64(disk.Bavail) * int64(disk.Bsize)
}

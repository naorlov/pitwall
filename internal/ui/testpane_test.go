package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"pitwall/internal/plans"
	"pitwall/internal/ratelimits"
	"pitwall/internal/state"
)

const testWidth, testHeight = 60, 17

// testPane is the viewer as tests/test_viewer.py's tmux pane runs it, without the terminal: 60 columns
// by 17 rows, its keys decoded from the bytes the terminal would send, and its screen read off the
// frame, which is drawn again each time it is read, as the half-second tick would.
type testPane struct {
	t *testing.T
	// The pane's $HOME, and a directory of the test's own for what it works on, such as a repo.
	home, scratchDir string
	session          string
	// Whether the session's files sit side by side in the state dir, as before session folders.
	flat  bool
	model *Model
	// How far the pane's clock runs ahead of the real one; the changes are read in the background on it.
	clockOffset atomic.Int64
}

// sharedHome is the $HOME of the panes that run in parallel, each on a session of its own.
var sharedHome string

var sessionCount atomic.Int64

func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "pitwall-ui-test")
	if err == nil {
		sharedHome, err = filepath.EvalSymlinks(home)
	}
	if err == nil {
		err = makeHome(sharedHome)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// Off the user's settings, and off the repo the tests run in: git exports GIT_DIR inside a hook,
	// which would send the pane's git to the wrong repo.
	for _, name := range []string{
		"PITWALL_DIFF", "PITWALL_SELECTION", "PITWALL_SCROLL", "PITWALL_SIDE_BY_SIDE", "PITWALL_REVIEW_IN_STATUS", "KIMI_CODE_HOME",
		"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES",
		"GIT_COMMON_DIR", "GIT_NAMESPACE", "GIT_PREFIX", "GIT_CEILING_DIRECTORIES", "GIT_CONFIG", "GIT_CONFIG_PARAMETERS", "GIT_CONFIG_COUNT",
	} {
		os.Unsetenv(name)
	}
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("HOME", sharedHome)
	os.Setenv("XDG_STATE_HOME", "")
	// Keeps the tests' questions and plans from reaching the real notification centre.
	os.Setenv("PITWALL_NOTIFY", "off")
	os.Setenv("REX_BLOCK", "")
	code := m.Run()
	os.RemoveAll(sharedHome)
	os.Exit(code)
}

func makeHome(home string) error {
	for _, dir := range []string{".local/state/pitwall", ".claude", "bin"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			return err
		}
	}
	return nil
}

// newParallelTestPane makes a pane on a session of its own, with its files still to write, in parallel with
// the other tests; Open starts it on them.
func newParallelTestPane(t *testing.T) *testPane {
	t.Helper()
	t.Parallel()
	return &testPane{t: t, home: sharedHome, scratchDir: resolvedTempDir(t), session: fmt.Sprintf("test-%d", sessionCount.Add(1))}
}

// newTestPaneInItsOwnHome makes a pane in a $HOME of its own, for a test that sets the environment,
// such as a PITWALL_ setting or a command first on PATH, or writes what any session in the home would
// see, such as .claude/sessions or ~/.kimi-code. It runs alone, not in parallel.
func newTestPaneInItsOwnHome(t *testing.T) *testPane {
	t.Helper()
	home := resolvedTempDir(t)
	if err := makeHome(home); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	// Commands in the home's bin, such as a fake osascript, come before the real ones.
	t.Setenv("PATH", filepath.Join(home, "bin")+string(os.PathListSeparator)+os.Getenv("PATH"))
	return &testPane{t: t, home: home, scratchDir: home, session: "test"}
}

func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// StatusFile is the session's status file, in its folder under a project of the test's own, so that
// tests running side by side never share plans or artifacts.
func (p *testPane) StatusFile() string { return p.statusFileOf(p.session) }

func (p *testPane) statusFileOf(id string) string {
	if p.flat {
		return filepath.Join(state.Dir(), id+".md")
	}
	if dir := state.SessionDir(id); dir != "" {
		return filepath.Join(dir, state.StatusFileName)
	}
	return filepath.Join(state.ProjectDir("project-"+p.session), id, state.StatusFileName)
}

// SessionFile is the session's file named by suffix as a status file from before session folders
// had it beside it, such as ".plan" or ".inbox", where it is now: a plan in its project's plans, as
// plan.md for the single plan of then, <n>-plan.approved.md once decided; any other in its folder.
func (p *testPane) SessionFile(suffix string) string {
	p.t.Helper()
	if p.flat {
		return state.SessionFile(p.StatusFile(), strings.TrimPrefix(suffix, "."))
	}
	plansDir := plans.PlansDir(p.StatusFile())
	rest, isPlanFile := strings.CutPrefix(suffix, ".plan.")
	switch {
	case strings.HasPrefix(suffix, ".plans/"):
		return filepath.Join(plansDir, strings.TrimPrefix(suffix, ".plans/"))
	case suffix == ".plan":
		return filepath.Join(plansDir, "plan.md")
	case isPlanFile && !strings.HasPrefix(rest, "draft."):
		if number, decision, numbered := strings.Cut(rest, "."); numbered && strings.Trim(number, "0123456789") == "" {
			if decision != "approved" && decision != "rejected" {
				p.t.Fatalf("no file stands for %s in a project's plans", suffix)
			}
			return filepath.Join(plansDir, number+"-plan."+decision+".md")
		}
		return filepath.Join(plansDir, "plan."+rest)
	}
	return state.SessionFile(p.StatusFile(), strings.TrimPrefix(suffix, "."))
}

// Read is what the file at path holds; a test fails on a file that isn't there.
func (p *testPane) Read(path string) string {
	p.t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		p.t.Fatal(err)
	}
	return string(data)
}

func (p *testPane) Write(path, text string) {
	p.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		p.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		p.t.Fatal(err)
	}
}

// WriteSteps writes a status whose current step is Step 0, with count steps planned after it, and
// waiting under Waiting on you if it isn't empty.
func (p *testPane) WriteSteps(count int, waiting string) {
	p.t.Helper()
	var text strings.Builder
	text.WriteString("# Goal\nTest\n\n")
	if waiting != "" {
		fmt.Fprintf(&text, "# Waiting on you\n- %s\n\n", waiting)
	}
	text.WriteString("# Steps\n- [>] Step 0\n")
	for n := 1; n <= count; n++ {
		fmt.Fprintf(&text, "- [ ] Step %d\n", n)
	}
	p.Write(p.StatusFile(), text.String())
}

// FakeCommand puts a shell script called name first on the PATH of a pane in its own home.
func (p *testPane) FakeCommand(name, script string) {
	p.t.Helper()
	path := filepath.Join(p.home, "bin", name)
	p.Write(path, "#!/bin/sh\n"+script+"\n")
	if err := os.Chmod(path, 0o755); err != nil {
		p.t.Fatal(err)
	}
}

// Transcript is where Claude keeps the session's transcript when it works in project.
func (p *testPane) Transcript(project string) string {
	return filepath.Join(p.home, ".claude", "projects", project, p.session+".jsonl")
}

// Open starts the pane on the session's files, as `pitwall <session>` does, or again, as after a restart.
func (p *testPane) Open() *testPane { return p.OpenSession(p.session) }

func (p *testPane) OpenSession(id string) *testPane {
	p.model = New(p.statusFileOf(id))
	if p.home == sharedHome {
		// Off the settings of the panes running beside it in the same home.
		p.model.splitView, p.model.settingsFile = map[string]bool{}, filepath.Join(p.scratchDir, "settings.json")
		p.model.usageView, p.model.usagePlace, p.model.projectPlace = ratelimits.Views[0], ratelimits.Places[0], projectPlaces[0]
	}
	// A read of the changes still running in the background writes git objects into the test's
	// repo, so the repo's temporary directory can't be removed until it ends.
	model := p.model
	p.t.Cleanup(func() { model.changes.WaitForRead() })
	p.model.now = func() time.Time { return time.Now().Add(time.Duration(p.clockOffset.Load())) }
	p.send(tea.WindowSizeMsg{Width: testWidth, Height: testHeight})
	return p
}

// Resize gives the pane another size, as a terminal resized does.
func (p *testPane) Resize(width, height int) { p.send(tea.WindowSizeMsg{Width: width, Height: height}) }

// Advance moves the pane's clock on by d.
func (p *testPane) Advance(d time.Duration) { p.clockOffset.Add(int64(d)) }

func (p *testPane) send(msg tea.Msg) { p.model.Update(msg) }

// Type sends text as the terminal would send it typed: its runes as keys, and any mouse report in it
// as the mouse.
func (p *testPane) Type(text string) {
	p.t.Helper()
	var decoder uv.EventDecoder
	for buf := []byte(text); len(buf) > 0; {
		n, event := decoder.Decode(buf)
		if n == 0 {
			p.t.Fatalf("can't decode %q", buf)
		}
		buf = buf[n:]
		switch event := event.(type) {
		case uv.KeyPressEvent:
			p.send(tea.KeyPressMsg(event))
		case uv.MouseClickEvent:
			p.send(tea.MouseClickMsg(event))
		case uv.MouseReleaseEvent:
			p.send(tea.MouseReleaseMsg(event))
		case uv.MouseMotionEvent:
			p.send(tea.MouseMotionMsg(event))
		case uv.MouseWheelEvent:
			p.send(tea.MouseWheelMsg(event))
		default:
			p.t.Fatalf("%q decodes as %T, which a terminal doesn't send as typing", text, event)
		}
	}
}

// keyBytes are what tmux sends for the key names its send-keys takes, as an xterm does.
var keyBytes = map[string]string{
	"Enter": "\r", "Escape": "\x1b", "BSpace": "\x7f", "Tab": "\t", "BTab": "\x1b[Z", "Space": " ",
	"Up": "\x1b[A", "Down": "\x1b[B", "Right": "\x1b[C", "Left": "\x1b[D",
	"Home": "\x1b[1~", "End": "\x1b[4~", "DC": "\x1b[3~",
	// Shift+Enter as the kitty keyboard protocol sends it, and Alt+Enter as Escape and Enter.
	"S-Enter": "\x1b[13;2u", "M-Enter": "\x1b\r",
	"PageUp": "\x1b[5~", "PPage": "\x1b[5~", "PageDown": "\x1b[6~", "NPage": "\x1b[6~",
}

var arrowFinals = map[string]string{"Up": "A", "Down": "B", "Right": "C", "Left": "D"}

// The xterm modifier parameter of S-, M- and C- and their sums.
var modifierParameters = map[string]int{"S-": 2, "M-": 3, "M-S-": 4, "C-": 5, "C-S-": 6, "C-M-": 7}

// Press sends keys named as tmux names them: Enter, C-t, S-Down, M-y and so on. A name that isn't a key
// is typed, as tmux does.
func (p *testPane) Press(keys ...string) {
	p.t.Helper()
	for _, key := range keys {
		p.Type(bytesOfKey(key))
	}
}

func bytesOfKey(key string) string {
	if bytes, ok := keyBytes[key]; ok {
		return bytes
	}
	if m := regexp.MustCompile(`^((?:[CMS]-)+)(Up|Down|Right|Left)$`).FindStringSubmatch(key); m != nil {
		if parameter, ok := modifierParameters[m[1]]; ok {
			return fmt.Sprintf("\x1b[1;%d%s", parameter, arrowFinals[m[2]])
		}
	}
	if letter, ok := strings.CutPrefix(key, "C-S-"); ok && len(letter) == 1 {
		// As the kitty keyboard protocol sends it, which tells it apart from C- alone.
		return fmt.Sprintf("\x1b[%d;6u", letter[0])
	}
	if letter, ok := strings.CutPrefix(key, "C-"); ok && len(letter) == 1 {
		return string(rune(letter[0] & 0x1f))
	}
	if letter, ok := strings.CutPrefix(key, "M-"); ok && len(letter) == 1 {
		return "\x1b" + letter
	}
	return key
}

// ShiftClick is Click with Shift held.
func (p *testPane) ShiftClick(x, y int) {
	p.t.Helper()
	p.Type(fmt.Sprintf("\x1b[<4;%d;%dM\x1b[<4;%d;%dm", x+1, y+1, x+1, y+1))
}

// Paste sends text as a bracketed paste.
func (p *testPane) Paste(text string) { p.send(tea.PasteMsg{Content: text}) }

// Click presses and releases the left button on column x of row y, counted from 0.
func (p *testPane) Click(x, y int) {
	p.t.Helper()
	p.Type(fmt.Sprintf("\x1b[<0;%d;%dM\x1b[<0;%d;%dm", x+1, y+1, x+1, y+1))
}

// Rows are the screen's rows as tmux captures them: without the spaces that end them, and the
// no-break spaces the changes view glues counts with read as spaces.
func (p *testPane) Rows() []string {
	p.model.render()
	screen := p.model.frame.screen
	rows := make([]string, screen.Height)
	for y := range rows {
		rows[y] = strings.TrimRight(strings.ReplaceAll(screen.Text(y), " ", " "), " ")
	}
	return rows
}

func (p *testPane) Text() string { return strings.Join(p.Rows(), "\n") }

// WaitFor waits for the screen to match, for what the pane reads in the background, such as the
// changes, and returns it.
func (p *testPane) WaitFor(matches func(text string) bool) string {
	p.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		text := p.Text()
		if matches(text) {
			return text
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("the screen never matched:\n%s", text)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// inputBoxRow is which row of rows is the first of the draft in the input box at the bottom, or -1.
func inputBoxRow(rows []string) int {
	for i := len(rows) - 2; i >= 0; i-- {
		if strings.HasPrefix(rows[i], "╭─") {
			return i + 1
		}
	}
	return -1
}

func (p *testPane) InputLine() string {
	p.t.Helper()
	// The first row of the draft in the input box, the lowest box on the screen, its sides left out;
	// the glyph alone while the box shows its placeholder.
	rows := p.Rows()
	for i := len(rows) - 1; i >= 0; i-- {
		row := strings.TrimSpace(strings.Trim(strings.TrimSpace(rows[i]), "│"))
		if strings.HasPrefix(row, "❯") || strings.HasPrefix(row, "? ") {
			if glyph, rest, _ := strings.Cut(row, " "); rest == "request · / command · @N a line" {
				return glyph
			}
			return row
		}
	}
	p.t.Fatalf("no input line on the screen:\n%s", p.Text())
	return ""
}

// SelectedRow is the first row below the tabs drawn in reverse, without the marks the gutter may draw
// on it: ◀ for the hidden file list, ↑↓ for more lines; or empty if none is.
func (p *testPane) SelectedRow() string {
	rows := p.Rows()
	screen := p.model.frame.screen
	for y := 1; y < screen.Height; y++ {
		for _, c := range screen.rows[y] {
			if c.attr&Reverse != 0 {
				row := []rune(rows[y])
				if len(row) > 0 && strings.ContainsRune("◀↑↓", row[0]) {
					row = row[1:]
				}
				return strings.TrimSpace(string(row))
			}
		}
	}
	return ""
}

// HighlightedRows are the rows with a cell drawn in reverse.
func (p *testPane) HighlightedRows() []string {
	rows := p.Rows()
	var highlighted []string
	for _, y := range p.highlightedYs() {
		highlighted = append(highlighted, rows[y])
	}
	return highlighted
}

// highlightedYs are the indexes of the rows with a cell drawn in reverse, as last drawn.
func (p *testPane) highlightedYs() []int {
	var ys []int
	for y, row := range p.model.frame.screen.rows {
		if slices.ContainsFunc(row, func(c cell) bool { return c.attr&Reverse != 0 }) {
			ys = append(ys, y)
		}
	}
	return ys
}

// AttrOf is how the first cell of part on row y is drawn.
func (p *testPane) AttrOf(y int, part string) Attr {
	p.t.Helper()
	row := p.Rows()[y]
	at := strings.Index(row, part)
	if at < 0 {
		p.t.Fatalf("no %q on row %d: %q", part, y, row)
	}
	return p.model.frame.screen.rows[y][DisplayWidth(row[:at])].attr
}

// Cursor is where the frame puts the terminal's cursor, column then row.
func (p *testPane) Cursor() (int, int) {
	p.Rows()
	return p.model.frame.screen.CursorX, p.model.frame.screen.CursorY
}

func (p *testPane) Title() string {
	p.Rows()
	return p.model.title
}

// yOfRowWith is the index of the first of rows that holds part.
func yOfRowWith(t *testing.T, rows []string, part string) int {
	t.Helper()
	for y, row := range rows {
		if strings.Contains(row, part) {
			return y
		}
	}
	t.Fatalf("no row holds %q:\n%s", part, strings.Join(rows, "\n"))
	return -1
}

func contains(parts ...string) func(string) bool {
	return func(text string) bool {
		for _, part := range parts {
			if !strings.Contains(text, part) {
				return false
			}
		}
		return true
	}
}

// The mouse reports an xterm sends for these, at column 10 of row 5.
const (
	wheelUp   = "\x1b[<64;10;5M"
	wheelDown = "\x1b[<65;10;5M"
)

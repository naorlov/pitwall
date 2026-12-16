package garage

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"pitwall/internal/state"
	"pitwall/internal/ui"
)

// testGarage is garage open on a temp tree, with its state and a session's in a temp dir: big, a file
// of 400 kB, photos/, a folder of 200 kB in two files, and notes.txt, of 10 kB.
type testGarage struct {
	t     *testing.T
	m     *Model
	root  string
	inbox string
	quit  bool
}

var testNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func newTestGarage(t *testing.T, withSession bool) *testGarage {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KIMI_CODE_HOME", "")
	root := t.TempDir()
	writeFileOf(t, filepath.Join(root, "big"), 400_000, testNow.Add(-3*time.Hour))
	writeFileOf(t, filepath.Join(root, "photos", "a.jpg"), 120_000, testNow.Add(-400*24*time.Hour))
	writeFileOf(t, filepath.Join(root, "photos", "b.jpg"), 80_000, testNow.Add(-400*24*time.Hour))
	writeFileOf(t, filepath.Join(root, "notes.txt"), 10_000, testNow.Add(-90*24*time.Hour))
	os.Chtimes(filepath.Join(root, "photos"), testNow.Add(-500*24*time.Hour), testNow.Add(-500*24*time.Hour))
	statusFile := filepath.Join(state.Dir(), "home", "zz-test-session", state.StatusFileName)
	os.MkdirAll(filepath.Dir(statusFile), 0o755)
	os.WriteFile(statusFile, []byte("# Goal\nClean the disk\n\n# Steps\n- [>] one\n"), 0o644)
	g := &testGarage{t: t, root: root, inbox: state.SessionFile(statusFile, "inbox")}
	if !withSession {
		statusFile = ""
	}
	g.open(statusFile)
	return g
}

// open starts garage again on the tree, as a new run would.
func (g *testGarage) open(statusFile string) {
	g.m = New(g.root, statusFile)
	g.m.now = func() time.Time { return testNow }
	g.m.width, g.m.height = 200, 16
	g.run(g.m.Init())
}

func (g *testGarage) run(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, cmd := range msg {
			g.run(cmd)
		}
	case tea.QuitMsg:
		g.quit = true
	case scanTickMsg, nil:
	default:
		_, next := g.m.Update(msg)
		g.run(next)
	}
}

func (g *testGarage) Press(keys ...string) {
	g.t.Helper()
	named := map[string]rune{"enter": tea.KeyEnter, "tab": tea.KeyTab, "esc": tea.KeyEscape, "backspace": tea.KeyBackspace,
		"delete": tea.KeyDelete, "up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight}
	for _, key := range keys {
		msg := tea.KeyPressMsg{Code: named[key]}
		switch {
		case key == "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		case msg.Code == 0:
			msg = tea.KeyPressMsg{Code: []rune(key)[0], Text: key}
		}
		_, cmd := g.m.Update(msg)
		g.run(cmd)
	}
}

func (g *testGarage) Type(text string) {
	for _, r := range text {
		g.Press(string(r))
	}
}

func (g *testGarage) Rows() []string {
	screen := g.m.draw()
	rows := make([]string, screen.Height)
	for y := range rows {
		rows[y] = strings.TrimRight(screen.Text(y), " ")
	}
	return rows
}

func (g *testGarage) Text() string { return strings.Join(g.Rows(), "\n") }

// RowOf is the row the entry named is on, -1 when it isn't shown.
func (g *testGarage) RowOf(name string) int {
	return slices.IndexFunc(g.Rows(), func(row string) bool { return strings.HasPrefix(nameIn(row), name) })
}

// nameIn is what a row shows from the name's column on.
func nameIn(row string) string {
	runes := []rune(row)
	return string(runes[min(nameColumn, len(runes)):])
}

func (g *testGarage) Chosen() string {
	screen := g.m.draw()
	for y := listTop; y < screen.Height; y++ {
		if screen.AttrAt(y, nameColumn)&ui.Reverse != 0 {
			return strings.TrimRight(nameIn(screen.Text(y)), " ")
		}
	}
	return ""
}

func (g *testGarage) mustContain(texts ...string) {
	g.t.Helper()
	text := g.Text()
	for _, want := range texts {
		if !strings.Contains(text, want) {
			g.t.Fatalf("no %q on the screen:\n%s", want, text)
		}
	}
}

func TestTheFolderShowsItsEntriesBiggestFirstWithSizeBarShareAgeAndName(t *testing.T) {
	g := newTestGarage(t, true)
	// Only macOS has snapshots to thin, so the test gives every platform some.
	g.m.thin = func() (string, error) { return "", nil }
	total := FormatSize(g.m.scan.Tree.Size)
	g.mustContain(g.root+"/  "+total, "scanned 0m ago · comments go to Clean the disk", "␣ mark", "T thin snapshots")
	big, photos, notes := g.RowOf("big"), g.RowOf("photos/"), g.RowOf("notes.txt")
	if big != listTop || photos != listTop+1 || notes != listTop+2 {
		t.Fatalf("not biggest first:\n%s", g.Text())
	}
	row := g.Rows()[big]
	if !strings.Contains(row, "██████████") || !strings.Contains(row, "%") || !strings.Contains(row, "3h") {
		t.Fatalf("big's row lacks its bar, share or age: %q", row)
	}
	if photosRow := g.Rows()[photos]; !strings.Contains(photosRow, "13mo") {
		t.Fatalf("photos' age isn't its newest file's: %q", photosRow)
	}
	if g.Chosen() != "big" {
		t.Fatalf("the first entry isn't chosen but %q", g.Chosen())
	}
	g.m.width = 60
	if header := g.Rows()[0]; !strings.HasPrefix(header, "…") || !strings.Contains(header, filepath.Base(g.root)+"/  "+total) {
		t.Fatalf("a path too long for the header isn't cut from its start: %q", header)
	}
	g.m.width, g.m.height = 3, 2
	g.Press("c")
	g.Rows()
	g.Press("esc", "s")
	g.Rows()
}

func TestNcdusKeysAndArrowsMoveInAndOutOfFolders(t *testing.T) {
	g := newTestGarage(t, true)
	g.Press("j", "l")
	g.mustContain(filepath.Join(g.root, "photos") + "/")
	if g.Chosen() != "a.jpg" {
		t.Fatalf("%q is chosen in photos", g.Chosen())
	}
	g.Press("h")
	if g.Chosen() != "photos/" {
		t.Fatalf("back out, %q is chosen rather than the folder left", g.Chosen())
	}
	g.Press("up", "down", "right")
	g.mustContain(filepath.Join(g.root, "photos") + "/")
	g.Press("left", "k", "j", "enter")
	g.mustContain(filepath.Join(g.root, "photos") + "/")
	g.Press("left")
	if g.Chosen() != "photos/" {
		t.Fatalf("the arrows and Enter didn't move as j, k and l: %q is chosen", g.Chosen())
	}
	g.Press("j", "l")
	if g.Chosen() != "notes.txt" {
		t.Fatal("l opened a file")
	}
}

func TestTabSortsByNameThenAgeThenSizeAgain(t *testing.T) {
	g := newTestGarage(t, true)
	g.Press("tab")
	if g.RowOf("big") != listTop || g.RowOf("notes.txt") != listTop+1 || !strings.Contains(g.Text(), "sort: name") {
		t.Fatalf("not by name:\n%s", g.Text())
	}
	g.Press("tab")
	if g.RowOf("photos/") != listTop || g.RowOf("big") != listTop+2 {
		t.Fatalf("not oldest first:\n%s", g.Text())
	}
	g.Press("tab")
	if g.RowOf("big") != listTop || !strings.Contains(g.Text(), "sort: size") {
		t.Fatalf("not back to size:\n%s", g.Text())
	}
}

func TestACommentIsQueuedAsAnAtDiskRequestAndMarksItsEntries(t *testing.T) {
	g := newTestGarage(t, true)
	g.Press("space", "space")
	g.Press("c")
	g.mustContain("Comment on 2 entries → Clean the disk")
	g.Type("move to basilisk")
	g.Press("enter")
	inbox, err := os.ReadFile(g.inbox)
	if err != nil {
		t.Fatal(err)
	}
	photos := g.m.scan.Tree.Entries[1]
	want := state.IndentRequestLines("@disk move to basilisk\n" +
		filepath.Join(g.root, "big") + " · " + FormatSize(g.m.scan.Tree.Entries[0].Size) + " · file · changed 2026-12-15\n" +
		filepath.Join(g.root, "photos") + " · " + FormatSize(photos.Size) + " · folder · changed " + time.Unix(photos.ChangedAt, 0).Format("2006-01-02"))
	if string(inbox) != want+"\n" {
		t.Fatalf("queued %q, want %q", inbox, want)
	}
	g.mustContain("Sent to Clean the disk.")
	g.open(g.m.statusFile)
	for _, name := range []string{"big", "photos/"} {
		if row := g.Rows()[g.RowOf(name)]; !strings.Contains(row, "•") {
			t.Fatalf("%s isn't marked commented after a restart: %q", name, row)
		}
	}
	if row := g.Rows()[g.RowOf("notes.txt")]; strings.Contains(row, "•") {
		t.Fatalf("notes.txt is marked commented: %q", row)
	}
}

func TestWithNoSessionCommentingOpensTheSessionPickerFirst(t *testing.T) {
	g := newTestGarage(t, false)
	g.mustContain("no session for comments: c asks for one")
	g.Press("c")
	g.mustContain("Sessions", "Clean the disk", "Pick the session comments go to")
	g.Press("enter")
	g.mustContain("Comment on big → Clean the disk", "comments go to Clean the disk")
	g.Type("drop it")
	g.Press("enter")
	if inbox, _ := os.ReadFile(g.inbox); !strings.HasPrefix(string(inbox), "@disk drop it\n") {
		t.Fatalf("queued %q", inbox)
	}
}

func TestDeletingAsksFirstAndAnyKeyButYCancels(t *testing.T) {
	g := newTestGarage(t, true)
	big := filepath.Join(g.root, "big")
	size := onDisk(t, big)
	for _, key := range []string{"d", "backspace", "delete"} {
		g.Press(key)
		g.mustContain("Delete big, " + FormatSize(size) + "? y/n")
		g.Press("n")
		g.mustContain("Nothing deleted.")
		if _, err := os.Stat(big); err != nil {
			t.Fatalf("%s then n deleted it", key)
		}
	}
	total := g.m.scan.Tree.Size
	g.Press("backspace", "y")
	if _, err := os.Stat(big); !os.IsNotExist(err) || g.RowOf("big") >= 0 {
		t.Fatalf("y didn't delete big:\n%s", g.Text())
	}
	if g.m.scan.Tree.Size != total-size || g.Chosen() != "photos/" {
		t.Fatalf("the total is %d, not %d, or %q is chosen", g.m.scan.Tree.Size, total-size, g.Chosen())
	}
	log, _ := os.ReadFile(DeletionLogPath())
	if !strings.HasSuffix(string(log), "\t"+FormatSize(size)+"\t"+big+"\n") || !strings.HasPrefix(string(log), "2026-12-15T12:00:00Z\t") {
		t.Fatalf("deleted.log has %q", log)
	}
	g.open(g.m.statusFile)
	if g.RowOf("big") >= 0 {
		t.Fatal("the saved scan still has big")
	}
}

func TestMarkedEntriesAreDeletedTogether(t *testing.T) {
	g := newTestGarage(t, true)
	g.Press("j", "space", "space", "d")
	g.mustContain("Delete 2 entries, ")
	g.Press("y")
	g.mustContain("Deleted 2 entries")
	for _, name := range []string{"photos", "notes.txt"} {
		if _, err := os.Stat(filepath.Join(g.root, name)); !os.IsNotExist(err) {
			t.Fatalf("%s is still there", name)
		}
	}
	if _, err := os.Stat(filepath.Join(g.root, "big")); err != nil {
		t.Fatal("big, unmarked, was deleted")
	}
}

func TestAFolderHoldingAnotherDisksFolderIsntDeleted(t *testing.T) {
	g := newTestGarage(t, true)
	photos := &g.m.scan.Tree.Entries[1]
	photos.Entries = append(photos.Entries, Entry{Name: "mounted", Folder: true, OtherDisk: true})
	g.Press("j", "d", "y")
	g.mustContain("photos/ has another disk mounted inside")
	if _, err := os.Stat(filepath.Join(g.root, "photos", "a.jpg")); err != nil {
		t.Fatal("photos was deleted")
	}
}

func TestRScansTheFolderShownAgain(t *testing.T) {
	g := newTestGarage(t, true)
	g.Press("j", "l")
	writeFileOf(t, filepath.Join(g.root, "photos", "c.jpg"), 500_000, testNow)
	before := g.m.scan.Tree.Size
	g.Press("r")
	if g.RowOf("c.jpg") != listTop {
		t.Fatalf("the new file isn't shown first:\n%s", g.Text())
	}
	if g.m.scan.Tree.Size <= before {
		t.Fatal("the root's total didn't grow")
	}
	g.open(g.m.statusFile)
	if g.RowOf("photos/") != listTop {
		t.Fatalf("photos, now the biggest, isn't first:\n%s", g.Text())
	}
	g.Press("l")
	if g.RowOf("c.jpg") < 0 {
		t.Fatalf("the rescan wasn't saved:\n%s", g.Text())
	}
}

func TestTThinsSnapshotsWhereThereAreSome(t *testing.T) {
	g := newTestGarage(t, true)
	thinned := 0
	g.m.thin = func() (string, error) { thinned++; return "Thinned local snapshots:", nil }
	g.Press("T")
	if thinned != 1 {
		t.Fatalf("thinned %d times", thinned)
	}
	g.mustContain("Snapshots thinned; ")
	g.m.thin = nil
	g.Press("esc")
	if strings.Contains(g.Text(), "thin snapshots") {
		t.Fatal("T is offered with no snapshots to thin")
	}
	g.Press("T")
}

func TestSizesAreShownInDecimalUnitsAsFinderShowsThem(t *testing.T) {
	for size, want := range map[int64]string{0: "0 B", 999: "999 B", 1000: "1.0 kB", 812_000: "812 kB", 1_234_567_890: "1.2 GB", 76_900_000_000: "77 GB"} {
		if got := FormatSize(size); got != want {
			t.Errorf("FormatSize(%d) = %q, want %q", size, got, want)
		}
	}
}

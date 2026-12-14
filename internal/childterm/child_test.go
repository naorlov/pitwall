package childterm

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/creack/pty"
)

func start(t *testing.T, script string, width, height int) *Child {
	t.Helper()
	child, err := Start(exec.Command("sh", "-c", script), width, height)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(child.End)
	return child
}

func screenText(child *Child) string {
	width, height := child.Size()
	var rows []string
	for y := range height {
		var row strings.Builder
		for x := range width {
			if cell := child.CellAt(x, y); cell != nil {
				row.WriteString(cell.Content)
			}
		}
		rows = append(rows, strings.TrimRight(row.String(), " "))
	}
	return strings.Join(rows, "\n")
}

func waitForScreen(t *testing.T, child *Child, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(screenText(child), want) {
		if time.Now().After(deadline) {
			t.Fatalf("the screen never showed %q:\n%s", want, screenText(child))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func waitForExit(t *testing.T, child *Child) {
	t.Helper()
	select {
	case <-child.Exited():
	case <-time.After(5 * time.Second):
		t.Fatal("the child never exited")
	}
}

func TestTheScreenShowsWhatTheChildPrints(t *testing.T) {
	child := start(t, `printf 'hello\r\nworld'; sleep 10`, 20, 5)
	waitForScreen(t, child, "hello\nworld")
}

func TestKeysReachTheChild(t *testing.T) {
	child := start(t, `read line; printf 'got %s' "$line"; sleep 10`, 20, 5)
	for _, r := range "hi" {
		child.SendKey(uv.KeyPressEvent{Code: r, Text: string(r)})
	}
	child.SendKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitForScreen(t, child, "got hi")
}

func TestAResizeReachesTheChild(t *testing.T) {
	child := start(t, `read line; stty size; sleep 10`, 20, 5)
	child.Resize(30, 7)
	child.SendKey(uv.KeyPressEvent{Code: uv.KeyEnter})
	waitForScreen(t, child, "7 30")
	if width, height := child.Size(); width != 30 || height != 7 {
		t.Fatalf("the screen is %dx%d, not 30x7", width, height)
	}
}

func TestEndStopsTheChild(t *testing.T) {
	child := start(t, `sleep 100`, 20, 5)
	child.End()
	waitForExit(t, child)
}

func TestExitedClosesWhenTheChildExitsByItself(t *testing.T) {
	child := start(t, `exit 0`, 20, 5)
	waitForExit(t, child)
}

// The pane restarted on new code adopts the terminal of the Claude it started: here a test process
// of its own, handed the terminal as fd 3, stands for the restarted pane.
func TestAnAdoptedChildIsDrawnAndTakesKeys(t *testing.T) {
	if pid := os.Getenv("CHILDTERM_ADOPTED_PID"); pid != "" {
		n, _ := strconv.Atoi(pid)
		child, err := Adopt(3, n, 20, 5)
		if err != nil {
			t.Fatal(err)
		}
		child.SendKey(uv.KeyPressEvent{Code: 'x', Text: "x"})
		child.SendKey(uv.KeyPressEvent{Code: uv.KeyEnter})
		waitForScreen(t, child, "got x")
		return
	}
	cmd := exec.Command("sh", "-c", `read line; printf 'got %s' "$line"; sleep 10`)
	terminal, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: 20, Rows: 5})
	if err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	adopter := exec.Command(os.Args[0], "-test.run=^TestAnAdoptedChildIsDrawnAndTakesKeys$")
	adopter.Env = append(os.Environ(), fmt.Sprintf("CHILDTERM_ADOPTED_PID=%d", cmd.Process.Pid))
	adopter.ExtraFiles = []*os.File{terminal}
	if output, err := adopter.CombinedOutput(); err != nil {
		t.Fatalf("%v:\n%s", err, output)
	}
}

func TestTheChildsClipboardWritesAreKeptAndClipboardReadsAreNot(t *testing.T) {
	child := start(t, `printf '\033]52;c;?\007\033]52;c;aGk=\007done'; sleep 5`, 20, 3)
	waitForScreen(t, child, "done")
	if got := child.TakeClipboardWrites(); len(got) != 1 || got[0] != "52;c;aGk=" {
		t.Fatalf("kept %q", got)
	}
	if got := child.TakeClipboardWrites(); len(got) != 0 {
		t.Fatalf("kept %q again", got)
	}
}

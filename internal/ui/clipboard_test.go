package ui

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// pressKeepingClipboardWrites presses key as Press does, but straight to the pane's keys, so the clipboard writes it
// queues are still there to read rather than handed to the terminal.
func (p *testPane) pressKeepingClipboardWrites(name string) {
	p.Text()
	p.model.press(Key{Name: name})
}

// copied is what the pane last queued for the terminal's clipboard, decoded, or "" with nothing queued.
func (p *testPane) copied() string {
	p.t.Helper()
	writes := p.model.pendingClipboardWrites
	p.model.pendingClipboardWrites = nil
	if len(writes) == 0 {
		return ""
	}
	body, ok := strings.CutPrefix(writes[len(writes)-1], "\x1b]52;c;")
	if !ok || !strings.HasSuffix(body, "\a") {
		p.t.Fatalf("not an OSC 52 write: %q", writes[len(writes)-1])
	}
	text, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(body, "\a"))
	if err != nil {
		p.t.Fatal(err)
	}
	return string(text)
}

func TestCtrlCCopiesTheLinesSelectedAsThePlanHasThemAndDoesNotEndThePane(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("Down", "Down", "S-Down", "S-Down", "S-Down")
	p.pressKeepingClipboardWrites("ctrl+c")
	if got, want := p.copied(), "Keep the plan apart from the status.\n\n## Open questions\n- [ ] Keep every approved plan?\n- [x] Name of the file"; got != want {
		t.Fatalf("copied %q, want %q", got, want)
	}
	if p.model.quitting || p.model.pendingQuitKey != "" {
		t.Fatal("Ctrl+C with lines selected counts towards ending the pane")
	}
	p.WaitFor(contains("copied 5 lines"))
}

func TestSlashCopyCopiesTheWholeTextShownWithOrWithoutASelection(t *testing.T) {
	p := paneWithPlan(t)
	p.Press("Down")
	p.Type("/copy all")
	p.pressKeepingClipboardWrites("enter")
	if got := p.copied(); got != strings.TrimRight(testPlan, "\n") {
		t.Fatalf("/copy all copied %q", got)
	}
	p.Press("C-r")
	p.Type("/copy")
	p.pressKeepingClipboardWrites("enter")
	if got := p.copied(); got != strings.TrimRight(testPlan, "\n") {
		t.Fatalf("/copy with no selection copied %q", got)
	}
}

func TestCopyingStatusLinesTakesThemFromTheFileWithTheirMarks(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Goal\nShip it\n\n# Steps\n- [>] Build\n  - [x] Compile\n  - [ ] Link\n- [ ] Test\n")
	p.Open()
	p.WaitFor(contains("Link"))
	p.Press("C-r")
	for i := 0; !strings.Contains(p.SelectedRow(), "Compile"); i++ {
		if i == 10 {
			t.Fatalf("never selects Compile:\n%s", p.Text())
		}
		p.Press("Down")
	}
	p.Press("S-Down")
	p.pressKeepingClipboardWrites("ctrl+c")
	if got, want := p.copied(), "  - [x] Compile\n  - [ ] Link"; got != want {
		t.Fatalf("copied %q, want %q", got, want)
	}
}

func TestACopyTooLongForTmuxIsNotSentTruncated(t *testing.T) {
	t.Setenv("TMUX", "/tmp/tmux-test,1,0")
	m := &Model{now: time.Now}
	m.copyToClipboard(strings.Repeat("x", tmuxCopyLimitBytes+1))
	if len(m.pendingClipboardWrites) != 0 || !strings.HasPrefix(m.footerNote, "too long to copy") {
		t.Fatalf("sent %d writes, footer %q", len(m.pendingClipboardWrites), m.footerNote)
	}
}

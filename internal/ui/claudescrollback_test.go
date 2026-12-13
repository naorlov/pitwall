package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// openClaudeWithLongOutput shows the Claude tab with a Claude without mouse reporting that, once the tab has
// given it its size, prints more lines than fit, then "ready", keeps what it is sent in sent, and
// prints two more lines once the file more exists. It turns echo off before "ready": a key sent on
// seeing it could otherwise arrive while echo is still on, and be echoed onto the screen.
func (p *testPane) openClaudeWithLongOutput() (sent, more string) {
	p.t.Helper()
	sent, more, sized := filepath.Join(p.scratchDir, "sent"), filepath.Join(p.scratchDir, "more"), filepath.Join(p.scratchDir, "sized")
	waitFor := func(file string) string { return fmt.Sprintf(`while [ ! -e %q ]; do sleep 0.02; done`, file) }
	p.WriteSteps(1, "")
	p.OpenWithClaude(fmt.Sprintf(`%s; for i in $(seq 1 100); do printf 'line %%d\r\n' $i; done; stty raw -echo; printf ready; (%s; printf '\r\nlater 1\r\nlater 2') & cat > %q`,
		waitFor(sized), waitFor(more), sent))
	p.Press("C-S-t")
	p.Rows()
	os.WriteFile(sized, nil, 0o644)
	p.WaitFor(contains("ready"))
	return sent, more
}

func (p *testPane) wheel(up bool) {
	p.t.Helper()
	button, inside := 65, p.model.frame.claudeScreen.Min
	if up {
		button = 64
	}
	p.Type(fmt.Sprintf("\x1b[<%d;%d;%dM", button, inside.X+2, inside.Y+2))
}

func TestTheWheelScrollsBackThroughTheOutputOfAClaudeWithoutMouseReporting(t *testing.T) {
	p := newParallelTestPane(t)
	p.openClaudeWithLongOutput()
	p.wheel(true)
	p.wheel(true)
	text := p.Text()
	if !contains("line 95", "↑ 6 lines")(text) || strings.Contains(text, "line 96") || strings.Contains(text, "ready") {
		t.Fatalf("two turns of the wheel up don't show the output 6 lines back, marked:\n%s", text)
	}
	p.wheel(false)
	if text := p.Text(); !contains("line 98", "↑ 3 lines")(text) || strings.Contains(text, "line 99") {
		t.Fatalf("a turn of the wheel down doesn't go 3 lines forward:\n%s", text)
	}
	p.wheel(false)
	p.wheel(false)
	if text := p.Text(); !contains("ready")(text) || strings.Contains(text, "↑") {
		t.Fatalf("the wheel down past the bottom doesn't show Claude's screen as it is:\n%s", text)
	}
}

func TestAKeyTypedToClaudeScrollsItsViewBackToTheBottom(t *testing.T) {
	p := newParallelTestPane(t)
	sent, _ := p.openClaudeWithLongOutput()
	p.wheel(true)
	p.Press("C-k", "x")
	if text := p.Text(); !contains("line 100")(text) || strings.Contains(text, "↑") {
		t.Fatalf("a key typed to Claude left its view scrolled back:\n%s", text)
	}
	waitForFile(t, sent, "x")
}

func TestOutputWhileScrolledBackKeepsTheViewWhereItIs(t *testing.T) {
	p := newParallelTestPane(t)
	_, more := p.openClaudeWithLongOutput()
	p.wheel(true)
	before := p.Rows()
	os.WriteFile(more, nil, 0o644)
	p.WaitFor(contains("↑ 5 lines"))
	after := p.Rows()
	for y := range before {
		if before[y] != after[y] && !strings.Contains(after[y], "↑") {
			t.Fatalf("output while scrolled back moved the view:\n%s\n\nto\n%s", strings.Join(before, "\n"), strings.Join(after, "\n"))
		}
	}
}

func TestTheWheelGoesToAClaudeWithMouseReportingAndLeavesItsViewAtTheBottom(t *testing.T) {
	p := newParallelTestPane(t)
	sent := filepath.Join(p.scratchDir, "sent")
	p.openClaudeTab(mouseRecorder(sent, true))
	p.wheel(true)
	if text := p.Text(); strings.Contains(text, "↑") {
		t.Fatalf("the wheel scrolled back the view of a Claude that takes the mouse:\n%s", text)
	}
	waitForFile(t, sent, "\x1b[<64;2;2M")
}

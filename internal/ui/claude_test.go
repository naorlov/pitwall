package ui

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"pitwall/internal/agents"
	"pitwall/internal/childterm"
	"pitwall/internal/hooks"
	"pitwall/internal/state"
)

// OpenWithClaude starts the pane as `pitwall` does when it starts Claude itself, with script in Claude's place.
func (p *testPane) OpenWithClaude(script string) *testPane {
	p.t.Helper()
	return p.OpenWithAgent("claude", p.session, script)
}

// OpenWithAgent starts the pane as `pitwall claude` or `pitwall kimi` does, on session, with script in
// the agent's place; /agent starts sleep 30 in the place of the agent it names.
func (p *testPane) OpenWithAgent(agent, session, script string) *testPane {
	p.t.Helper()
	child, err := childterm.Start(exec.Command("sh", "-c", script), 80, 24)
	if err != nil {
		p.t.Fatal(err)
	}
	p.t.Cleanup(child.End)
	p.model = NewWithAgent(state.StatusFile(session), child, agent)
	p.model.StartAgent = func(agent, dir, resumeSessionID string) (*childterm.Child, string, error) {
		started, err := childterm.Start(exec.Command("sleep", "30"), 80, 24)
		if err == nil {
			p.t.Cleanup(started.End)
		}
		if resumeSessionID != "" && resumeSessionID != ResumeLastSession {
			return started, resumeSessionID, err
		}
		return started, map[string]string{"claude": p.session, "kimi": agents.KimiPendingSessionID}[agent], err
	}
	model := p.model
	p.t.Cleanup(func() { model.changes.WaitForRead() })
	p.model.now = func() time.Time { return time.Now().Add(time.Duration(p.clockOffset.Load())) }
	p.send(tea.WindowSizeMsg{Width: testWidth, Height: testHeight})
	return p
}

func (p *testPane) WaitToQuit() {
	p.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !p.model.quitting; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			p.t.Fatal("the pane never quit")
		}
		p.send(tickMsg(time.Now()))
	}
}

func TestThePaneQuitsWhenTheClaudeItStartedExits(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.OpenWithClaude("exit 0")
	p.WaitToQuit()
}

func TestCtrlCTwiceEndsTheClaudeThePaneStarted(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.OpenWithClaude("sleep 30")
	p.Press("C-c")
	if p.model.quitting {
		t.Fatal("one Ctrl+C ended Claude")
	}
	p.WaitFor(func(text string) bool { return strings.Contains(text, "Ctrl+C again ends Claude") })
	p.Press("x", "C-c")
	if p.model.quitting {
		t.Fatal("a Ctrl+C after another key ended Claude")
	}
	p.Press("C-c")
	if !p.model.quitting {
		t.Fatal("Ctrl+C twice didn't end Claude")
	}
}

// SetClaudeStatus writes the record Claude Code keeps of its process, saying it is busy, idle or waiting.
func (p *testPane) SetClaudeStatus(status string) {
	p.t.Helper()
	record := filepath.Join(p.home, ".claude", "sessions", fmt.Sprintf("%d.json", p.model.claude.PID()))
	p.Write(record, fmt.Sprintf(`{"sessionId": %q, "status": %q}`, p.session, status))
	p.t.Cleanup(func() { os.Remove(record) })
}

// typingRecorder stands in for Claude: it turns on bracketed paste and keeps what it is sent in file.
func typingRecorder(file string) string {
	return fmt.Sprintf(`stty raw -echo; printf '\033[?2004h'; cat > %q`, file)
}

// echoingRecorder is a typingRecorder that also shows what it is sent after a ❯, as Claude's input does,
// and never clears it.
func echoingRecorder(file string) string {
	return fmt.Sprintf(`stty raw -echo; printf '\033[?2004h\033[?7l❯ '; tee %q`, file)
}

// echoClearingRecorder is an echoingRecorder whose input empties once the paste of pasteLength bytes is followed
// by Enter, as Claude's does once it sends a message.
func echoClearingRecorder(file string, pasteLength int) string {
	return fmt.Sprintf(`stty raw -echo; printf '\033[?2004h\033[?7l❯ '; head -c %d | tee %q; head -c 1 >> %q; printf '\r\033[2K❯ '; cat >> %q`, pasteLength, file, file, file)
}

// pastedRequests is what the pane pastes into Claude for requests.
func pastedRequests(requests string) string {
	return "\x1b[200~" + hooks.InboxHeader + "\n" + requests + "\x1b[201~"
}

// RenderUntilFileHolds draws the pane until path holds want, as the half-second tick would.
func (p *testPane) RenderUntilFileHolds(path, want string) {
	p.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		p.Rows()
		text, _ := os.ReadFile(path)
		if string(text) == want {
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("%s holds %q, not %q", path, text, want)
		}
	}
}

func waitForFile(t *testing.T, path, want string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		text, _ := os.ReadFile(path)
		if string(text) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s holds %q, not %q", path, text, want)
		}
	}
}

func TestARequestIsTypedIntoTheClaudeThePaneStartedAsOnePastedMessage(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	typed := filepath.Join(p.scratchDir, "typed")
	pasted := pastedRequests("use a dataclass")
	p.OpenWithClaude(echoClearingRecorder(typed, len(pasted)))
	p.SetClaudeStatus("busy")
	p.Type("use a dataclass")
	p.Press("Enter")
	p.RenderUntilFileHolds(typed, pasted+"\r")
	if inbox, _ := os.ReadFile(p.SessionFile(".inbox")); len(inbox) > 0 {
		t.Fatalf("the inbox still holds %q", inbox)
	}
	if delivered := p.Read(p.SessionFile(".delivered")); delivered != "use a dataclass\n" {
		t.Fatalf("delivered = %q", delivered)
	}
}

func TestRequestsWaitWhileClaudeWaitsForAKey(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	typed := filepath.Join(p.scratchDir, "typed")
	pasted := pastedRequests("first\nsecond")
	p.OpenWithClaude(echoClearingRecorder(typed, len(pasted)))
	p.SetClaudeStatus("waiting")
	p.Type("first")
	p.Press("Enter")
	p.Type("second")
	p.Press("Enter")
	p.Rows()
	time.Sleep(100 * time.Millisecond)
	if text, _ := os.ReadFile(typed); len(text) > 0 {
		t.Fatalf("typed while Claude waited for a key: %q", text)
	}
	p.SetClaudeStatus("idle")
	p.RenderUntilFileHolds(typed, pasted+"\r")
}

func TestEnterAfterPastedRequestsWaitsUntilClaudesInputShowsThemAndStopsOnceItEmpties(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	typed := filepath.Join(p.scratchDir, "typed")
	pasted := pastedRequests("one")
	p.OpenWithClaude(echoClearingRecorder(typed, len(pasted)))
	p.SetClaudeStatus("idle")
	p.Type("one")
	p.Press("Enter")
	p.RenderUntilFileHolds(typed, pasted+"\r")
	p.WaitFor(func(string) bool { return !claudeInputShowsRequests(p.model.claude) })
	p.Advance(5 * time.Second)
	p.Rows()
	p.Rows()
	time.Sleep(100 * time.Millisecond)
	if text := p.Read(typed); text != pasted+"\r" {
		t.Fatalf("Enter pressed again once the requests were sent: %q", strings.TrimPrefix(text, pasted))
	}
}

func TestEnterIsPressedAgainWhileTheRequestsStayInClaudesInputAtMostThreeTimes(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	typed := filepath.Join(p.scratchDir, "typed")
	pasted := pastedRequests("one")
	p.OpenWithClaude(echoingRecorder(typed))
	p.SetClaudeStatus("idle")
	p.Type("one")
	p.Press("Enter")
	p.RenderUntilFileHolds(typed, pasted+"\r")
	p.Rows()
	if text := p.Read(typed); text != pasted+"\r" {
		t.Fatalf("Enter pressed again at once: %q", strings.TrimPrefix(text, pasted))
	}
	for range 5 {
		p.Advance(time.Second)
		p.Rows()
	}
	time.Sleep(100 * time.Millisecond)
	if text := p.Read(typed); text != pasted+"\r\r\r" {
		t.Fatalf("Enter not pressed three times in all: %q", strings.TrimPrefix(text, pasted))
	}
}

func TestEnterIsPressedAnywayWhenClaudesInputNeverShowsThePaste(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	typed := filepath.Join(p.scratchDir, "typed")
	pasted := pastedRequests("one")
	p.OpenWithClaude(typingRecorder(typed))
	p.SetClaudeStatus("idle")
	p.Type("one")
	p.Press("Enter")
	p.Rows()
	waitForFile(t, typed, pasted)
	p.Rows()
	time.Sleep(100 * time.Millisecond)
	if text := p.Read(typed); text != pasted {
		t.Fatalf("Enter pressed before the paste showed: %q", strings.TrimPrefix(text, pasted))
	}
	p.Advance(pasteShowTimeout)
	p.RenderUntilFileHolds(typed, pasted+"\r")
}

func TestTheClaudeTabShowsTheScreenOfTheClaudeThePaneStarted(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.OpenWithClaude(`printf 'hello from \033[1;31mClaude\033[0m'; sleep 30`)
	p.WaitFor(contains("Step 0"))
	if !strings.Contains(p.Rows()[0], "Claude") {
		t.Fatalf("no Claude tab:\n%s", p.Text())
	}
	p.Press("C-S-t")
	text := p.WaitFor(contains("hello from Claude"))
	if strings.Contains(text, "Step 0") {
		t.Fatalf("the Claude tab shows the status too:\n%s", text)
	}
	if render := p.model.frame.screen.Render(); !strings.Contains(render, "1;31mClaude") {
		t.Fatalf("Claude's colours are lost: %q", render)
	}
}

func TestAPaneFollowingAClaudeElsewhereHasNoClaudeTab(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.Open()
	if text := p.WaitFor(contains("Step 0")); strings.Contains(strings.Split(text, "\n")[0], "Claude") {
		t.Fatalf("a Claude tab with no Claude to show:\n%s", text)
	}
}

func TestClaudesTerminalIsAsBigAsTheInsideOfItsBorder(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.OpenWithClaude(`trap 'clear; stty size' WINCH; stty size; while :; do sleep 0.05; done`)
	p.Press("C-S-t")
	p.WaitFor(contains(fmt.Sprintf("%d %d", p.model.frame.claudeHeight, testWidth-2)))
	if p.model.frame.claudeHeight < testHeight-8 || p.model.frame.claudeHeight >= testHeight {
		t.Fatalf("Claude's terminal has %d rows in a pane of %d", p.model.frame.claudeHeight, testHeight)
	}
}

func TestAClaudeWaitingForAKeyIsShownOnTopUnderWaitingOnYouAndOnItsTab(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.OpenWithClaude("sleep 30")
	p.SetClaudeStatus("waiting")
	text := p.WaitFor(contains("Claude waits for a key"))
	if !strings.Contains(text, "WAITING ON YOU") || !strings.Contains(p.Rows()[0], "Claude ●") {
		t.Fatalf("not shown under Waiting on you and on the tab:\n%s", text)
	}
	if attr := p.AttrOf(0, "●"); attr != Pair(WaitingColor)|Bold {
		t.Errorf("the tab's dot is drawn %v", attr)
	}
	p.SetClaudeStatus("busy")
	if text := p.WaitFor(func(text string) bool { return !strings.Contains(text, "Claude waits") }); strings.Contains(text, "WAITING ON YOU") {
		t.Fatalf("still waiting on you once Claude moved on:\n%s", text)
	}
}

func TestWhileClaudeWaitsCtrlTGoesToItsTabWhereKeysGoToClaude(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	typed := filepath.Join(p.scratchDir, "typed")
	p.OpenWithClaude(typingRecorder(typed))
	p.SetClaudeStatus("waiting")
	p.WaitFor(contains("Claude waits for a key"))
	p.Press("C-t")
	if p.model.tab != "Claude" {
		t.Fatalf("Ctrl+T went to %s", p.model.tab)
	}
	p.Press("2", "Enter")
	waitForFile(t, typed, "2\r")
	if strings.Contains(p.InputLine(), "2") {
		t.Fatalf("the keys went to the input line too: %q", p.InputLine())
	}
	p.SetClaudeStatus("busy")
	p.Rows()
	p.Press("x")
	if !strings.Contains(p.InputLine(), "x") {
		t.Fatalf("once Claude moved on, keys still went to it: %q", p.InputLine())
	}
}

func TestSlashClaudeOpensTheTabWhereCtrlKHandsEveryKeyToClaudeUntilCtrlKAgain(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	typed := filepath.Join(p.scratchDir, "typed")
	p.OpenWithClaude(typingRecorder(typed))
	p.SetClaudeStatus("idle")
	p.Type("/claude")
	p.Press("Enter")
	if p.model.tab != "Claude" {
		t.Fatalf("/claude went to %s", p.model.tab)
	}
	p.Press("C-k")
	p.WaitFor(contains("Ctrl+K gives them back"))
	if screen := p.model.frame.screen; !p.model.frame.cursorShown || screen.CursorY != 4 || screen.CursorX != 1 {
		t.Fatalf("the cursor isn't Claude's, at the top left of its screen: %v at %d, %d", p.model.frame.cursorShown, screen.CursorY, screen.CursorX)
	}
	p.Press("a", "C-t", "C-c")
	waitForFile(t, typed, "a\x14\x03")
	if p.model.quitting || p.model.tab != "Claude" {
		t.Fatal("a key handed to Claude was the pane's too")
	}
	p.Type("hold this")
	p.Press("C-k")
	p.Press("b")
	if !strings.Contains(p.InputLine(), "b") {
		t.Fatalf("after Ctrl+K again, keys still went to Claude: %q", p.InputLine())
	}
}

func TestSlashCdRenameAndNewAreTypedIntoClaudeAsItsOwnCommands(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	typed := filepath.Join(p.scratchDir, "typed")
	p.OpenWithClaude(typingRecorder(typed))
	p.Type("/cd ~/src")
	p.Press("Enter")
	p.Type("/rename fix the build")
	p.Press("Enter")
	p.Type("/new")
	p.Press("Enter")
	waitForFile(t, typed, "/cd ~/src\r/rename fix the build\r/clear\r")
}

func TestTheClaudeTabsBorderShowsTheDirectoryClaudeLastWorkedIn(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	transcript := p.Transcript("-work-app")
	p.Write(transcript, `{"type": "user", "cwd": "/work/app"}`+"\n")
	p.OpenWithClaude("sleep 30")
	p.Press("C-S-t")
	p.WaitFor(contains("╭─ /work/app ─"))
	p.Append(transcript, `{"type": "user", "cwd": "/work/app/sub"}`+"\n")
	p.WaitFor(contains("╭─ /work/app/sub ─"))
}

func TestCtrlKAndCtrlCInTheRussianLayoutReachThePaneAndClaude(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	typed := filepath.Join(p.scratchDir, "typed")
	p.OpenWithClaude(typingRecorder(typed))
	p.SetClaudeStatus("idle")
	p.Type("/claude")
	p.Press("Enter")
	// Ctrl+л and Ctrl+с, as the kitty keyboard protocol sends them without the English key.
	p.Type("\x1b[1083;5u")
	p.WaitFor(contains("Ctrl+K gives them back"))
	p.Type("\x1b[1089;5u")
	waitForFile(t, typed, "\x03")
}

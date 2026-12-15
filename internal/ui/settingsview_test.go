package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"pitwall/internal/ratelimits"
	"pitwall/internal/state"
	"pitwall/internal/statesync"
)

// makeSyncRepo makes the pane's state dir look like a repo pitwall sync set up, with last as how the
// last sync went and the timer on or off, without running git.
func (p *testPane) makeSyncRepo(last string, timerOn bool) {
	p.t.Helper()
	p.Write(filepath.Join(state.Dir(), ".git", "config"), "[core]\n\tbare = false\n[remote \"origin\"]\n\turl = git@example.com:someone/state.git\n")
	p.Write(statesync.LastSyncFile(state.Dir()), last)
	if timerOn {
		for path := range statesync.TimerFiles(runtime.GOOS, p.home, "", nil) {
			p.Write(path, "")
		}
	}
}

// pressAndRun presses key and runs what the press left to run once the frame is drawn, as the
// program would, returning what that sent back.
func (p *testPane) pressAndRun(key string) tea.Msg {
	p.t.Helper()
	msgs, err := decodeTyping(bytesOfKey(key))
	if err != nil || len(msgs) != 1 {
		p.t.Fatalf("%q: %v", key, err)
	}
	_, cmd := p.model.Update(msgs[0])
	if cmd == nil {
		p.t.Fatalf("%s started nothing", key)
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		// The pending commands come last in the batch; the others name the terminal and ring its bell.
		return batch[len(batch)-1]()
	}
	return msg
}

func TestSettingsShowsHowSyncStandsOverTheTabAndEscGoesBackToIt(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(1, "")
	failedAt := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	syncedAt := time.Now().Add(-time.Hour).UTC().Format(time.RFC3339)
	p.makeSyncRepo(`{"synced_at":"`+syncedAt+`","failed_at":"`+failedAt+`","error":"git fetch origin: exit status 128\nssh: connect to host example.com port 22: Connection refused"}`, true)
	p.Open()
	p.Resize(60, 50)
	p.Type("/changes")
	p.Press("Enter")
	p.Type("/settings")
	p.Press("Enter")
	text := p.WaitFor(contains("─ Settings", "Remote git@example.com:someone/state.git", "Timer: on, every two minutes", "Settings: shared with other machines", "synced 1h0"))
	for _, want := range []string{"Failed 1m ago:", "git fetch origin: exit status 128", "port 22: Connection", "Choices", "Rate limits worded as window"} {
		if !strings.Contains(text, want) {
			t.Errorf("the view lacks %q:\n%s", want, text)
		}
	}
	if y := yOfRowWith(t, p.Rows(), "port 22: Connection"); p.AttrOf(y, "port 22: Connection")&Pair(ContradictedColor) == 0 {
		t.Error("the failure isn't red")
	}
	p.Press("Escape")
	if text := p.Text(); strings.Contains(text, "─ Settings") || p.model.tab != "Changes" {
		t.Fatalf("Esc didn't go back to the Changes tab:\n%s", text)
	}
}

func TestSettingsRedrawsAsASyncEnds(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(1, "")
	p.makeSyncRepo(`{"failed_at":"`+time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)+`","error":"no network"}`, false)
	p.Open()
	p.Resize(60, 50)
	p.Type("/settings")
	p.Press("Enter")
	p.WaitFor(contains("Sync now · never synced", "Timer: off", "no network"))
	p.Write(statesync.LastSyncFile(state.Dir()), `{"synced_at":"`+time.Now().UTC().Format(time.RFC3339)+`"}`)
	text := p.WaitFor(contains("Sync now · synced 0s ago"))
	if strings.Contains(text, "no network") {
		t.Fatalf("the failure still shows after a sync went through:\n%s", text)
	}
}

func TestEnterOnAChoiceInSettingsChangesItAsItsCommandDoes(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(1, "")
	p.Open()
	p.Resize(60, 50)
	p.Type("/settings")
	p.Press("Enter")
	p.WaitFor(contains("Not set up: pitwall sync init <remote>", "❯ Rate limits worded as window"))
	p.Press("Enter")
	p.WaitFor(contains("❯ Rate limits worded as " + ratelimits.Views[1]))
	if saved := readSettings(p.model.settingsFile); saved.UsageView != ratelimits.Views[1] {
		t.Fatalf("settings.json has %q", saved.UsageView)
	}
	p.Press("Down", "Down", "Down", "Enter")
	p.WaitFor(contains("❯ Look for new pitwall commits: off"))
	if saved := readSettings(p.model.settingsFile); saved.UpdateCheck == nil || *saved.UpdateCheck {
		t.Fatal("turning the update check off isn't saved")
	}
	if p.model.settingsView == nil {
		t.Fatal("Enter on a choice closed the view")
	}
}

func TestSyncNowAndTheTimerRunPitwallSyncFromSettings(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(1, "")
	p.makeSyncRepo(`{}`, false)
	p.Open()
	p.Resize(60, 50)
	var ran [][]string
	p.model.RunPitwall = func(args ...string) (string, error) {
		ran = append(ran, args)
		if len(args) > 1 && args[1] == "timer" {
			return "Wrote x\npitwall sync: systemctl --user daemon-reload: Failed to connect to bus\n", os.ErrPermission
		}
		return "", nil
	}
	p.Type("/settings")
	p.Press("Enter")
	p.WaitFor(contains("❯ Sync now · never synced", "/sync-now"))
	done := p.pressAndRun("Enter")
	if !slices.Equal(ran[0], []string{"sync"}) {
		t.Fatalf("ran %v", ran)
	}
	p.WaitFor(contains("Sync now · syncing…"))
	p.send(done)
	p.WaitFor(contains("Sync now · never synced"))
	p.Press("Down")
	done = p.pressAndRun("Enter")
	if !slices.Equal(ran[1], []string{"sync", "timer", "on"}) {
		t.Fatalf("ran %v", ran)
	}
	p.send(done)
	text := p.WaitFor(contains("to connect to bus"))
	if strings.Contains(text, "Wrote x") {
		t.Fatalf("more than the reason shows:\n%s", text)
	}
}

func TestSettingsOnANarrowShortPaneKeepsTheLineChosenInView(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.WriteSteps(1, "")
	p.makeSyncRepo(`{}`, true)
	p.Open()
	p.Resize(52, 14)
	p.Type("/settings")
	p.Press("Enter")
	p.WaitFor(contains("─ Settings", "❯ Sync now", "Esc closes"))
	p.Press("Down", "Down", "Down", "Down", "Down", "Down")
	text := p.WaitFor(contains("❯ Look for new pitwall commits", "Esc closes"))
	for _, row := range p.Rows() {
		if DisplayWidth(row) > 52 {
			t.Fatalf("a row is wider than the pane:\n%s", text)
		}
	}
}

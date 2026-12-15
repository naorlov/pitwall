package ui

import (
	"fmt"
	"os"
	"strings"
	"time"

	"pitwall/internal/selfupdate"
	"pitwall/internal/state"

	tea "charm.land/bubbletea/v2"
)

const (
	firstUpdateCheckDelay = time.Minute
	updateCheckPeriod     = 6 * time.Hour
	// paneRestartTimeout is how long /update waits for another pane to come back on the new code.
	paneRestartTimeout = time.Minute
)

// updateState is what the pane knows of its own clone: how it stood at the last check, and what
// /update is doing.
type updateState struct {
	// clone is the clone the pane's binary was built in, and headAtStart its commit when the pane started.
	clone, headAtStart string
	checked            bool
	status             selfupdate.UpstreamStatus
	running            bool
	failure            string
}

type updateCheckDueMsg struct{}

type updateCheckedMsg struct {
	status selfupdate.UpstreamStatus
	ok     bool
}

type updateFailedMsg struct{ reason string }

// updatedMsg ends /update: the clone is current and built, and the other panes restarted but
// those in notRestarted.
type updatedMsg struct{ notRestarted []int }

func newUpdateState(clone string) updateState {
	if clone == "" {
		return updateState{}
	}
	return updateState{clone: clone, headAtStart: selfupdate.Head(clone)}
}

func (m *Model) scheduleUpdateCheck(after time.Duration) tea.Cmd {
	if m.update.clone == "" || !m.updateCheckOn {
		return nil
	}
	return tea.Tick(after, func(time.Time) tea.Msg { return updateCheckDueMsg{} })
}

func (m *Model) checkForUpdate() tea.Cmd {
	clone, now := m.update.clone, m.now()
	return func() tea.Msg {
		selfupdate.Fetch(clone)
		status, ok := selfupdate.Check(clone)
		selfupdate.RecordCheck(clone, selfupdate.LastCheck{At: now, Status: status, OK: ok})
		return updateCheckedMsg{status, ok}
	}
}

// startUpdate pulls the clone when it can, or builds it again as it is, then restarts the other
// panes on it and this one.
func (m *Model) startUpdate() tea.Cmd {
	if m.update.clone == "" {
		m.pendingBuild = true
		return nil
	}
	if m.update.running {
		return nil
	}
	m.update.running, m.update.failure = true, ""
	clone, logFile := m.update.clone, state.SessionFile(m.path, "update.log")
	return func() tea.Msg {
		if status, ok := selfupdate.Check(clone); ok && status.CanPull() {
			log, err := os.Create(logFile)
			if err != nil {
				return updateFailedMsg{err.Error()}
			}
			err = selfupdate.Install(clone, nil, log, log)
			log.Close()
			if err != nil {
				return updateFailedMsg{firstLineOfLog(logFile, err)}
			}
		} else if output, err := selfupdate.Build(clone); err != nil {
			lines := strings.Split(strings.TrimSpace(string(output)), "\n")
			return builtMsg{lines[max(0, len(lines)-3):]}
		}
		var notRestarted []int
		for _, pid := range selfupdate.OtherPanes(clone) {
			if !selfupdate.RestartPane(pid, paneRestartTimeout) {
				notRestarted = append(notRestarted, pid)
			}
		}
		return updatedMsg{notRestarted}
	}
}

// firstLineOfLog is the first line install.sh wrote, which says what failed, or else err.
func firstLineOfLog(logFile string, err error) string {
	if text, readErr := os.ReadFile(logFile); readErr == nil {
		if line, _, _ := strings.Cut(strings.TrimSpace(string(text)), "\n"); line != "" {
			return line
		}
	}
	return err.Error()
}

func (m *Model) handleUpdateMsg(msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case updateCheckDueMsg:
		return m.checkForUpdate()
	case updateCheckedMsg:
		if msg.ok {
			m.update.checked, m.update.status = true, msg.status
		}
		return m.scheduleUpdateCheck(updateCheckPeriod)
	case updateFailedMsg:
		m.update.running, m.update.failure = false, msg.reason
	case updatedMsg:
		m.update.running = false
		if len(msg.notRestarted) > 0 {
			m.panesNotRestartedNote = fmt.Sprintf("pitwall: pane %s didn't restart", joinPIDs(msg.notRestarted))
		}
		m.reload()
	}
	return nil
}

func joinPIDs(pids []int) string {
	words := make([]string, len(pids))
	for i, pid := range pids {
		words[i] = fmt.Sprint(pid)
	}
	return strings.Join(words, ", ")
}

// updateWords is the footer's note on pitwall's own code: an update under way or failed, newer code
// in the clone than the pane runs, or commits upstream. failed is a note to show before the keys.
func (m *Model) updateWords() (words string, failed bool) {
	u := m.update
	switch {
	case u.running:
		return "pitwall: updating…", false
	case u.failure != "":
		return "pitwall: update failed: " + u.failure, true
	case m.panesNotRestartedNote != "":
		return m.panesNotRestartedNote, true
	case !u.checked:
		return "", false
	case u.headAtStart != "" && u.status.Head != u.headAtStart:
		return "pitwall: clone has newer code · /update", false
	case u.status.CanPull():
		return fmt.Sprintf("pitwall: %s · /update", newCommitsWords(u.status.Behind)), false
	case u.status.Behind > 0:
		return fmt.Sprintf("pitwall: %s upstream", newCommitsWords(u.status.Behind)), false
	}
	return "", false
}

func newCommitsWords(n int) string {
	if n == 1 {
		return "1 new commit"
	}
	return fmt.Sprintf("%d new commits", n)
}

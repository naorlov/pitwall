package ui

import (
	"strings"
	"time"

	"pitwall/internal/resume"
	"pitwall/internal/status"
)

// ResumeRows is the line above the status or plan while the session waits for its usage limit to reset.
func ResumeRows(wait resume.Wait, now time.Time, width int) []HeaderRow {
	at := wait.FireAt().Local().Format("15:04")
	text := "Usage limit · resumes " + at + " (in " + FormatAge(max(wait.FireAt().Sub(now).Seconds(), 0)) + ")"
	if wait.Off {
		text = "Usage limit · resets " + at + " · won't resume"
	}
	return []HeaderRow{{{strings.Repeat(" ", LabelGutterWidth) + text, Pair(CurrentColor) | Bold}}, {{strings.Repeat("─", width), Dim}}}
}

// windowLabel names the window a wait is on, for the step that waits on it.
func windowLabel(window string) string {
	if window == "7d" {
		return "weekly"
	}
	return "5-hour"
}

// markWaitingOnLimit shows the session's current step paused, waiting for the limit to reset.
func markWaitingOnLimit(s *status.Status, wait resume.Wait) {
	for i, step := range s.Steps {
		if step.State == ">" && !step.IsHandedOver() {
			s.Steps[i].State = "~"
			s.Steps[i].Substeps = append(s.Steps[i].Substeps, status.Step{State: "~", Text: "waiting for the " + windowLabel(wait.Window) + " limit to reset"})
			return
		}
	}
}

// queueResumeWhenDue queues the request that resumes the session once its wait is over, and notifies when
// the wait starts and when it ends in a request.
func (m *Model) queueResumeWhenDue(agentName string) (resume.Wait, bool) {
	wait, waiting := resume.Read(m.path)
	notify := func(message string) {
		if m.notifyLevel != "off" {
			Notify(message, agentName)
			m.pendingBell = true
		}
	}
	if waiting && !wait.ResetsAt.Equal(m.notifiedResetAt) {
		m.notifiedResetAt = wait.ResetsAt
		notify("Usage limit reached · resumes " + wait.FireAt().Local().Format("15:04"))
	}
	if waiting && !wait.Off && !m.now().Before(wait.FireAt()) {
		if resume.Fire(m.path, m.now()) {
			notify("Usage limit reset · " + agentName + " carries on")
		}
		return resume.Wait{}, false
	}
	return wait, waiting
}

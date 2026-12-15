package ui

import (
	"fmt"
	"strings"
	"time"

	"pitwall/internal/sessionlist"
)

// SessionPicker is a list of sessions in a box, to pick one: the past sessions of the directory that
// /sessions opens over the tab, to take one up in the agent's place, or those garage can send
// comments to.
type SessionPicker struct {
	Sessions []sessionlist.Session
	Choice   int
	// CurrentID is the session in use, marked "this".
	CurrentID string
	// EmptyText is what the box says with no sessions, and Hint, under the list, what its keys do.
	EmptyText, Hint string
	// cannotSwitchAgent is a pane following an agent it didn't start, which it can't replace.
	cannotSwitchAgent bool
}

func (m *Model) openSessionPicker() {
	cannotSwitchAgent := m.claude == nil || m.StartAgent == nil
	hint := "↑↓ choose · Enter takes it up · Esc closes"
	if cannotSwitchAgent {
		hint = "Esc closes · this pane didn't start its agent, so can't swap it"
	}
	m.sessionPicker = &SessionPicker{
		Sessions:          sessionlist.In(m.workingDirectory(), false),
		CurrentID:         m.sessionID(),
		EmptyText:         "No past session of this directory.",
		Hint:              hint,
		cannotSwitchAgent: cannotSwitchAgent,
	}
}

// Move moves the choice up or down a session.
func (p *SessionPicker) Move(by int) {
	p.Choice = min(max(p.Choice+by, 0), max(len(p.Sessions)-1, 0))
}

// pressInSessionPicker handles the keys the list takes, and says whether it took the key.
func (m *Model) pressInSessionPicker(key Key) bool {
	p := m.sessionPicker
	switch {
	case key.Is("up", "down"):
		p.Move(direction(key))
	case key.Is("esc"):
		m.sessionPicker = nil
	case key.IsEnter():
		if p.cannotSwitchAgent || len(p.Sessions) == 0 || p.Sessions[p.Choice].ID == p.CurrentID {
			return true
		}
		picked := p.Sessions[p.Choice]
		m.sessionPicker = nil
		m.askToSwitchAgent(agentSwitch{agent: picked.Agent, resumeSessionID: picked.ID, live: picked.Live})
	default:
		return false
	}
	return true
}

// Rows are the sessions in a box width wide and at most height tall, two rows each, scrolled to the
// one chosen.
func (p *SessionPicker) Rows(width, height int, now time.Time) []BoxRow {
	inner := width - 4
	var body []BoxRow
	if len(p.Sessions) == 0 {
		body = append(body, BoxRow{p.EmptyText, Dim})
	}
	shown := max((height-4)/2, 1)
	first := min(max(p.Choice-shown+1, 0), max(len(p.Sessions)-shown, 0))
	for n, session := range p.Sessions[first:min(first+shown, len(p.Sessions))] {
		chosen := first+n == p.Choice
		mark, attr := " ", Attr(0)
		if chosen {
			mark, attr = "❯", Pair(ItemNumberColor)|Bold
		}
		tags := []string{session.Agent, sessionlist.Ago(session.LastActive, now)}
		switch {
		case session.ID == p.CurrentID:
			tags = append(tags, "this")
		case session.Live:
			tags = append(tags, "live")
		}
		right := " " + strings.Join(tags, " · ")
		title := session.Title
		if title == "" {
			title = session.ID
		}
		left := cutToWidth(mark+" "+title, inner-DisplayWidth(right))
		body = append(body, BoxRow{leftJustify(left, inner-DisplayWidth(right)) + right, attr})
		progress := ""
		if session.StepCount > 0 {
			progress = fmt.Sprintf(" %d/%d", session.StepsDone, session.StepCount)
		}
		if session.QuestionCount > 0 {
			progress += " ?"
		}
		goal := cutToWidth("  "+session.Goal, inner-DisplayWidth(progress))
		body = append(body, BoxRow{leftJustify(goal, inner-DisplayWidth(progress)) + progress, Dim})
	}
	body = append(body, BoxRow{}, BoxRow{cutToWidth(p.Hint, inner), Dim})
	return boxRows("Sessions", body, width)
}

package ui

import (
	"time"

	"pitwall/internal/agents"
)

type sessionRunning struct {
	running bool
	asked   time.Time
}

// isRunning is whether the session runs, asked at most every few seconds, since it reads every
// Claude Code process's record.
func (m *Model) isRunning(sessionID string) bool {
	if known, ok := m.sessionsRunning[sessionID]; ok && m.now().Sub(known.asked) < 5*time.Second {
		return known.running
	}
	if m.sessionsRunning == nil {
		m.sessionsRunning = map[string]sessionRunning{}
	}
	running := agents.SessionRunning(sessionID)
	m.sessionsRunning[sessionID] = sessionRunning{running, m.now()}
	return running
}

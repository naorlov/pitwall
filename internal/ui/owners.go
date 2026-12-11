package ui

import (
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/state"
)

type sessionRunning struct {
	running bool
	asked   time.Time
}

// takeOverCommentsIfFree is whether this session's pane hands over the comments on the artifact whose owner
// file this is: when the session owns it, or when no session that still runs owns it, so that the
// session in which the comment was typed takes it over. tookOver is whether it took them over just
// now, when an answer its last owner never gave is to be asked of it (Rounds.RequeueAnswering).
func (m *Model) takeOverCommentsIfFree(ownerFile string) (owns, tookOver bool) {
	if !state.InSessionFolder(m.path) {
		return true, false
	}
	return takeOverCommentsIfFree(ownerFile, m.sessionID(), m.isRunning)
}

// takeOverCommentsIfFree makes sessionID the owner in ownerFile unless a session that runs owns it.
func takeOverCommentsIfFree(ownerFile, sessionID string, isRunning func(string) bool) (owns, tookOver bool) {
	owner := state.Owner(ownerFile)
	if owner == sessionID {
		return true, false
	}
	if owner != "" && isRunning(owner) || state.SetOwner(ownerFile, sessionID) != nil {
		return false, false
	}
	return true, true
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

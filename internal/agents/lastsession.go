package agents

import (
	"path/filepath"
	"regexp"
	"strings"
)

var projectDirNameUnsafe = regexp.MustCompile(`[^A-Za-z0-9]`)

// ClaudeTranscriptsIn are the transcripts of the Claude Code sessions whose working directory is dir:
// Claude Code keeps a directory's transcripts in a folder named after its path, and /cd moves one.
func ClaudeTranscriptsIn(dir string) []string {
	return globIn(filepath.Join(ClaudeProjectsDir(), projectDirNameUnsafe.ReplaceAllString(dir, "-")), "*.jsonl")
}

// LastClaudeSessionIn is the Claude Code session last written to in dir, which `claude --continue`
// would resume.
func LastClaudeSessionIn(dir string) string {
	latest := lastWritten(ClaudeTranscriptsIn(dir))
	if latest == "" {
		return ""
	}
	return strings.TrimSuffix(filepath.Base(latest), ".jsonl")
}

// SessionCwd is the working directory a session last worked in, where its agent resumes it; "" for
// a session this machine has no record of.
func SessionCwd(sessionID string) string {
	if IsPiSession(sessionID) {
		return PiSessionCwd(sessionID)
	}
	if IsKimiSession(sessionID) {
		return ReadKimiSessionState(sessionID).Cwd
	}
	transcript := SessionTranscriptReader{SessionID: sessionID}
	transcript.Read()
	return transcript.LatestCwd
}

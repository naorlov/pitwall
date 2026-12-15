// Package sessionlist lists the past sessions of a directory to resume, with what pitwall kept of each.
package sessionlist

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/hooks"
	"pitwall/internal/state"
	"pitwall/internal/status"
)

type Session struct {
	ID string
	// Agent is "claude", "kimi" or "pi".
	Agent      string
	Title      string
	LastActive time.Time
	// Live is whether an agent process has the session open now.
	Live bool
	// Resumable is whether this machine has the agent's record of the session, to resume it from.
	Resumable bool
	Goal      string
	StepsDone int
	StepCount int
	// QuestionCount is how many questions wait on you.
	QuestionCount int
}

// In lists the sessions whose working directory is dir, newest first: every Claude Code, Kimi Code and
// pi session this machine has a record of there, and with all, the sessions of dir's project whose folder
// says they started in dir but whose record isn't here.
func In(dir string, all bool) []Session {
	var found []Session
	for _, transcript := range agents.ClaudeTranscriptsIn(dir) {
		reader := agents.SessionTranscriptReader{SessionID: strings.TrimSuffix(filepath.Base(transcript), ".jsonl"), TranscriptPath: transcript}
		session := Session{ID: reader.SessionID, Agent: "claude", Title: reader.Read(), Resumable: true}
		if info, err := os.Stat(transcript); err == nil {
			session.LastActive = info.ModTime()
		}
		found = append(found, session)
	}
	for _, id := range agents.KimiSessionsIn(dir) {
		kimiState := agents.ReadKimiSessionState(id)
		if kimiState.Archived {
			continue
		}
		found = append(found, Session{ID: id, Agent: "kimi", Title: kimiState.Title, Resumable: true,
			LastActive: time.UnixMilli(cmp.Or(kimiState.UpdatedAt, kimiState.CreatedAt))})
	}
	for _, file := range agents.PiSessionFilesIn(dir) {
		session := Session{ID: agents.PiSessionIDOf(file), Agent: "pi", Title: agents.PiSessionName(file), Resumable: true}
		if info, err := os.Stat(file); err == nil {
			session.LastActive = info.ModTime()
		}
		found = append(found, session)
	}
	if all {
		found = append(found, unresumable(dir, found)...)
	}
	for i := range found {
		session := &found[i]
		session.Live = session.Resumable && agents.SessionRunning(session.ID)
		if folder := state.SessionDir(session.ID); folder != "" {
			session.readStatusFile(filepath.Join(folder, state.StatusFileName))
		}
	}
	slices.SortStableFunc(found, func(a, b Session) int { return b.LastActive.Compare(a.LastActive) })
	return found
}

// Newest lists the sessions that have a status file, newest status first, at most limit of them,
// whatever directory they work in.
func Newest(limit int) []Session {
	written := map[string]time.Time{}
	statusFiles := state.SessionStatusFiles()
	for _, statusFile := range statusFiles {
		if info, err := os.Stat(statusFile); err == nil {
			written[statusFile] = info.ModTime()
		}
	}
	statusFiles = slices.DeleteFunc(statusFiles, func(statusFile string) bool { return written[statusFile].IsZero() })
	slices.SortStableFunc(statusFiles, func(a, b string) int { return written[b].Compare(written[a]) })
	var found []Session
	for _, statusFile := range statusFiles[:min(len(statusFiles), limit)] {
		found = append(found, SessionOf(statusFile, written[statusFile]))
	}
	return found
}

// SessionOf is the session whose status file statusFile is, last active at lastActive.
func SessionOf(statusFile string, lastActive time.Time) Session {
	reader := agents.SessionTranscriptReader{SessionID: state.SessionIDOf(statusFile)}
	reader.IsKimi = agents.IsKimiSession(reader.SessionID)
	session := Session{ID: reader.SessionID, Agent: "claude", Title: reader.Read(), LastActive: lastActive, Live: agents.SessionRunning(reader.SessionID)}
	if reader.IsKimi {
		session.Agent = "kimi"
	}
	session.readStatusFile(statusFile)
	return session
}

// unresumable are the sessions of dir's project that started in dir and aren't among those found.
func unresumable(dir string, found []Session) []Session {
	project := state.ProjectName(dir)
	if project == "" {
		return nil
	}
	folders, _ := filepath.Glob(filepath.Join(state.ProjectDir(project), "*", state.StatusFileName))
	var more []Session
	for _, statusFile := range folders {
		id := state.SessionIDOf(statusFile)
		if state.StartDir(statusFile) != dir || slices.ContainsFunc(found, func(s Session) bool { return s.ID == id }) {
			continue
		}
		session := Session{ID: id, Agent: agents.SessionAgent(id)}
		if info, err := os.Stat(statusFile); err == nil {
			session.LastActive = info.ModTime()
		}
		more = append(more, session)
	}
	return more
}

func (s *Session) readStatusFile(statusFile string) {
	text, err := os.ReadFile(statusFile)
	if err != nil {
		return
	}
	parsed := status.Parse(string(text))
	if goal := strings.Join(parsed.Goal, " "); goal != hooks.StarterGoal {
		s.Goal = goal
	}
	s.StepCount = len(parsed.Steps)
	for _, step := range parsed.Steps {
		if step.State == "x" {
			s.StepsDone++
		}
	}
	s.QuestionCount = len(parsed.Questions())
}

// Ago is how long ago t was, in its largest unit: 5m, 3h, 2d.
func Ago(t, now time.Time) string {
	elapsed := now.Sub(t)
	switch {
	case elapsed < time.Hour:
		return strconv.Itoa(max(int(elapsed.Minutes()), 0)) + "m"
	case elapsed < 24*time.Hour:
		return strconv.Itoa(int(elapsed.Hours())) + "h"
	}
	return strconv.Itoa(int(elapsed.Hours()/24)) + "d"
}

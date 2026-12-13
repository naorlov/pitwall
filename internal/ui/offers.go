package ui

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"pitwall/internal/changes"
	"pitwall/internal/projects"
	"pitwall/internal/state"
)

// offersFile, in a session's folder, keeps the answer to each offer to move the session into a
// repo's project: the repo's path, a tab, and moved or kept.
const offersFile = "move-offer-answers"

// projectOffer is a move the pane offers above the view until it is answered with /accept-move or /decline-move.
type projectOffer struct {
	text string
	// The project the session's start dir names: one whose checkout's origin changed moves into it.
	// Else a repo the session changed files in, into whose project the session moves.
	fromProject, repo string
}

// offerToMove is what the pane offers to move now, if anything: the project a checkout's origin
// named before, into the one it names now; or the session, started outside a repo, into the project
// of a repo it changed files in, once per repo.
func (m *Model) offerToMove(snapshot changes.Snapshot) *projectOffer {
	if !state.InSessionFolder(m.path) {
		return nil
	}
	project := filepath.Base(state.ProjectDirOf(m.path))
	previousProject := state.SessionFile(m.path, state.PreviousProjectFile)
	if text, err := os.ReadFile(previousProject); err == nil {
		old := strings.TrimSpace(string(text))
		if old != "" && filepath.Base(state.ProjectDir(old)) != project {
			return &projectOffer{text: fmt.Sprintf("This checkout's origin now names this project, not %s: /accept-move to bring %s's plans, artifacts, Later list and sessions here, or /decline-move to keep them apart",
				old, old), fromProject: old}
		}
		os.Remove(previousProject)
	}
	start, ok := state.FindCheckout(state.StartDir(m.path))
	if !ok || start.InRepo || start.ProjectName() != project {
		return nil
	}
	answered := m.offerAnswers()
	for _, root := range slices.Sorted(maps.Keys(snapshot.StartCommits)) {
		checkout, ok := state.FindCheckout(root)
		if !ok || !checkout.InRepo || answered[state.TildePath(checkout.Root)] != "" || checkout.ProjectName() == project {
			continue
		}
		return &projectOffer{text: fmt.Sprintf("This session started outside a repo and changed files in %s: /accept-move to move it to that repo's project, or /decline-move to keep it here",
			state.TildePath(checkout.Root)), repo: checkout.Root}
	}
	return nil
}

// offerAnswers are the answers kept in offersFile, by the repo's path.
func (m *Model) offerAnswers() map[string]string {
	text, _ := os.ReadFile(state.SessionFile(m.path, offersFile))
	answers := map[string]string{}
	for _, line := range splitLines(string(text)) {
		if repo, answer, ok := strings.Cut(line, "\t"); ok {
			answers[repo] = answer
		}
	}
	return answers
}

// answerOffer does what /accept-move or /decline-move asks of the offer shown.
func (m *Model) answerOffer(move bool) {
	offer := m.frame.offer
	if offer == nil {
		return
	}
	var err error
	switch {
	case offer.fromProject != "" && move:
		err = m.moveProjectHere(offer.fromProject)
	case offer.fromProject != "":
		start, _ := state.FindCheckout(state.StartDir(m.path))
		err = state.ForgetCheckout(state.ProjectDir(offer.fromProject), start.Root)
		os.Remove(state.SessionFile(m.path, state.PreviousProjectFile))
	case move:
		err = m.moveSessionTo(offer.repo)
	default:
		appendLine(state.SessionFile(m.path, offersFile), state.TildePath(offer.repo)+"\tkept")
	}
	if err != nil {
		m.textBox = &TextBox{"Couldn't move it all", strings.Split(err.Error(), "\n")}
	}
	m.frame.offer = nil
}

// moveSessionTo moves the session into the project of the repo at root, and tells its agent where
// its files are now.
func (m *Model) moveSessionTo(root string) error {
	checkout, _ := state.FindCheckout(root)
	projectDir := state.ProjectDir(checkout.ProjectName())
	statusFile, moves, err := projects.MoveSession(m.path, projectDir)
	if statusFile == "" {
		return err
	}
	state.RecordCheckout(projectDir, checkout)
	appendLine(state.SessionFile(statusFile, offersFile), state.TildePath(checkout.Root)+"\tmoved")
	m.openSession(statusFile)
	request := fmt.Sprintf("This session moved to the project of %s, since it works there: its status file is now %s, and its project's plans, artifacts and Later list are in %s.",
		state.TildePath(checkout.Root), statusFile, projectDir)
	state.AppendRequest(m.line.Inbox, request+projects.MovedDocuments(moves)+" Use the new paths from now on.")
	return err
}

// moveProjectHere moves the project from into the session's, and tells the agents of its sessions
// that still run where their files are now.
func (m *Model) moveProjectHere(from string) error {
	fromDir := state.ProjectDir(from)
	moves, err := projects.MoveProject(fromDir, state.ProjectDirOf(m.path))
	os.Remove(state.SessionFile(m.path, state.PreviousProjectFile))
	projects.TellMovedSessions(fromDir, moves)
	return err
}

func appendLine(path, line string) {
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	file.WriteString(line + "\n")
	file.Close()
}

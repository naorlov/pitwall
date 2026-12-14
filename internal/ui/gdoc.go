package ui

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"pitwall/internal/artifacts"
	"pitwall/internal/gdoc"
	"pitwall/internal/state"
)

type gdocOpenedMsg struct {
	file string
	err  error
}

// startGdocWatcher keeps the project's Google Docs synced with Google, off the render loop: it reads
// and writes only the artifacts' files, which the pane reads as it does any artifact's.
func (m *Model) startGdocWatcher() {
	m.gdocWatcher = &gdoc.Watcher{NewClient: gdoc.NewClient, Tell: tellArtifactOwner}
	go m.gdocWatcher.Run(nil)
}

// tellArtifactOwner hands a request about an artifact to the session that owns it.
func tellArtifactOwner(file, request string) {
	if owner := state.Owner(artifacts.OwnerFile(file)); owner != "" {
		state.AppendRequest(state.SessionFile(state.StatusFile(owner), "inbox"), request)
	}
}

func (m *Model) gdocShown() string {
	if f := &m.frame; m.tab == "Artifacts" && f.artifactShown && gdoc.IsDoc(f.shownPlanFile) {
		return f.shownPlanFile
	}
	return ""
}

// openGdoc downloads the Doc at address into an artifact the session owns, off the render loop.
func (m *Model) openGdoc(address string) tea.Cmd {
	dir, session, now := artifacts.Dir(m.path), m.sessionID(), m.now()
	return func() tea.Msg {
		client, err := gdoc.NewClient()
		if err != nil {
			return gdocOpenedMsg{err: err}
		}
		file, err := gdoc.Open(client, dir, address, now)
		if docState, readErr := gdoc.ReadState(file); err == nil && readErr == nil {
			for _, tab := range gdoc.DocArtifacts(dir, docState.ID) {
				if state.Owner(artifacts.OwnerFile(tab)) == "" {
					state.SetOwner(artifacts.OwnerFile(tab), session)
				}
			}
		}
		return gdocOpenedMsg{file, err}
	}
}

func (m *Model) gdocOpened(msg gdocOpenedMsg) {
	if msg.err != nil {
		m.textBox = &TextBox{"Couldn't open the Google Doc", []string{msg.err.Error()}}
		return
	}
	m.chosenArtifact = msg.file
	m.setTab("Artifacts")
}

func (m *Model) rereadOrOpenGdoc(address string) {
	if address != "" {
		m.pendingGdocOpen = address
		m.footerNote, m.footerNoteUntil = "opening the Google Doc", m.now().Add(footerNoteDuration)
		return
	}
	if shown := m.gdocShown(); shown != "" {
		gdoc.CheckNow(shown)
		m.footerNote, m.footerNoteUntil = "reading the Doc again", m.now().Add(footerNoteDuration)
	}
}

func (m *Model) showGdocComments() {
	docState, err := gdoc.ReadState(m.gdocShown())
	if err != nil {
		return
	}
	var paragraphs []string
	for _, comment := range docState.Comments {
		paragraphs = append(paragraphs, comment.Author+" on “"+comment.Quoted+"”: "+comment.Content)
	}
	if len(paragraphs) == 0 {
		paragraphs = []string{"Nobody has left a comment open on the Doc."}
	}
	m.textBox = &TextBox{"Comments on the Doc", paragraphs}
}

// gdocHeaderParts are what the line above a Doc's artifact says of the Doc: its mode, who edited it
// last, its open comments and proposals, and what went wrong at the last look.
func gdocHeaderParts(file string, now time.Time) []string {
	docState, err := gdoc.ReadState(file)
	if err != nil {
		return nil
	}
	parts := []string{"Google Doc, " + docState.Mode + " mode"}
	if docState.LastEditor != "" {
		parts = append(parts, "edited by "+docState.LastEditor)
	}
	if len(docState.Proposals) > 0 {
		parts = append(parts, countPhrase(len(docState.Proposals), "proposal")+" pending")
	}
	if len(docState.Comments) > 0 {
		parts = append(parts, countPhrase(len(docState.Comments), "comment")+" on the Doc: /gdoc-comments")
	}
	if docState.Error != "" {
		parts = append(parts, "not synced: "+strings.TrimSuffix(docState.Error, "."))
	} else if !docState.CheckedAt.IsZero() {
		parts = append(parts, "read "+strconv.Itoa(int(now.Sub(docState.CheckedAt).Seconds()))+"s ago")
	}
	return parts
}

// Package gdoc keeps a Google Doc as an artifact: the Doc's Markdown in artifacts/gdoc-<title>.md,
// which the agent edits like any artifact. Beside it are <name>.gdoc, the Doc's id, the revision last
// read, its mode and what the pane last learned of it, and <name>.gdoc-base, the Markdown as last read,
// which the agent's edits are compared with to write them back.
package gdoc

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	ModeEdit    = "edit"
	ModePropose = "propose"
)

// DocState is what the pane keeps of a Doc beside its artifact.
type DocState struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Revision   string    `json:"revision"`
	Mode       string    `json:"mode"`
	LastEditor string    `json:"last_editor,omitempty"`
	CheckedAt  time.Time `json:"checked_at,omitzero"`
	// CommentsAt is when the Doc's comments were last read; they change no revision.
	CommentsAt time.Time    `json:"comments_at,omitzero"`
	Error      string       `json:"error,omitempty"`
	Comments   []DocComment `json:"comments,omitempty"`
	Proposals  []Proposal   `json:"proposals,omitempty"`
	// ConflictsSent are the conflicts the agent was told of already, so each is told once.
	ConflictsSent []string `json:"conflicts_sent,omitempty"`
	// DeclinedProposals are the proposals whose comment was resolved without the Doc taking them up, not posted again.
	DeclinedProposals []Proposal `json:"declined_proposals,omitempty"`
	CheckNow          bool       `json:"check_now,omitempty"`
	// SyncedText is the artifact's text as the last sync left it: in propose mode it keeps the agent's
	// proposals, unlike the base, so a text still the same needs no new look at the whole Doc.
	SyncedText string `json:"synced_text,omitempty"`
}

// DocComment is a comment someone left on the Doc, shown in the pane, not handed to the agent.
type DocComment struct {
	Author, Quoted, Content string
}

// Proposal is a change the agent made in propose mode, posted as a comment on the Doc's old text.
type Proposal struct {
	CommentID string   `json:"comment_id"`
	Old       []string `json:"old"`
	New       []string `json:"new"`
}

// IsDoc is whether an artifact is a Google Doc's.
func IsDoc(file string) bool       { return fileExists(StateFile(file)) }
func StateFile(file string) string { return strings.TrimSuffix(file, ".md") + ".gdoc" }
func BaseFile(file string) string  { return strings.TrimSuffix(file, ".md") + ".gdoc-base" }

func ReadState(file string) (DocState, error) {
	data, err := os.ReadFile(StateFile(file))
	if err != nil {
		return DocState{}, err
	}
	var docState DocState
	err = json.Unmarshal(data, &docState)
	return docState, err
}

func WriteState(file string, docState DocState) error {
	data, err := json.MarshalIndent(docState, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomically(StateFile(file), data)
}

func writeAtomically(path string, data []byte) error {
	temporary := path + ".new"
	if err := os.WriteFile(temporary, data, 0o644); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

var idPattern = regexp.MustCompile(`/document/d/([A-Za-z0-9_-]+)`)

// DocID is the id in a Doc's address, or the id itself.
func DocID(address string) (string, bool) {
	if m := idPattern.FindStringSubmatch(address); m != nil {
		return m[1], true
	}
	if regexp.MustCompile(`^[A-Za-z0-9_-]{20,}$`).MatchString(address) {
		return address, true
	}
	return "", false
}

var slugPattern = regexp.MustCompile(`[^a-z0-9]+`)

// Open downloads the Doc at address into an artifact in dir and gives its file. A Doc opened already gives
// its artifact, checked again at once.
func Open(c *Client, dir, address string, now time.Time) (string, error) {
	id, ok := DocID(address)
	if !ok {
		return "", fmt.Errorf("%q is no Google Doc's address", address)
	}
	matches, _ := filepath.Glob(filepath.Join(dir, "gdoc-*.gdoc"))
	for _, linkFile := range matches {
		file := strings.TrimSuffix(linkFile, ".gdoc") + ".md"
		if existing, err := ReadState(file); err == nil && existing.ID == id {
			existing.CheckNow = true
			return file, WriteState(file, existing)
		}
	}
	info, err := c.FileInfo(id)
	if err != nil {
		return "", err
	}
	text, err := exportWithUnderlines(c, id)
	if err != nil {
		return "", err
	}
	revision, err := c.RevisionID(id)
	if err != nil {
		return "", err
	}
	slug := strings.Trim(slugPattern.ReplaceAllString(strings.ToLower(info.Name), "-"), "-")
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-")
	}
	name := "gdoc-" + cmp.Or(slug, "doc")
	for n := 2; fileExists(filepath.Join(dir, name+".md")); n++ {
		name = fmt.Sprintf("gdoc-%s-%d", cmp.Or(slug, "doc"), n)
	}
	file := filepath.Join(dir, name+".md")
	mode := ModePropose
	if info.OwnedByMe {
		mode = ModeEdit
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := writeAtomically(BaseFile(file), []byte(text)); err != nil {
		return "", err
	}
	if err := WriteState(file, DocState{ID: id, Title: info.Name, Revision: revision, Mode: mode, LastEditor: info.LastModifyingUser.DisplayName, CheckedAt: now}); err != nil {
		return "", err
	}
	return file, writeAtomically(file, []byte(text))
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Sync brings the artifact and the Doc together: the agent's changes since the Doc was last read go to
// the Doc, written in edit mode or posted as proposals in propose mode, and the Doc's own changes come
// into the artifact. tell hands the agent a conflict to resolve.
func Sync(c *Client, file string, now time.Time, tell func(request string)) error {
	docState, err := ReadState(file)
	if err != nil {
		return err
	}
	ours, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	base, _ := os.ReadFile(BaseFile(file))
	docState.CheckNow = false
	err = syncLoaded(c, file, &docState, string(ours), string(base), now, tell)
	docState.Error = ""
	if err != nil {
		docState.Error = err.Error()
	}
	docState.CheckedAt = now
	if writeErr := WriteState(file, docState); err == nil {
		err = writeErr
	}
	return err
}

func exportWithUnderlines(c *Client, id string) (string, error) {
	doc, err := c.Document(id)
	if err != nil {
		return "", err
	}
	text, err := c.Export(id)
	return withUnderlines(text, doc), err
}

func syncLoaded(c *Client, file string, docState *DocState, ours, base string, now time.Time, tell func(string)) error {
	if ours == base || docState.Mode == ModePropose && ours == docState.SyncedText {
		revision, err := c.RevisionID(docState.ID)
		if err != nil {
			return err
		}
		if revision == docState.Revision {
			return refreshComments(c, docState, now, false)
		}
	}
	doc, err := c.Document(docState.ID)
	if err != nil {
		return err
	}
	theirs, err := c.Export(docState.ID)
	if err != nil {
		return err
	}
	theirs = withUnderlines(theirs, doc)
	if doc.RevisionID != docState.Revision {
		if info, err := c.FileInfo(docState.ID); err == nil {
			docState.LastEditor, docState.Title = info.LastModifyingUser.DisplayName, info.Name
		}
	}
	if docState.Mode == ModePropose {
		if err := propose(c, file, docState, ours, base, theirs, tell); err != nil {
			return err
		}
	} else if ours != base {
		requests, conflicts := batchUpdateRequests(base, ours, doc, theirs)
		if len(requests) > 0 {
			if err := c.BatchUpdate(docState.ID, doc.RevisionID, requests); err != nil {
				return err
			}
			if doc, err = c.Document(docState.ID); err != nil {
				return err
			}
			if theirs, err = c.Export(docState.ID); err != nil {
				return err
			}
			theirs = withUnderlines(theirs, doc)
		}
		tellConflicts(docState, file, conflicts, tell)
		for _, proposal := range docState.Proposals {
			c.ResolveComment(docState.ID, proposal.CommentID, "Applied by pitwall.")
		}
		docState.Proposals = nil
	}
	if docState.Mode != ModePropose {
		if err := writeArtifact(file, ours, theirs); err != nil {
			return err
		}
	}
	if err := writeAtomically(BaseFile(file), []byte(theirs)); err != nil {
		return err
	}
	docState.Revision = doc.RevisionID
	if synced, err := os.ReadFile(file); err == nil {
		docState.SyncedText = string(synced)
	}
	return refreshComments(c, docState, now, true)
}

// propose posts each change of the agent's not posted yet as a comment on the Doc's old text, drops the
// proposals the Doc took up or whose comment was resolved, and takes the Doc's own changes into the
// artifact where the agent didn't change the same lines.
func propose(c *Client, file string, docState *DocState, ours, base, theirs string, tell func(string)) error {
	baseLines, ourLines, theirLines := NonBlankLines(base), NonBlankLines(ours), NonBlankLines(theirs)
	theirLineOf := alignment(baseLines, theirLines)
	comments, err := c.Comments(docState.ID)
	if err != nil {
		return err
	}
	closed := map[string]bool{}
	for _, comment := range comments {
		closed[comment.ID] = comment.Resolved || comment.Deleted
	}
	docState.Proposals = slices.DeleteFunc(docState.Proposals, func(p Proposal) bool {
		taken := containsRun(theirLines, p.New)
		if closed[p.CommentID] && !taken {
			docState.DeclinedProposals = append(docState.DeclinedProposals, p)
		}
		return closed[p.CommentID] || taken
	})
	var conflicts []Conflict
	for _, h := range hunks(baseLines, ourLines) {
		old, proposed := baseLines[h.I1:h.I2], ourLines[h.J1:h.J2]
		if slices.ContainsFunc(theirLineOf[h.I1:h.I2], func(line int) bool { return line < 0 }) {
			conflicts = append(conflicts, Conflict{old, proposed, theirsBetween(theirLineOf, theirLines, h)})
			continue
		}
		same := func(p Proposal) bool { return slices.Equal(p.Old, old) && slices.Equal(p.New, proposed) }
		if slices.ContainsFunc(docState.Proposals, same) || slices.ContainsFunc(docState.DeclinedProposals, same) {
			continue
		}
		quoted, content := plainJoined(old), "Proposed: "+plainJoined(proposed)
		switch {
		case len(proposed) == 0:
			content = "Proposed: remove this."
		case len(old) == 0 && h.I1 > 0:
			quoted, content = plainJoined(baseLines[h.I1-1:h.I1]), "Proposed, after this: "+plainJoined(proposed)
		case len(old) == 0:
			quoted, content = plainJoined(baseLines[:min(1, len(baseLines))]), "Proposed, before this: "+plainJoined(proposed)
		}
		id, err := c.CreateComment(docState.ID, content, quoted)
		if err != nil {
			return err
		}
		docState.Proposals = append(docState.Proposals, Proposal{id, old, proposed})
	}
	tellConflicts(docState, file, conflicts, tell)
	merged, _ := merge3(strings.Split(base, "\n"), strings.Split(ours, "\n"), strings.Split(theirs, "\n"))
	if text := strings.Join(merged, "\n"); text != ours {
		return writeArtifact(file, ours, text)
	}
	return nil
}

// writeArtifact gives the artifact text in place of ours, the text the sync began from. An edit the agent
// made meanwhile is kept, merged in, rather than overwritten.
func writeArtifact(file, ours, text string) error {
	current, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	if string(current) != ours {
		merged, _ := merge3(strings.Split(ours, "\n"), strings.Split(string(current), "\n"), strings.Split(text, "\n"))
		text = strings.Join(merged, "\n")
	}
	return writeAtomically(file, []byte(text))
}

func plainJoined(lines []string) string {
	texts := make([]string, len(lines))
	for i, line := range lines {
		texts[i] = ParseLine(line).Text
	}
	return strings.Join(texts, "\n")
}

func containsRun(lines, run []string) bool {
	if len(run) == 0 {
		return false
	}
	for i := 0; i+len(run) <= len(lines); i++ {
		if slices.Equal(lines[i:i+len(run)], run) {
			return true
		}
	}
	return false
}

func tellConflicts(docState *DocState, file string, conflicts []Conflict, tell func(string)) {
	for _, conflict := range conflicts {
		key := strings.Join(conflict.Base, "\n") + "\x00" + strings.Join(conflict.Ours, "\n") + "\x00" + strings.Join(conflict.Theirs, "\n")
		if slices.Contains(docState.ConflictsSent, key) {
			continue
		}
		docState.ConflictsSent = append(docState.ConflictsSent, key)
		if tell != nil {
			tell(ConflictRequest(strings.TrimSuffix(filepath.Base(file), ".md"), conflict))
		}
	}
}

// ConflictRequest is what the agent is told of a conflict.
func ConflictRequest(name string, conflict Conflict) string {
	quote := func(lines []string) string {
		if len(lines) == 0 {
			return "  (nothing)"
		}
		return "  " + strings.Join(lines, "\n  ")
	}
	return "The Google Doc behind the artifact " + name + " changed where you edited it, so your edit wasn't written to it. " +
		"The artifact now holds the Doc's version; edit it again to resolve.\nThe Doc's lines now:\n" + quote(conflict.Theirs) +
		"\nYour version:\n" + quote(conflict.Ours)
}

func refreshComments(c *Client, docState *DocState, now time.Time, force bool) error {
	if !force && now.Sub(docState.CommentsAt) < time.Minute {
		return nil
	}
	comments, err := c.Comments(docState.ID)
	if err != nil {
		return err
	}
	open := map[string]bool{}
	for _, comment := range comments {
		open[comment.ID] = !comment.Resolved && !comment.Deleted
	}
	docState.Proposals = slices.DeleteFunc(docState.Proposals, func(p Proposal) bool {
		if !open[p.CommentID] {
			docState.DeclinedProposals = append(docState.DeclinedProposals, p)
		}
		return !open[p.CommentID]
	})
	docState.Comments = nil
	for _, comment := range comments {
		if !comment.Resolved && !comment.Deleted && !slices.ContainsFunc(docState.Proposals, func(p Proposal) bool { return p.CommentID == comment.ID }) {
			docState.Comments = append(docState.Comments, DocComment{comment.Author.DisplayName, comment.Quoted.Value, comment.Content})
		}
	}
	docState.CommentsAt = now
	return nil
}

// SetMode switches the Doc between writing the agent's changes and proposing them.
func SetMode(file, mode string) error {
	if mode != ModeEdit && mode != ModePropose {
		return errors.New("the mode is edit or propose")
	}
	docState, err := ReadState(file)
	if err != nil {
		return err
	}
	docState.Mode, docState.CheckNow = mode, true
	return WriteState(file, docState)
}

// CheckNow has the watcher read the Doc again at its next look.
func CheckNow(file string) error {
	docState, err := ReadState(file)
	if err != nil {
		return err
	}
	docState.CheckNow = true
	return WriteState(file, docState)
}

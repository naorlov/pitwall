// Package gdoc keeps a Google Doc as artifacts, one a tab: a tab's Markdown in artifacts/gdoc-<title>.md,
// or gdoc-<title>--<tab>.md for a Doc of several tabs, which the agent edits like any artifact. Beside each
// are <name>.gdoc, the Doc's and the tab's id, the revision last read, the mode and what the pane last
// learned of the Doc, and <name>.gdoc-base, the tab's Markdown as last read, which the agent's edits are
// compared with to write them back.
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
	"strconv"
	"strings"
	"time"

	"pitwall/internal/state"
)

const (
	ModeEdit    = "edit"
	ModePropose = "propose"
)

// DocState is what the pane keeps of a Doc beside its artifact.
type DocState struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// TabID is the tab the artifact holds; none in an artifact pitwall created before it read tabs, which holds the first.
	TabID    string `json:"tab_id,omitempty"`
	TabTitle string `json:"tab_title,omitempty"`
	// TabIndex and TabDepth are where the tab is among the Doc's, depth-first, and how deep it is nested.
	TabIndex   int       `json:"tab_index,omitempty"`
	TabDepth   int       `json:"tab_depth,omitempty"`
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

var (
	slugPattern = regexp.MustCompile(`[^a-z0-9]+`)
	tabPattern  = regexp.MustCompile(`[?&]tab=([A-Za-z0-9._-]+)`)
)

func slugOf(title, fallback string) string {
	slug := strings.Trim(slugPattern.ReplaceAllString(strings.ToLower(title), "-"), "-")
	if len(slug) > 40 {
		slug = strings.TrimRight(slug[:40], "-")
	}
	return cmp.Or(slug, fallback)
}

// DocArtifacts are the artifacts in dir of the Doc with id, in the order of its tabs.
func DocArtifacts(dir, id string) []string {
	stateFiles, _ := filepath.Glob(filepath.Join(dir, "gdoc-*.gdoc"))
	var files []string
	var states []DocState
	for _, stateFile := range stateFiles {
		file := strings.TrimSuffix(stateFile, ".gdoc") + ".md"
		if docState, err := ReadState(file); err == nil && docState.ID == id && fileExists(file) {
			files, states = append(files, file), append(states, docState)
		}
	}
	order := make([]int, len(files))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(states[a].TabIndex, states[b].TabIndex) })
	sorted := make([]string, len(files))
	for i, at := range order {
		sorted[i] = files[at]
	}
	return sorted
}

// Open downloads the Doc at address into artifacts in dir, one a tab, and gives the file of the tab the
// address names, else of the first. A Doc opened already gives its artifact, checked again at once.
func Open(c *Client, dir, address string, now time.Time) (string, error) {
	id, ok := DocID(address)
	if !ok {
		return "", fmt.Errorf("%q is no Google Doc's address", address)
	}
	tabID := ""
	if m := tabPattern.FindStringSubmatch(address); m != nil {
		tabID = m[1]
	}
	if existing := DocArtifacts(dir, id); len(existing) > 0 {
		shown := existing[0]
		for _, file := range existing {
			docState, err := ReadState(file)
			if err != nil {
				continue
			}
			if docState.TabID == tabID && tabID != "" {
				shown = file
			}
			docState.CheckNow = true
			if err := WriteState(file, docState); err != nil {
				return "", err
			}
		}
		return shown, nil
	}
	info, err := c.FileInfo(id)
	if err != nil {
		return "", err
	}
	doc, err := c.Document(id)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	mode := ModePropose
	if info.OwnedByMe {
		mode = ModeEdit
	}
	docState := DocState{ID: id, Title: info.Name, Revision: doc.RevisionID, Mode: mode, LastEditor: info.LastModifyingUser.DisplayName, CheckedAt: now}
	files, err := addTabArtifacts(dir, docState, doc, nil, "")
	if err != nil || len(files) == 0 {
		return "", cmp.Or(err, errors.New("the Doc has no tab"))
	}
	for i, tab := range doc.Tabs {
		if tab.ID == tabID {
			return files[i], nil
		}
	}
	return files[0], nil
}

// addTabArtifacts keeps, as artifacts in dir, the tabs of doc that have none among existing, each from
// docState, and gives the files of all of doc's tabs. A Doc of one tab is named after the Doc alone, the
// tabs of one of several after the Doc and each tab. owner is the session the new artifacts are given to.
func addTabArtifacts(dir string, docState DocState, doc Document, existing []string, owner string) ([]string, error) {
	byTab := map[string]string{}
	for _, file := range existing {
		if s, err := ReadState(file); err == nil {
			byTab[s.TabID] = file
		}
	}
	// On a sync, a tab whose artifact was archived stays archived; opening the Doc again recreates it.
	archivedTabs := map[string]bool{}
	for _, stateFile := range globOrNil(filepath.Join(dir, "gdoc-*.gdoc")) {
		file := strings.TrimSuffix(stateFile, ".gdoc") + ".md"
		if s, err := ReadState(file); err == nil && s.ID == docState.ID && !fileExists(file) && fileExists(filepath.Join(dir, "archive", filepath.Base(file))) {
			archivedTabs[s.TabID] = true
		}
	}
	base := ""
	for _, file := range existing {
		name := strings.TrimSuffix(filepath.Base(file), ".md")
		if before, _, found := strings.Cut(name, "--"); found || base == "" {
			base = before
		}
	}
	if base == "" {
		slug := slugOf(docState.Title, "doc")
		base = "gdoc-" + slug
		for n := 2; fileExists(filepath.Join(dir, base+".md")) || len(globOrNil(filepath.Join(dir, base+"--*.md"))) > 0; n++ {
			base = fmt.Sprintf("gdoc-%s-%d", slug, n)
		}
	}
	var files []string
	var path []string
	for i, tab := range doc.Tabs {
		path = append(path[:min(tab.Depth, len(path))], slugOf(tab.Title, "tab"))
		if file, ok := byTab[tab.ID]; ok {
			files = append(files, file)
			continue
		}
		if existing != nil && archivedTabs[tab.ID] {
			continue
		}
		name := base
		if len(doc.Tabs) > 1 {
			name = base + "--" + strings.Join(path, "--")
			for n := 2; fileExists(filepath.Join(dir, name+".md")); n++ {
				name = fmt.Sprintf("%s--%s-%d", base, strings.Join(path, "--"), n)
			}
		}
		file := filepath.Join(dir, name+".md")
		text := TabMarkdown(tab)
		tabState := docState
		tabState.TabID, tabState.TabTitle, tabState.TabIndex, tabState.TabDepth = tab.ID, tab.Title, i, tab.Depth
		tabState.Proposals, tabState.DeclinedProposals, tabState.ConflictsSent, tabState.SyncedText = nil, nil, nil, text
		if err := writeAtomically(BaseFile(file), []byte(text)); err != nil {
			return files, err
		}
		if err := WriteState(file, tabState); err != nil {
			return files, err
		}
		if err := writeAtomically(file, []byte(text)); err != nil {
			return files, err
		}
		if owner != "" {
			state.SetOwner(ownerFile(file), owner)
		}
		if existing != nil {
			// A tab added to a Doc already open is reviewed as empty, so all its lines show as new.
			if err := os.WriteFile(strings.TrimSuffix(file, ".md")+".reviewed", nil, 0o644); err != nil {
				return files, err
			}
		}
		files = append(files, file)
	}
	return files, nil
}

func globOrNil(pattern string) []string {
	matches, _ := filepath.Glob(pattern)
	return matches
}

// ownerFile is where the artifacts package keeps the session that owns an artifact.
func ownerFile(file string) string { return strings.TrimSuffix(file, ".md") + ".owner" }

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Sync brings the artifacts of the Doc that file holds a tab of and the Doc together: the agent's changes
// since the Doc was last read go to its tab, written in edit mode or posted as proposals in propose mode,
// and the Doc's own changes come into the artifacts. A tab added to the Doc gets an artifact; that of a
// tab deleted is archived. tell hands the agent a conflict in an artifact to resolve.
func Sync(c *Client, file string, now time.Time, tell func(file, request string)) error {
	docState, err := ReadState(file)
	if err != nil {
		return err
	}
	files := DocArtifacts(filepath.Dir(file), docState.ID)
	if !slices.Contains(files, file) {
		files = []string{file}
	}
	tabs := make([]*tabArtifact, 0, len(files))
	for _, file := range files {
		tab := &tabArtifact{file: file}
		if tab.state, err = ReadState(file); err != nil {
			continue
		}
		ours, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		base, _ := os.ReadFile(BaseFile(file))
		tab.ours, tab.base = string(ours), string(base)
		tab.state.CheckNow = false
		tabs = append(tabs, tab)
	}
	err = syncTabs(c, tabs, now, tell)
	for _, tab := range tabs {
		if tab.archived {
			continue
		}
		tab.state.Error = ""
		if err != nil {
			tab.state.Error = err.Error()
		}
		tab.state.CheckedAt = now
		if writeErr := WriteState(tab.file, tab.state); err == nil {
			err = writeErr
		}
	}
	return err
}

// tabArtifact is an artifact of a Doc being synced: its state, its text as the sync began and as last read.
type tabArtifact struct {
	file       string
	state      DocState
	ours, base string
	archived   bool
}

func (tab *tabArtifact) edited() bool {
	return tab.ours != tab.base && !(tab.state.Mode == ModePropose && tab.ours == tab.state.SyncedText)
}

func syncTabs(c *Client, tabs []*tabArtifact, now time.Time, tell func(string, string)) error {
	if len(tabs) == 0 {
		return nil
	}
	id := tabs[0].state.ID
	if !slices.ContainsFunc(tabs, (*tabArtifact).edited) {
		revision, err := c.RevisionID(id)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(tabs, func(tab *tabArtifact) bool { return tab.state.Revision != revision }) {
			return refreshComments(c, tabs, now, false)
		}
	}
	doc, err := c.Document(id)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(tabs, func(tab *tabArtifact) bool { return tab.state.Revision != doc.RevisionID }) {
		if info, err := c.FileInfo(id); err == nil {
			for _, tab := range tabs {
				tab.state.LastEditor, tab.state.Title = info.LastModifyingUser.DisplayName, info.Name
			}
		}
	}
	// An artifact pitwall created before it read tabs holds the first; once the Doc has more, each gets its own.
	hasUntabbedArtifact := len(doc.Tabs) > 1 && slices.ContainsFunc(tabs, func(tab *tabArtifact) bool { return tab.state.TabID == "" })
	for _, tab := range tabs {
		docTab, ok := doc.Tab(tab.state.TabID)
		if !ok {
			continue
		}
		if doc, err = syncTab(c, tab, doc, docTab, tell); err != nil {
			return err
		}
		tab.state.Revision = doc.RevisionID
	}
	kept := []string{}
	for _, tab := range tabs {
		docTab, ok := doc.Tab(tab.state.TabID)
		if ok && !(hasUntabbedArtifact && tab.state.TabID == "") {
			tab.state.TabTitle, tab.state.TabDepth = docTab.Title, docTab.Depth
			tab.state.TabIndex = slices.IndexFunc(doc.Tabs, func(t Tab) bool { return t.ID == docTab.ID })
			tab.state.TabID = docTab.ID
			kept = append(kept, tab.file)
			continue
		}
		if err := archive(tab.file); err != nil {
			return err
		}
		tab.archived = true
	}
	if len(kept) < len(doc.Tabs) {
		first := tabs[0].state
		first.Revision, first.CheckNow, first.Error, first.Comments, first.CommentsAt = doc.RevisionID, false, "", nil, time.Time{}
		if _, err := addTabArtifacts(filepath.Dir(tabs[0].file), first, doc, kept, state.Owner(ownerFile(tabs[0].file))); err != nil {
			return err
		}
	}
	return refreshComments(c, tabs, now, true)
}

// archive moves an artifact whose tab the Doc no longer has into the archive, where it is synced no more.
func archive(file string) error {
	moved := filepath.Join(filepath.Dir(file), "archive", filepath.Base(file))
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		return err
	}
	if fileExists(moved) {
		moved = filepath.Join(filepath.Dir(moved), strings.TrimSuffix(filepath.Base(file), ".md")+"-"+time.Now().Format("20060102-150405")+".md")
	}
	if err := os.Rename(file, moved); err != nil {
		return err
	}
	os.Remove(BaseFile(file))
	return os.Remove(StateFile(file))
}

// syncTab syncs one artifact with its tab of doc, and gives the Doc as it is after, read again if written.
func syncTab(c *Client, tab *tabArtifact, doc Document, docTab Tab, tell func(string, string)) (Document, error) {
	file, docState, ours, base := tab.file, &tab.state, tab.ours, tab.base
	tellFile := func(request string) {
		if tell != nil {
			tell(file, request)
		}
	}
	theirs := TabMarkdown(docTab)
	if docState.Mode == ModePropose {
		if err := propose(c, file, docState, ours, base, theirs, tellFile); err != nil {
			return doc, err
		}
	} else if ours != base {
		requests, conflicts := batchUpdateRequests(base, ours, docTab, theirs)
		if len(requests) > 0 {
			if err := c.BatchUpdate(docState.ID, doc.RevisionID, requests); err != nil {
				return doc, err
			}
			written, err := c.Document(docState.ID)
			if err != nil {
				return doc, err
			}
			doc = written
			if docTab, ok := doc.Tab(docState.TabID); ok {
				theirs = TabMarkdown(docTab)
			}
		}
		tellConflicts(docState, file, conflicts, tellFile)
		for _, proposal := range docState.Proposals {
			c.ResolveComment(docState.ID, proposal.CommentID, "Applied by pitwall.")
		}
		docState.Proposals = nil
	}
	if docState.Mode != ModePropose && (ours != base || theirs != base) {
		if err := writeArtifact(file, ours, theirs); err != nil {
			return doc, err
		}
	}
	if err := writeAtomically(BaseFile(file), []byte(theirs)); err != nil {
		return doc, err
	}
	if synced, err := os.ReadFile(file); err == nil {
		docState.SyncedText = string(synced)
	}
	return doc, nil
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
			name := strings.TrimSuffix(filepath.Base(file), ".md")
			if docState.TabTitle != "" && strings.Contains(name, "--") {
				name += " (the Doc's tab " + strconv.Quote(docState.TabTitle) + ")"
			}
			tell(ConflictRequest(name, conflict))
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

// refreshComments reads the Doc's comments, at most once a minute unless forced, into each of its tabs'
// states: the comments to show, and the proposals still open.
func refreshComments(c *Client, tabs []*tabArtifact, now time.Time, force bool) error {
	if !force && !slices.ContainsFunc(tabs, func(tab *tabArtifact) bool { return now.Sub(tab.state.CommentsAt) >= time.Minute }) {
		return nil
	}
	comments, err := c.Comments(tabs[0].state.ID)
	if err != nil {
		return err
	}
	open := map[string]bool{}
	for _, comment := range comments {
		open[comment.ID] = !comment.Resolved && !comment.Deleted
	}
	var proposals []Proposal
	for _, tab := range tabs {
		docState := &tab.state
		docState.Proposals = slices.DeleteFunc(docState.Proposals, func(p Proposal) bool {
			if !open[p.CommentID] {
				docState.DeclinedProposals = append(docState.DeclinedProposals, p)
			}
			return !open[p.CommentID]
		})
		proposals = append(proposals, docState.Proposals...)
	}
	var shown []DocComment
	for _, comment := range comments {
		if !comment.Resolved && !comment.Deleted && !slices.ContainsFunc(proposals, func(p Proposal) bool { return p.CommentID == comment.ID }) {
			shown = append(shown, DocComment{comment.Author.DisplayName, comment.Quoted.Value, comment.Content})
		}
	}
	for _, tab := range tabs {
		tab.state.Comments, tab.state.CommentsAt = shown, now
	}
	return nil
}

// SetMode switches the Doc, all its tabs, between writing the agent's changes and proposing them.
func SetMode(file, mode string) error {
	if mode != ModeEdit && mode != ModePropose {
		return errors.New("the mode is edit or propose")
	}
	docState, err := ReadState(file)
	if err != nil {
		return err
	}
	files := DocArtifacts(filepath.Dir(file), docState.ID)
	if len(files) == 0 {
		files = []string{file}
	}
	for _, file := range files {
		if docState, err := ReadState(file); err == nil {
			docState.Mode, docState.CheckNow = mode, true
			if err := WriteState(file, docState); err != nil {
				return err
			}
		}
	}
	return nil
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

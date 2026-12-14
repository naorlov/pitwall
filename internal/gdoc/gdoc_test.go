package gdoc

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"pitwall/internal/state"
)

func TestAMarkdownLineBecomesTheDocsTextWithItsStylesInUTF16Units(t *testing.T) {
	line := ParseLine("## Plan: **ship** 🚀 [now](https://example.com) \\*really\\*")
	if line.Heading != 2 || line.Text != "Plan: ship 🚀 now *really*" {
		t.Fatalf("got %+v", line)
	}
	want := []Span{{Start: 6, End: 10, Bold: true}, {Start: 14, End: 17, Link: "https://example.com"}}
	if !slices.Equal(line.Styles, want) {
		t.Errorf("styles %+v, want %+v", line.Styles, want)
	}
	if got := ParseLine("- [x] done"); got.List != Checkbox || got.Text != "done" {
		t.Errorf("checkbox: %+v", got)
	}
	if got := ParseLine("snake_case_name"); got.Text != "snake_case_name" {
		t.Errorf("snake case: %q", got.Text)
	}
}

func openTestDoc(t *testing.T, g *fakeGoogle) (*Client, string) {
	t.Helper()
	c := fakeClient(t, g)
	file, err := Open(c, t.TempDir(), "https://docs.google.com/document/d/doc1/edit", testNow)
	if err != nil {
		t.Fatal(err)
	}
	return c, file
}

func syncOrFail(t *testing.T, c *Client, file string, tell func(string)) {
	t.Helper()
	if err := Sync(c, file, testNow, func(_, request string) {
		if tell != nil {
			tell(request)
		}
	}); err != nil {
		t.Fatal(err)
	}
}

func editArtifact(t *testing.T, file string, edit func(string) string) {
	t.Helper()
	text, _ := os.ReadFile(file)
	os.WriteFile(file, []byte(edit(string(text))), 0o644)
}

func TestOpeningADocKeepsItAsAnArtifactInEditModeWhenYouOwnIt(t *testing.T) {
	g := newFakeGoogle("#Team notes", "First point")
	_, file := openTestDoc(t, g)
	if filepath.Base(file) != "gdoc-team-notes.md" {
		t.Errorf("file %s", file)
	}
	text, _ := os.ReadFile(file)
	if string(text) != "# Team notes\n\nFirst point\n" {
		t.Errorf("artifact %q", text)
	}
	docState, _ := ReadState(file)
	if docState.ID != "doc1" || docState.Mode != ModeEdit || docState.Revision != "rev0" || !IsDoc(file) {
		t.Errorf("state %+v", docState)
	}

	g.owned = false
	_, other := openTestDoc(t, g)
	if docState, _ := ReadState(other); docState.Mode != ModePropose {
		t.Errorf("someone else's Doc opens in %s mode", docState.Mode)
	}
}

func TestAnEditToAParagraphIsWrittenToTheDocKeepingItsHeading(t *testing.T) {
	g := newFakeGoogle("#Team notes", "First point", "Second point")
	c, file := openTestDoc(t, g)
	editArtifact(t, file, func(text string) string { return strings.Replace(text, "# Team notes", "# Team notes, **revised**", 1) })
	syncOrFail(t, c, file, nil)
	if g.paragraphs()[0] != "Team notes, revised" || g.headings[0] != 1 || g.paragraphs()[1] != "First point" {
		t.Errorf("Doc is %q %v", g.paragraphs(), g.headings)
	}
	text, _ := os.ReadFile(file)
	base, _ := os.ReadFile(BaseFile(file))
	if string(text) != g.markdown() || string(base) != g.markdown() {
		t.Errorf("artifact %q, base %q", text, base)
	}
}

func TestAddedAndRemovedLinesAddAndRemoveParagraphs(t *testing.T) {
	g := newFakeGoogle("Intro", "Middle", "End")
	c, file := openTestDoc(t, g)
	editArtifact(t, file, func(string) string { return "Intro\n\nNew one\n\n# New heading\n\nMiddle\n" })
	syncOrFail(t, c, file, nil)
	if want := []string{"Intro", "New one", "New heading", "Middle"}; !slices.Equal(g.paragraphs(), want) {
		t.Fatalf("Doc is %q, want %q", g.paragraphs(), want)
	}
	if !slices.Equal(g.headings, []int{0, 0, 1, 0}) {
		t.Errorf("headings %v", g.headings)
	}
}

func TestAnAddedListItemBecomesABullet(t *testing.T) {
	g := newFakeGoogle("Shopping", "* milk")
	c, file := openTestDoc(t, g)
	editArtifact(t, file, func(text string) string { return strings.Replace(text, "- milk", "- milk\n- bread", 1) })
	syncOrFail(t, c, file, nil)
	if !slices.Equal(g.paragraphs(), []string{"Shopping", "milk", "bread"}) || !slices.Equal(g.bullets, []bool{false, true, true}) {
		t.Errorf("Doc is %q %v", g.paragraphs(), g.bullets)
	}
}

func TestSomeoneElsesEditComesIntoTheArtifactWithWhoMadeIt(t *testing.T) {
	g := newFakeGoogle("Intro", "Middle")
	c, file := openTestDoc(t, g)
	g.edit(func(g *fakeGoogle) { g.text, g.editor = "Intro\nMiddle, edited by Bo\n", "Bo" })
	syncOrFail(t, c, file, nil)
	text, _ := os.ReadFile(file)
	docState, _ := ReadState(file)
	if !strings.Contains(string(text), "Middle, edited by Bo") || docState.LastEditor != "Bo" || docState.Revision != "rev1" {
		t.Errorf("artifact %q, state %+v", text, docState)
	}
}

func TestAnEditToAParagraphSomeoneElseChangedIsHandedToTheAgentAndTheRestIsWritten(t *testing.T) {
	g := newFakeGoogle("Intro", "Middle", "End")
	c, file := openTestDoc(t, g)
	g.edit(func(g *fakeGoogle) { g.text = "Intro\nMiddle by Bo\nEnd\n" })
	editArtifact(t, file, func(string) string { return "Intro\n\nMiddle by the agent\n\nThe end\n" })
	var told []string
	syncOrFail(t, c, file, func(request string) { told = append(told, request) })
	if want := []string{"Intro", "Middle by Bo", "The end"}; !slices.Equal(g.paragraphs(), want) {
		t.Errorf("Doc is %q, want %q", g.paragraphs(), want)
	}
	if len(told) != 1 || !strings.Contains(told[0], "Middle by Bo") || !strings.Contains(told[0], "Middle by the agent") {
		t.Fatalf("told %q", told)
	}
	syncOrFail(t, c, file, func(request string) { told = append(told, request) })
	if len(told) != 1 {
		t.Errorf("the conflict was told again: %q", told)
	}
}

func TestAWriteRefusedForANewerRevisionLeavesTheDocAndIsTriedAgain(t *testing.T) {
	g := newFakeGoogle("Intro", "Middle")
	c, file := openTestDoc(t, g)
	editArtifact(t, file, func(string) string { return "Intro, edited\n\nMiddle\n" })
	g.beforeWrite = func(g *fakeGoogle) { g.revision++ }
	if err := Sync(c, file, testNow, nil); !errors.Is(err, ErrRevisionChanged) {
		t.Fatalf("error %v", err)
	}
	if g.writes != 0 || g.paragraphs()[0] != "Intro" {
		t.Errorf("the Doc was written: %q", g.paragraphs())
	}
	if docState, _ := ReadState(file); docState.Error == "" {
		t.Error("the Doc's state doesn't say the write failed")
	}
	syncOrFail(t, c, file, nil)
	if g.paragraphs()[0] != "Intro, edited" {
		t.Errorf("the second try didn't write: %q", g.paragraphs())
	}
}

func TestInProposeModeAnEditIsPostedOnceAsACommentAndTheDocIsLeftAlone(t *testing.T) {
	g := newFakeGoogle("Intro", "Middle")
	g.owned = false
	c, file := openTestDoc(t, g)
	editArtifact(t, file, func(string) string { return "Intro\n\nMiddle, as the agent would have it\n" })
	syncOrFail(t, c, file, nil)
	syncOrFail(t, c, file, nil)
	if g.writes != 0 || g.paragraphs()[1] != "Middle" {
		t.Errorf("the Doc was written: %q", g.paragraphs())
	}
	if len(g.comments) != 1 || g.comments[0].Quoted.Value != "Middle" || g.comments[0].Content != "Proposed: Middle, as the agent would have it" {
		t.Fatalf("comments %+v", g.comments)
	}
	text, _ := os.ReadFile(file)
	if !strings.Contains(string(text), "as the agent would have it") {
		t.Errorf("the artifact lost the proposal: %q", text)
	}

	g.edit(func(g *fakeGoogle) { g.comments[0].Resolved = true })
	syncOrFail(t, c, file, nil)
	if docState, _ := ReadState(file); len(docState.Proposals) != 0 || len(docState.DeclinedProposals) != 1 || len(g.comments) != 1 {
		t.Errorf("a resolved proposal: state %+v, comments %d", docState, len(g.comments))
	}
}

func TestInProposeModeSomeoneElsesEditIsMergedIntoTheAgentsVersion(t *testing.T) {
	g := newFakeGoogle("Intro", "Middle", "End")
	g.owned = false
	c, file := openTestDoc(t, g)
	editArtifact(t, file, func(string) string { return "Intro by the agent\n\nMiddle\n\nEnd\n" })
	syncOrFail(t, c, file, nil)
	g.edit(func(g *fakeGoogle) { g.text = "Intro\nMiddle\nEnd by Bo\n" })
	syncOrFail(t, c, file, nil)
	text, _ := os.ReadFile(file)
	if string(text) != "Intro by the agent\n\nMiddle\n\nEnd by Bo\n" {
		t.Errorf("artifact %q", text)
	}
}

func TestSwitchingToEditModeWritesThePendingProposalsAndResolvesTheirComments(t *testing.T) {
	g := newFakeGoogle("Intro", "Middle")
	g.owned = false
	c, file := openTestDoc(t, g)
	editArtifact(t, file, func(string) string { return "Intro\n\nMiddle, proposed\n" })
	syncOrFail(t, c, file, nil)
	if err := SetMode(file, ModeEdit); err != nil {
		t.Fatal(err)
	}
	syncOrFail(t, c, file, nil)
	if g.paragraphs()[1] != "Middle, proposed" || !g.comments[0].Resolved {
		t.Errorf("Doc %q, comment %+v", g.paragraphs(), g.comments[0])
	}
}

func TestTheDocsOwnCommentsAreKeptToShowButNotProposals(t *testing.T) {
	g := newFakeGoogle("Intro")
	c, file := openTestDoc(t, g)
	g.comments = []Comment{{ID: "x", Content: "Too short"}}
	g.comments[0].Author.DisplayName, g.comments[0].Quoted.Value = "Bo", "Intro"
	g.edit(func(*fakeGoogle) {})
	syncOrFail(t, c, file, nil)
	docState, _ := ReadState(file)
	if len(docState.Comments) != 1 || docState.Comments[0] != (DocComment{"Bo", "Intro", "Too short"}) {
		t.Errorf("comments %+v", docState.Comments)
	}
}

func TestAnExpiredAccessTokenIsRefreshedAndSaved(t *testing.T) {
	g := newFakeGoogle("Intro")
	c := fakeClient(t, g)
	c.Credentials.AccessToken, c.Credentials.Expiry = "access-old", testNow.Add(-time.Hour)
	c.Now = func() time.Time { return testNow }
	var saved *Credentials
	c.Save = func(creds *Credentials) error { saved = creds; return nil }
	if _, err := c.RevisionID("doc1"); err != nil {
		t.Fatal(err)
	}
	if g.refreshes != 1 || saved == nil || saved.AccessToken != "access1" {
		t.Errorf("refreshes %d, saved %+v", g.refreshes, saved)
	}
	if _, err := (&Client{HTTP: c.HTTP, Endpoints: c.Endpoints}).RevisionID("doc1"); !errors.Is(err, ErrNotSignedIn) {
		t.Errorf("without credentials: %v", err)
	}
}

func TestAMergeTakesBothSidesChangesAndKeepsOursWhereTheyClash(t *testing.T) {
	base := []string{"a", "b", "c", "d"}
	merged, conflicts := merge3(base, []string{"a", "B", "c", "d"}, []string{"a", "b", "c", "D"})
	if !slices.Equal(merged, []string{"a", "B", "c", "D"}) || len(conflicts) != 0 {
		t.Errorf("merged %q, conflicts %v", merged, conflicts)
	}
	merged, conflicts = merge3(base, []string{"a", "ours", "c", "d"}, []string{"a", "theirs", "c", "d"})
	if !slices.Equal(merged, []string{"a", "ours", "c", "d"}) || len(conflicts) != 1 {
		t.Errorf("merged %q, conflicts %v", merged, conflicts)
	}
}

func TestTheWatcherChecksTheDocShownOftenAndAnEditedOneAtOnce(t *testing.T) {
	g := newFakeGoogle("Intro")
	_, file := openTestDoc(t, g)
	now := testNow.Add(10 * time.Second)
	w := &Watcher{Now: func() time.Time { return now }}
	if !w.due(file, true) || w.due(file, false) {
		t.Error("10 seconds on, only the Doc shown is due")
	}
	editArtifact(t, file, func(text string) string { return text + "\nMore\n" })
	if !w.due(file, false) {
		t.Error("an edited Doc isn't due")
	}
}

func TestADocsIDIsFoundInItsAddress(t *testing.T) {
	for address, want := range map[string]string{
		"https://docs.google.com/document/d/1AbC_d-EfGhIjKlMnOpQrStUv/edit?tab=t.0": "1AbC_d-EfGhIjKlMnOpQrStUv",
		"1AbC_d-EfGhIjKlMnOpQrStUv": "1AbC_d-EfGhIjKlMnOpQrStUv",
	} {
		if got, ok := DocID(address); !ok || got != want {
			t.Errorf("%s: %q", address, got)
		}
	}
	if _, ok := DocID("https://example.com"); ok {
		t.Error("example.com has an id")
	}
}

func TestARewrittenTitleOrSubtitleLineKeepsItsStyle(t *testing.T) {
	if headingLevel("TITLE") != 1 || headingLevel("SUBTITLE") != 2 || headingLevel("NORMAL_TEXT") != 0 {
		t.Errorf("TITLE %d, SUBTITLE %d, NORMAL_TEXT %d", headingLevel("TITLE"), headingLevel("SUBTITLE"), headingLevel("NORMAL_TEXT"))
	}
}

func TestUnderlineRoundTripsAsUTagsInTheArtifact(t *testing.T) {
	g := newFakeGoogle("Keep the +plus and the word here")
	g.underlinedWords = []string{"+plus", "word"}
	c, file := openTestDoc(t, g)
	text, _ := os.ReadFile(file)
	if string(text) != "Keep the <u>+plus</u> and the <u>word</u> here\n" {
		t.Fatalf("artifact %q", text)
	}
	line := ParseLine("a <u>b</u> c")
	if line.Text != "a b c" || !slices.Equal(line.Styles, []Span{{Start: 2, End: 3, Underline: true}}) {
		t.Errorf("parsed %+v", line)
	}
	requests := fmt.Sprint(paragraphRequests(1, line, 0, false))
	if !strings.Contains(requests, "fields:bold,italic,underline,link") || !strings.Contains(requests, "underline:true") {
		t.Errorf("requests %s", requests)
	}
	editArtifact(t, file, func(s string) string { return strings.Replace(s, "here", "there", 1) })
	syncOrFail(t, c, file, nil)
	if g.paragraphs()[0] != "Keep the +plus and the word there" {
		t.Errorf("doc %q", g.paragraphs())
	}
}

func TestATabsMarkdownIsBuiltFromItsRunsAndKeepsItsTextThroughParseLine(t *testing.T) {
	tab := Tab{Paragraphs: []Paragraph{
		{Text: "Title", Heading: 1, Runs: []Run{{Text: "Title"}}},
		{Text: "a bold, slanted word", Runs: []Run{{Text: "a "}, {Text: "bold, ", Bold: true}, {Text: "slanted", Italic: true}, {Text: " "}, {Text: "word", Underline: true}}},
		{Text: "see the site", Runs: []Run{{Text: "see "}, {Text: "the site", Link: "https://example.com"}}},
		{Text: "1. not a list, *nor* [this]", Runs: []Run{{Text: "1. not a list, *nor* [this]"}}},
		{Text: "", Runs: []Run{{Text: ""}}},
		{Text: "first", Bullet: true, List: Numbered, ListID: "n", Runs: []Run{{Text: "first"}}},
		{Text: "second", Bullet: true, List: Numbered, ListID: "n", Runs: []Run{{Text: "second"}}},
		{Text: "to do", Bullet: true, List: Checkbox, Nesting: 1, Runs: []Run{{Text: "to do"}}},
	}}
	want := "# Title\n\na **bold,** *slanted* <u>word</u>\n\nsee [the site](https://example.com)\n\n" +
		"1\\. not a list, \\*nor\\* \\[this]\n\n1. first\n2. second\n  - [ ] to do\n"
	got := TabMarkdown(tab)
	if got != want {
		t.Fatalf("markdown\n%q, want\n%q", got, want)
	}
	for i, line := range NonBlankLines(got) {
		paragraphs := slices.DeleteFunc(slices.Clone(tab.Paragraphs), func(p Paragraph) bool { return p.Text == "" })
		if parsed := ParseLine(line); parsed.Text != paragraphs[i].Text {
			t.Errorf("line %q reads back as %q", line, parsed.Text)
		}
	}
}

func openTabbedDoc(t *testing.T) (*fakeGoogle, *Client, string, []string) {
	t.Helper()
	g := newFakeGoogle("Intro")
	g.more = []*fakeTab{ptr(newFakeTab("t.1", "Plans", 0, "Ship it")), ptr(newFakeTab("t.2", "Draft", 1, "Rough"))}
	c := fakeClient(t, g)
	dir := t.TempDir()
	shown, err := Open(c, dir, "https://docs.google.com/document/d/doc1/edit?tab=t.1", testNow)
	if err != nil {
		t.Fatal(err)
	}
	return g, c, shown, DocArtifacts(dir, "doc1")
}

func ptr[T any](v T) *T { return &v }

func TestEachTabOfADocIsAnArtifactAndTheLinkedTabIsShown(t *testing.T) {
	_, _, shown, files := openTabbedDoc(t)
	var names []string
	for _, file := range files {
		names = append(names, filepath.Base(file))
	}
	if want := []string{"gdoc-team-notes--tab-1.md", "gdoc-team-notes--plans.md", "gdoc-team-notes--plans--draft.md"}; !slices.Equal(names, want) {
		t.Fatalf("artifacts %q, want %q", names, want)
	}
	if shown != files[1] {
		t.Errorf("shown %s", shown)
	}
	text, _ := os.ReadFile(files[2])
	docState, _ := ReadState(files[2])
	if string(text) != "Rough\n" || docState.TabID != "t.2" || docState.TabTitle != "Draft" || docState.TabDepth != 1 || docState.TabIndex != 2 {
		t.Errorf("draft tab %q, state %+v", text, docState)
	}
}

func TestAnEditGoesToItsTabAndSomeoneElsesEditChangesOnlyItsTabsArtifact(t *testing.T) {
	g, c, _, files := openTabbedDoc(t)
	editArtifact(t, files[1], func(string) string { return "Ship it today\n" })
	syncOrFail(t, c, files[1], nil)
	if g.paragraphs()[0] != "Intro" || g.more[0].paragraphs()[0] != "Ship it today" {
		t.Fatalf("tabs %q %q", g.paragraphs(), g.more[0].paragraphs())
	}
	old := testNow.Add(-time.Hour)
	for _, file := range files {
		os.Chtimes(file, old, old)
	}
	g.edit(func(g *fakeGoogle) { g.more[1].text = "Rough, by Bo\n" })
	syncOrFail(t, c, files[0], nil)
	if text, _ := os.ReadFile(files[2]); string(text) != "Rough, by Bo\n" {
		t.Errorf("draft %q", text)
	}
	for _, file := range files[:2] {
		if info, _ := os.Stat(file); !info.ModTime().Equal(old) {
			t.Errorf("%s was written", filepath.Base(file))
		}
	}
}

func TestATabAddedGetsAnArtifactARenamedOneKeepsItsAndADeletedOneIsArchived(t *testing.T) {
	g, c, _, files := openTabbedDoc(t)
	state.SetOwner(ownerFile(files[0]), "session-1")
	g.edit(func(g *fakeGoogle) {
		g.more[0].title = "Roadmap"
		g.more = []*fakeTab{g.more[0], ptr(newFakeTab("t.3", "Later", 0, "Some day"))}
	})
	syncOrFail(t, c, files[0], nil)
	now := DocArtifacts(filepath.Dir(files[0]), "doc1")
	if len(now) != 3 || now[1] != files[1] || filepath.Base(now[2]) != "gdoc-team-notes--later.md" {
		t.Fatalf("artifacts %q", now)
	}
	if docState, _ := ReadState(files[1]); docState.TabTitle != "Roadmap" {
		t.Errorf("renamed tab %+v", docState)
	}
	if fileExists(files[2]) || !fileExists(filepath.Join(filepath.Dir(files[2]), "archive", filepath.Base(files[2]))) {
		t.Error("the deleted tab's artifact isn't archived")
	}
	if owner := state.Owner(ownerFile(now[2])); owner != "session-1" {
		t.Errorf("the new tab's owner is %q", owner)
	}
}

func TestAnArtifactFromBeforeTabsIsArchivedOnceTheDocHasSeveral(t *testing.T) {
	g := newFakeGoogle("Intro")
	c, file := openTestDoc(t, g)
	docState, _ := ReadState(file)
	docState.TabID, docState.TabTitle = "", ""
	WriteState(file, docState)
	g.edit(func(g *fakeGoogle) { g.more = []*fakeTab{ptr(newFakeTab("t.1", "Plans", 0, "Ship it"))} })
	syncOrFail(t, c, file, nil)
	var names []string
	for _, file := range DocArtifacts(filepath.Dir(file), "doc1") {
		names = append(names, filepath.Base(file))
	}
	if want := []string{"gdoc-team-notes--tab-1.md", "gdoc-team-notes--plans.md"}; !slices.Equal(names, want) || fileExists(file) {
		t.Errorf("artifacts %q, the old one still there: %v", names, fileExists(file))
	}
}

func TestATabAddedToAnOpenDocShowsAllItsLinesAsNotYetReviewed(t *testing.T) {
	g, c, _, files := openTabbedDoc(t)
	g.edit(func(g *fakeGoogle) { g.more = append(g.more, ptr(newFakeTab("t.3", "Later", 0, "Some day"))) })
	syncOrFail(t, c, files[0], nil)
	added := filepath.Join(filepath.Dir(files[0]), "gdoc-team-notes--later.reviewed")
	if reviewed, err := os.ReadFile(added); err != nil || len(reviewed) != 0 {
		t.Errorf("the added tab's reviewed text: %q, %v", reviewed, err)
	}
	if fileExists(strings.TrimSuffix(files[0], ".md") + ".reviewed") {
		t.Error("a tab the Doc already had was marked reviewed")
	}
}

func TestAnArchivedDocIsNotSyncedNorItsTabsRecreated(t *testing.T) {
	g, c, _, files := openTabbedDoc(t)
	dir := filepath.Dir(files[0])
	archived := func(file string) string { return filepath.Join(dir, "archive", filepath.Base(file)) }
	os.MkdirAll(filepath.Join(dir, "archive"), 0o755)
	for _, file := range files {
		os.Rename(file, archived(file))
	}
	g.edit(func(g *fakeGoogle) { g.more[0].text = "Ship it today" })
	w := &Watcher{Now: func() time.Time { return testNow.Add(time.Hour) }, NewClient: func() (*Client, error) { return c, nil }}
	w.SetWatched(dir, "")
	w.SyncDue()
	for _, file := range files {
		if fileExists(file) {
			t.Errorf("%s was recreated", filepath.Base(file))
		}
	}
	if text, _ := os.ReadFile(archived(files[1])); string(text) != "Ship it\n" {
		t.Errorf("the archived tab was synced: %q", text)
	}

	for _, file := range files[:2] {
		os.Rename(archived(file), file)
	}
	w.SyncDue()
	if text, _ := os.ReadFile(files[1]); string(text) != "Ship it today\n" {
		t.Errorf("brought back, the tab isn't synced: %q", text)
	}
	if fileExists(files[2]) {
		t.Error("a tab still archived was recreated")
	}
}

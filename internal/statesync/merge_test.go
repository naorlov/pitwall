package statesync

import (
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"testing"

	"pitwall/internal/state"
)

// fakeBlobs keeps contents in memory, each under a hash of its own.
type fakeBlobs map[string]string

func (b fakeBlobs) Read(hash string) ([]byte, error) {
	text, ok := b[hash]
	if !ok {
		return nil, fmt.Errorf("no blob %s", hash)
	}
	return []byte(text), nil
}

func (b fakeBlobs) Write(data []byte) (string, error) {
	for hash, text := range b {
		if text == string(data) {
			return hash, nil
		}
	}
	hash := fmt.Sprintf("blob%d", len(b))
	b[hash] = string(data)
	return hash, nil
}

// files makes a tree whose files hold the texts given, writing them to blobs.
func (b fakeBlobs) files(texts map[string]string) Tree {
	tree := Tree{}
	for p, text := range texts {
		hash, _ := b.Write([]byte(text))
		tree[p] = Entry{"100644", hash}
	}
	return tree
}

// texts are the tree's files' texts.
func (b fakeBlobs) texts(tree Tree) map[string]string {
	texts := map[string]string{}
	for p, entry := range tree {
		texts[p] = b[entry.Hash]
	}
	return texts
}

func merge(t *testing.T, blobs fakeBlobs, base, ours, theirs map[string]string) MergeResult {
	t.Helper()
	merged, err := Merge(blobs.files(base), blobs.files(ours), blobs.files(theirs), blobs, func(string) bool { return false })
	if err != nil {
		t.Fatal(err)
	}
	return merged
}

func expectFiles(t *testing.T, blobs fakeBlobs, merged MergeResult, want map[string]string) {
	t.Helper()
	if got := blobs.texts(merged.Tree); !maps.Equal(got, want) {
		t.Errorf("merged files:\n%v\nwant:\n%v", got, want)
	}
}

func TestChangesOnOneSideOnlyAreTakenFileByFile(t *testing.T) {
	blobs := fakeBlobs{}
	merged := merge(t, blobs,
		map[string]string{"p/later/a.md": "a", "p/plans/x.md": "x", "p/plans/x.rounds.json": "[]", "p/later/gone.md": "g"},
		map[string]string{"p/later/a.md": "a", "p/plans/x.md": "x edited here", "p/plans/x.rounds.json": "[]", "p/later/mine.md": "m"},
		map[string]string{"p/later/a.md": "a edited there", "p/plans/x.md": "x", "p/plans/x.rounds.json": "[1]", "p/later/theirs.md": "t", "p/later/gone.md": "g"})
	expectFiles(t, blobs, merged, map[string]string{
		"p/later/a.md": "a edited there", "p/plans/x.md": "x edited here", "p/plans/x.rounds.json": "[1]",
		"p/later/mine.md": "m", "p/later/theirs.md": "t",
	})
	if len(merged.Renamed)+len(merged.Renumbered) != 0 {
		t.Errorf("moved %v %v", merged.Renamed, merged.Renumbered)
	}
}

func TestAnIdeaEditedOnBothKeepsThisMachinesAndAddsTheOthersUnderANewName(t *testing.T) {
	blobs := fakeBlobs{}
	merged := merge(t, blobs,
		map[string]string{"p/later/2026-12-10-120000.md": "idea", "p/later/2026-12-10-120000.plan/plan.md": "plan"},
		map[string]string{"p/later/2026-12-10-120000.md": "idea, here", "p/later/2026-12-10-120000.plan/plan.md": "plan"},
		map[string]string{"p/later/2026-12-10-120000.md": "idea, there", "p/later/2026-12-10-120000.plan/plan.md": "plan, there", "p/later/2026-12-10-120000-2.md": "taken"})
	expectFiles(t, blobs, merged, map[string]string{
		"p/later/2026-12-10-120000.md": "idea, here", "p/later/2026-12-10-120000.plan/plan.md": "plan",
		"p/later/2026-12-10-120000-2.md": "taken",
		"p/later/2026-12-10-120000-3.md": "idea, there", "p/later/2026-12-10-120000-3.plan/plan.md": "plan, there",
	})
}

func TestAPlanEditedOnBothKeepsThisMachinesAndAddsTheOthersWholeUnderANewName(t *testing.T) {
	blobs := fakeBlobs{}
	base := map[string]string{"p/plans/cache.md": "v1", "p/plans/cache.owner": "a\n", "p/plans/cache.rounds.json": "[]", "p/artifacts/cache-2.md": "an artifact"}
	merged := merge(t, blobs, base,
		map[string]string{"p/plans/cache.md": "v2 here", "p/plans/cache.owner": "a\n", "p/plans/cache.rounds.json": "[]", "p/artifacts/cache-2.md": "an artifact"},
		map[string]string{"p/plans/cache.md": "v2 there", "p/plans/cache.owner": "b\n", "p/plans/cache.rounds.json": "[1]", "p/artifacts/cache-2.md": "an artifact"})
	expectFiles(t, blobs, merged, map[string]string{
		"p/plans/cache.md": "v2 here", "p/plans/cache.owner": "a\n", "p/plans/cache.rounds.json": "[]",
		"p/plans/cache-3.md": "v2 there", "p/plans/cache-3.owner": "b\n", "p/plans/cache-3.rounds.json": "[1]",
		"p/artifacts/cache-2.md": "an artifact",
	})
	if len(merged.Renamed) != 0 {
		t.Errorf("renamed this machine's: %v", merged.Renamed)
	}
}

func TestAnArtifactArchivedOnOneSideAndEditedOnTheOtherIsKeptBothWays(t *testing.T) {
	blobs := fakeBlobs{}
	merged := merge(t, blobs,
		map[string]string{"p/artifacts/notes.md": "v1", "p/artifacts/notes.versions/1.md": "v0"},
		map[string]string{"p/artifacts/archive/notes.md": "v1", "p/artifacts/notes.versions/1.md": "v0"},
		map[string]string{"p/artifacts/notes.md": "v2", "p/artifacts/notes.versions/1.md": "v0", "p/artifacts/notes.versions/2.md": "v1"})
	expectFiles(t, blobs, merged, map[string]string{
		"p/artifacts/archive/notes.md": "v1", "p/artifacts/notes.versions/1.md": "v0",
		"p/artifacts/notes-2.md": "v2", "p/artifacts/notes-2.versions/1.md": "v0", "p/artifacts/notes-2.versions/2.md": "v1",
	})
}

func TestAPlanArchivedOnOneSideKeepsItsNumberAndWhatIsBesideIt(t *testing.T) {
	blobs := fakeBlobs{}
	merged := merge(t, blobs,
		map[string]string{"p/plans/1-cache.approved.md": "v1", "p/plans/1-cache.approved.answered": "1\n"},
		map[string]string{"p/plans/archive/1-cache.approved.md": "v1", "p/plans/1-cache.approved.answered": "1\n"},
		map[string]string{"p/plans/1-cache.approved.md": "v1", "p/plans/1-cache.approved.answered": "1\n", "p/plans/2-ui.approved.md": "ui"})
	expectFiles(t, blobs, merged, map[string]string{
		"p/plans/archive/1-cache.approved.md": "v1", "p/plans/1-cache.approved.answered": "1\n", "p/plans/2-ui.approved.md": "ui",
	})
	if len(merged.Renumbered) != 0 {
		t.Errorf("renumbered: %v", merged.Renumbered)
	}
}

func TestANameBothMachinesGaveADocumentKeepsTheRemotesAndRenamesThisMachines(t *testing.T) {
	blobs := fakeBlobs{}
	merged := merge(t, blobs, map[string]string{},
		map[string]string{"p/plans/cache.md": "mine", "p/plans/cache.owner": "here\n", "p/plans/cache.thoughts": "why"},
		map[string]string{"p/plans/cache.md": "theirs", "p/plans/cache.owner": "there\n"})
	expectFiles(t, blobs, merged, map[string]string{
		"p/plans/cache.md": "theirs", "p/plans/cache.owner": "there\n",
		"p/plans/cache-2.md": "mine", "p/plans/cache-2.owner": "here\n", "p/plans/cache-2.thoughts": "why",
	})
	if want := map[string]string{"p/plans/cache.md": "p/plans/cache-2.md"}; !maps.Equal(merged.Renamed, want) {
		t.Errorf("renamed %v, want %v", merged.Renamed, want)
	}
}

func TestADocumentBothMachinesAddedAlikeIsOne(t *testing.T) {
	blobs := fakeBlobs{}
	same := map[string]string{"p/artifacts/x.md": "same", "p/artifacts/x.owner": "one\n"}
	merged := merge(t, blobs, map[string]string{}, same, same)
	expectFiles(t, blobs, merged, same)
}

func TestDecidedPlansNumberedAlikeOnBothRenumberThisMachines(t *testing.T) {
	blobs := fakeBlobs{}
	base := map[string]string{"p/plans/1-old.approved.md": "old"}
	merged := merge(t, blobs, base,
		map[string]string{"p/plans/1-old.approved.md": "old", "p/plans/2-mine.approved.md": "mine", "p/plans/2-mine.approved.owner": "here\n", "q/plans/2-elsewhere.rejected.md": "q"},
		map[string]string{"p/plans/1-old.approved.md": "old", "p/plans/2-theirs.rejected.md": "theirs", "p/plans/3-later.approved.md": "later"})
	expectFiles(t, blobs, merged, map[string]string{
		"p/plans/1-old.approved.md": "old", "p/plans/2-theirs.rejected.md": "theirs", "p/plans/3-later.approved.md": "later",
		"p/plans/4-mine.approved.md": "mine", "p/plans/4-mine.approved.owner": "here\n", "q/plans/2-elsewhere.rejected.md": "q",
	})
	if want := map[string]string{"p/plans/2-mine.approved.md": "p/plans/4-mine.approved.md"}; !maps.Equal(merged.Renumbered, want) {
		t.Errorf("renumbered %v, want %v", merged.Renumbered, want)
	}
}

func TestADecidedPlanAddedOnBothWithDifferentTextTakesTheNextNumberHere(t *testing.T) {
	blobs := fakeBlobs{}
	merged := merge(t, blobs, map[string]string{},
		map[string]string{"p/plans/3-cache.approved.md": "mine"},
		map[string]string{"p/plans/3-cache.approved.md": "theirs"})
	expectFiles(t, blobs, merged, map[string]string{"p/plans/3-cache.approved.md": "theirs", "p/plans/4-cache.approved.md": "mine"})
}

func TestAPlanDecidedHereAndCommentedOnThereKeepsBothCopies(t *testing.T) {
	blobs := fakeBlobs{}
	merged := merge(t, blobs,
		map[string]string{"p/plans/cache.md": "plan", "p/plans/cache.rounds.json": "[]", "p/plans/cache.owner": "a\n"},
		map[string]string{"p/plans/1-cache.approved.md": "plan", "p/plans/1-cache.approved.rounds.json": "[]", "p/plans/1-cache.approved.owner": "a\n"},
		map[string]string{"p/plans/cache.md": "plan", "p/plans/cache.rounds.json": "[1]", "p/plans/cache.owner": "a\n"})
	expectFiles(t, blobs, merged, map[string]string{
		"p/plans/1-cache.approved.md": "plan", "p/plans/1-cache.approved.rounds.json": "[]", "p/plans/1-cache.approved.owner": "a\n",
		"p/plans/cache.md": "plan", "p/plans/cache.rounds.json": "[1]", "p/plans/cache.owner": "a\n",
	})
}

func TestMarksBesideADocumentAreMergedRatherThanSplittingIt(t *testing.T) {
	blobs := fakeBlobs{}
	merged := merge(t, blobs,
		map[string]string{"p/plans/x.md": "x", "p/plans/x.answered": "1\n", "p/artifacts/y.md": "y", "p/artifacts/y.reviewed": "y0", "p/later/unfolded": "a.md\n"},
		map[string]string{"p/plans/x.md": "x", "p/plans/x.answered": "1\n2\n", "p/artifacts/y.md": "y", "p/artifacts/y.reviewed": "y here", "p/later/unfolded": "b.md\n"},
		map[string]string{"p/plans/x.md": "x", "p/plans/x.answered": "1\n3\n", "p/artifacts/y.md": "y", "p/artifacts/y.reviewed": "y there", "p/later/unfolded": "c.md\n"})
	expectFiles(t, blobs, merged, map[string]string{
		"p/plans/x.md": "x", "p/plans/x.answered": "1\n2\n3\n", "p/artifacts/y.md": "y", "p/artifacts/y.reviewed": "y here", "p/later/unfolded": "b.md\n",
	})
}

func TestProjectRecordsKeepEachMachinesCheckouts(t *testing.T) {
	record := func(namedFrom string, checkouts map[string][]string) string {
		text, _ := json.Marshal(state.ProjectRecord{NamedFrom: namedFrom, Checkouts: checkouts})
		return string(text)
	}
	blobs := fakeBlobs{}
	merged := merge(t, blobs,
		map[string]string{"p/project.json": record("git@github.com:a/p.git", map[string][]string{"mac": {"~/p"}, "old": {"~/q"}})},
		map[string]string{"p/project.json": record("git@github.com:a/p.git", map[string][]string{"mac": {"~/p", "~/p2"}, "old": {"~/q"}})},
		map[string]string{"p/project.json": record("git@github.com:a/p.git", map[string][]string{"mac": {"~/p"}, "box": {"~/Work/p"}})})
	var got state.ProjectRecord
	json.Unmarshal([]byte(blobs.texts(merged.Tree)["p/project.json"]), &got)
	want := map[string][]string{"mac": {"~/p", "~/p2"}, "box": {"~/Work/p"}}
	if got.NamedFrom != "git@github.com:a/p.git" || !reflect.DeepEqual(got.Checkouts, want) {
		t.Errorf("merged record %+v, want checkouts %v", got, want)
	}
	merged = merge(t, blobs, map[string]string{},
		map[string]string{"p/project.json": record("~/p", map[string][]string{"mac": {"~/p"}})},
		map[string]string{"p/project.json": record("~/p", map[string][]string{"box": {"~/p"}})})
	got = state.ProjectRecord{}
	json.Unmarshal([]byte(blobs.texts(merged.Tree)["p/project.json"]), &got)
	if want := map[string][]string{"mac": {"~/p"}, "box": {"~/p"}}; !reflect.DeepEqual(got.Checkouts, want) {
		t.Errorf("records both machines added merged to %+v, want %v", got, want)
	}
}

func TestSettingsChangedOnBothAreMergedKeyByKey(t *testing.T) {
	blobs := fakeBlobs{}
	merged := merge(t, blobs,
		map[string]string{"settings.json": `{"split_view":{"Plan":true}}`},
		map[string]string{"settings.json": `{"split_view":{"Plan":false,"Changes":true}}`},
		map[string]string{"settings.json": `{"split_view":{"Plan":true,"Artifacts":true},"other":1}`})
	var got map[string]any
	json.Unmarshal([]byte(blobs.texts(merged.Tree)["settings.json"]), &got)
	want := map[string]any{"split_view": map[string]any{"Plan": false, "Changes": true, "Artifacts": true}, "other": 1.0}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("merged settings %v, want %v", got, want)
	}
}

func TestFilesOfNoKnownKindChangedOnBothKeepBoth(t *testing.T) {
	blobs := fakeBlobs{}
	merged := merge(t, blobs,
		map[string]string{"p/plans/notes.txt": "1"},
		map[string]string{"p/plans/notes.txt": "2"},
		map[string]string{"p/plans/notes.txt": "3"})
	expectFiles(t, blobs, merged, map[string]string{"p/plans/notes.txt": "2", "p/plans/notes-2.txt": "3"})
}

func TestDocumentsAreGroupedByName(t *testing.T) {
	for p, want := range map[string]document{
		"p/plans/x.md":                    {"p/plans", "x", plan},
		"p/plans/x.rounds.json":           {"p/plans", "x", plan},
		"p/plans/2-x.approved.owner":      {"p/plans", "2-x.approved", plan},
		"p/artifacts/archive/y.md":        {"p/artifacts", "y", artifact},
		"p/plans/archive/2-x.approved.md": {"p/plans", "2-x.approved", plan},
		"p/artifacts/y.versions/a/b.md":   {"p/artifacts", "y", artifact},
		"p/later/2026.md":                 {"p/later", "2026", idea},
		"p/later/dropped/2026.plan/x.md":  {"p/later/dropped", "2026", idea},
		"p/later/unfolded":                {"p/later/unfolded", "", otherFile},
		"p/project.json":                  {"p/project.json", "", otherFile},
		"settings.json":                   {"settings.json", "", otherFile},
		"p/artifacts/archive/stray.thing": {"p/artifacts/archive/stray.thing", "", otherFile},
	} {
		if got, _ := documentOf(p); got != want {
			t.Errorf("documentOf(%s) = %+v, want %+v", p, got, want)
		}
	}
}

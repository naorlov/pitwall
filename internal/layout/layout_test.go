package layout

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A made-up chain: 0.6.0 moves notes.txt into notes/, and 0.9.0 renames it.
func chain(failAt string) []Layout {
	return []Layout{
		{Version: First},
		{Version: "0.6.0", Copy: func(dir string) ([]string, error) {
			old := filepath.Join(dir, "notes.txt")
			data, err := os.ReadFile(old)
			if err != nil {
				return nil, err
			}
			os.MkdirAll(filepath.Join(dir, "notes"), 0o755)
			return []string{old}, os.WriteFile(filepath.Join(dir, "notes", "notes.txt"), data, 0o644)
		}},
		{Version: "0.9.0", Copy: func(dir string) ([]string, error) {
			if failAt == "0.9.0" {
				return nil, errors.New("cut short")
			}
			old := filepath.Join(dir, "notes", "notes.txt")
			data, err := os.ReadFile(old)
			if err != nil {
				return nil, err
			}
			return []string{old}, os.WriteFile(filepath.Join(dir, "notes", "all.txt"), data, 0o644)
		}},
	}
}

func TestAStateDirWithNoLayoutFileHasTheFirstLayout(t *testing.T) {
	dir := t.TempDir()
	if Recorded(dir) != "0.4.27" || RequiredVersion(dir, Known) != "" || len(Pending(dir, Known)) != 0 {
		t.Fatalf("recorded %s, required version %q, pending %v", Recorded(dir), RequiredVersion(dir, Known), Pending(dir, Known))
	}
	if done, err := Migrate(dir, Known); err != nil || len(done) != 0 || exists(filepath.Join(dir, FileName)) {
		t.Fatalf("today's layout migrated: %v %v", done, err)
	}
}

func TestForVersionIsTheLatestLayoutAtOrBelowIt(t *testing.T) {
	for version, want := range map[string]string{"0.4.27": "0.4.27", "0.5.9": "0.4.27", "0.6.0": "0.6.0", "0.7.3": "0.6.0", "1.0.0": "0.9.0"} {
		if got := ForVersion(chain(""), version); got != want {
			t.Errorf("%s writes %s, want %s", version, got, want)
		}
	}
}

func TestMigrateResumesAfterLastCompletedStep(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("kept"), 0o644)
	done, err := Migrate(dir, chain("0.9.0"))
	if err == nil || !slices.Equal(done, []string{"0.6.0"}) || Recorded(dir) != "0.6.0" {
		t.Fatalf("done %v, err %v, layout %s", done, err, Recorded(dir))
	}
	if !exists(filepath.Join(dir, "migrated-0.4.27-to-0.6.0", "notes.txt")) || exists(filepath.Join(dir, "notes.txt")) {
		t.Error("the replaced file wasn't moved aside")
	}
	done, err = Migrate(dir, chain(""))
	if err != nil || !slices.Equal(done, []string{"0.9.0"}) || Recorded(dir) != "0.9.0" {
		t.Fatalf("resumed: done %v, err %v, layout %s", done, err, Recorded(dir))
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "notes", "all.txt")); string(data) != "kept" {
		t.Errorf("notes/all.txt holds %q", data)
	}
	if !exists(filepath.Join(dir, "migrated-0.6.0-to-0.9.0", "notes", "notes.txt")) {
		t.Error("the second step's replaced file wasn't moved aside")
	}
}

func TestAnOldBinaryNamesTheVersionANewerLayoutNeeds(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)
	Migrate(dir, chain(""))
	if needed := RequiredVersion(dir, Known); needed != "0.9.0" {
		t.Fatalf("needs %q", needed)
	}
	if done, err := Migrate(dir, Known); err != nil || len(done) != 0 || Recorded(dir) != "0.9.0" {
		t.Fatalf("an old binary migrated: %v %v %s", done, err, Recorded(dir))
	}
	t.Setenv("XDG_STATE_HOME", filepath.Dir(dir))
	os.Rename(dir, filepath.Join(filepath.Dir(dir), "pitwall"))
	if message := ReadOnlyMessage(); !strings.Contains(message, "pitwall 0.9.0 or newer") {
		t.Errorf("message %q", message)
	}
}

func TestMigrateWaitsForRunningSessionsThenNotifiesThem(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	dir := filepath.Join(root, "state")
	os.MkdirAll(filepath.Join(dir, "github.com-x-y", "session-a"), 0o755)
	os.WriteFile(filepath.Join(dir, "github.com-x-y", "session-a", "status.md"), []byte("# Goal\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(root, ".claude", "sessions"), 0o755)
	os.WriteFile(filepath.Join(root, ".claude", "sessions", strconv.Itoa(os.Getpid())+".json"), []byte(`{"sessionId":"session-a"}`), 0o644)

	if done, _ := MigrateWhenSafe(dir, chain(""), func() []string { return []string{"a pitwall process"} }); len(done) != 0 {
		t.Fatal("migrated while an old pane ran")
	}
	done, err := MigrateWhenSafe(dir, chain(""), func() []string { return nil })
	if err != nil || len(done) != 2 {
		t.Fatalf("done %v, err %v", done, err)
	}
	inbox, _ := os.ReadFile(filepath.Join(dir, "github.com-x-y", "session-a", "inbox"))
	if !strings.Contains(string(inbox), "layout 0.9.0") || !strings.Contains(string(inbox), "Read instructions.md again") {
		t.Errorf("inbox %q", inbox)
	}
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

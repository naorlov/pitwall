package sessionlist

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	"pitwall/internal/state"
)

func writeFile(t *testing.T, path, text string, modified time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(path, modified, modified)
}

func TestTheSessionsOfADirectoryAreItsClaudeAndKimiSessionsNewestFirstWithTheirStatus(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("KIMI_CODE_HOME", "")
	repo := filepath.Join(home, "repo")
	os.MkdirAll(repo, 0o755)
	if err := exec.Command("git", "init", "-q", repo).Run(); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	claudeProjects := filepath.Join(home, ".claude", "projects", regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(repo, "-"))
	writeFile(t, filepath.Join(claudeProjects, "zz-test-old.jsonl"),
		`{"type":"ai-title","aiTitle":"Generated"}`+"\n"+`{"type":"custom-title","customTitle":"Renamed"}`+"\n", now.Add(-48*time.Hour))
	writeFile(t, filepath.Join(claudeProjects, "zz-test-new.jsonl"), `{"type":"ai-title","aiTitle":"Newest"}`+"\n", now.Add(-time.Minute))
	writeFile(t, filepath.Join(home, ".claude", "projects", "-elsewhere", "zz-test-elsewhere.jsonl"), "{}\n", now)
	kimiDir := filepath.Join(home, ".kimi-code")
	kimiSession := filepath.Join(kimiDir, "sessions", "wd_repo", "session_zz-test-kimi")
	writeFile(t, filepath.Join(kimiDir, "session_index.jsonl"),
		`{"sessionId":"session_zz-test-kimi","sessionDir":"`+kimiSession+`","workDir":"`+repo+`"}`+"\n"+
			`{"sessionId":"session_zz-test-archived","sessionDir":"`+kimiSession+`-archived","workDir":"`+repo+`"}`+"\n", now)
	writeFile(t, filepath.Join(kimiSession, "state.json"),
		`{"title":"Kimi's","cwd":"`+repo+`","createdAt":1,"updatedAt":`+strconv.FormatInt(now.Add(-3*time.Hour).UnixMilli(), 10)+`}`, now)
	writeFile(t, filepath.Join(kimiSession+"-archived", "state.json"), `{"title":"Gone","archived":true}`, now)

	statusFile, err := state.CreateSessionFolder("zz-test-old", repo, "# Goal\nShip it\n\n# Waiting on you\n- Which?\n  - this\n  - that\n\n# Steps\n- [x] one\n- [>] two\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := state.CreateSessionFolder("zz-test-gone", repo, "# Goal\nNo goal yet: the agent sets it on its first reply.\n"); err != nil {
		t.Fatal(err)
	}
	os.Chtimes(filepath.Join(filepath.Dir(filepath.Dir(statusFile)), "zz-test-gone", "status.md"), now.Add(-72*time.Hour), now.Add(-72*time.Hour))

	got := In(repo, false)
	var ids []string
	for _, session := range got {
		ids = append(ids, session.ID)
	}
	if want := []string{"zz-test-new", "session_zz-test-kimi", "zz-test-old"}; !slices.Equal(ids, want) {
		t.Fatalf("In() = %v, want %v", ids, want)
	}
	if got[0].Title != "Newest" || got[0].Agent != "claude" || got[0].Goal != "" || got[0].StepCount != 0 {
		t.Fatalf("the newest session = %+v", got[0])
	}
	if got[1].Agent != "kimi" || got[1].Title != "Kimi's" || !got[1].Resumable {
		t.Fatalf("the Kimi session = %+v", got[1])
	}
	if old := got[2]; old.Title != "Renamed" || old.Goal != "Ship it" || old.StepsDone != 1 || old.StepCount != 2 || old.QuestionCount != 1 {
		t.Fatalf("the session with a status = %+v", old)
	}

	all := In(repo, true)
	if len(all) != 4 || all[3].ID != "zz-test-gone" || all[3].Resumable || all[3].Goal != "" {
		t.Fatalf("In(all) = %+v", all)
	}
}

func TestTheSessionsWithAStatusAreListedNewestStatusFirstFromAnyDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	t.Setenv("KIMI_CODE_HOME", "")
	now := time.Now()
	writeFile(t, filepath.Join(home, ".claude", "projects", "-somewhere", "zz-test-titled.jsonl"), `{"type":"ai-title","aiTitle":"Titled"}`+"\n", now)
	for id, ago := range map[string]time.Duration{"zz-test-titled": time.Hour, "zz-test-newest": time.Minute, "zz-test-oldest": 48 * time.Hour} {
		statusFile, err := state.CreateSessionFolder(id, home, "# Goal\nGoal of "+id+"\n\n# Steps\n- [x] one\n")
		if err != nil {
			t.Fatal(err)
		}
		os.Chtimes(statusFile, now.Add(-ago), now.Add(-ago))
	}

	got := Newest(2)
	if len(got) != 2 || got[0].ID != "zz-test-newest" || got[1].ID != "zz-test-titled" {
		t.Fatalf("Newest(2) = %+v", got)
	}
	if titled := got[1]; titled.Title != "Titled" || titled.Agent != "claude" || titled.Goal != "Goal of zz-test-titled" || titled.StepsDone != 1 {
		t.Fatalf("the titled session = %+v", titled)
	}
}

func TestAgoSaysTheLargestUnit(t *testing.T) {
	now := time.Now()
	for elapsed, want := range map[time.Duration]string{5 * time.Minute: "5m", 3 * time.Hour: "3h", 50 * time.Hour: "2d"} {
		if got := Ago(now.Add(-elapsed), now); got != want {
			t.Errorf("Ago(%v) = %q, want %q", elapsed, got, want)
		}
	}
}

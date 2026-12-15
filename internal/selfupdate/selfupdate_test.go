package selfupdate

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// cloneBehind makes a bare upstream and two clones of it, and gives the second, which a commit
// pushed from the first leaves behind once it fetches.
func cloneBehind(t *testing.T) (clone, other string) {
	t.Helper()
	root := t.TempDir()
	upstream, other, clone := filepath.Join(root, "upstream.git"), filepath.Join(root, "other"), filepath.Join(root, "clone")
	git(t, root, "init", "-q", "--bare", upstream)
	git(t, root, "clone", "-q", upstream, other)
	os.WriteFile(filepath.Join(other, "a"), []byte("a\n"), 0o644)
	git(t, other, "add", "a")
	git(t, other, "commit", "-qm", "first")
	git(t, other, "push", "-q", "origin", "HEAD")
	git(t, root, "clone", "-q", upstream, clone)
	os.WriteFile(filepath.Join(other, "b"), []byte("b\n"), 0o644)
	git(t, other, "add", "b")
	git(t, other, "commit", "-qm", "second")
	git(t, other, "push", "-q", "origin", "HEAD")
	return clone, other
}

func TestACleanCloneBehindItsUpstreamCanPull(t *testing.T) {
	clone, _ := cloneBehind(t)
	if status, ok := Check(clone); !ok || status.Behind != 0 {
		t.Fatalf("before the fetch: %+v %v", status, ok)
	}
	if err := Fetch(clone); err != nil {
		t.Fatal(err)
	}
	status, ok := Check(clone)
	if !ok || status.Behind != 1 || status.Ahead != 0 || status.Dirty || !status.CanPull() || status.Head != Head(clone) {
		t.Fatalf("got %+v %v", status, ok)
	}
}

func TestACloneWithWorkOfItsOwnIsNotPulled(t *testing.T) {
	clone, _ := cloneBehind(t)
	Fetch(clone)
	os.WriteFile(filepath.Join(clone, "a"), []byte("changed\n"), 0o644)
	if status, _ := Check(clone); !status.Dirty || status.CanPull() {
		t.Fatalf("with changes: %+v", status)
	}
	git(t, clone, "commit", "-qam", "mine")
	if status, _ := Check(clone); status.Ahead != 1 || status.Behind != 1 || status.CanPull() {
		t.Fatalf("with a commit of its own: %+v", status)
	}
}

func TestACloneWithNoUpstreamCantBeChecked(t *testing.T) {
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "only")
	if _, ok := Check(dir); ok {
		t.Fatal("checked a clone with no upstream")
	}
}

// fakePane starts a process and records it as a pane on clone.
func fakePane(t *testing.T, clone string) int {
	t.Helper()
	command := exec.Command("sleep", "60")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { command.Process.Kill(); command.Wait() })
	pid := command.Process.Pid
	os.MkdirAll(panesDir(), 0o700)
	os.WriteFile(filepath.Join(panesDir(), strconv.Itoa(pid)), []byte(paneRecord(clone, pid)), 0o600)
	return pid
}

func TestOtherPanesAreThoseRecordedOnTheCloneWhoseProcessStillRuns(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	forget := RecordPane("/clone")
	ours := fakePane(t, "/clone")
	fakePane(t, "/another-clone")
	stale := filepath.Join(panesDir(), "999999")
	os.WriteFile(stale, []byte("/clone\nnot when it started\n"), 0o600)
	if got := OtherPanes("/clone"); !slices.Equal(got, []int{ours}) {
		t.Fatalf("got %v, want %v", got, []int{ours})
	}
	if _, err := os.Stat(stale); err == nil {
		t.Error("the stale record is kept")
	}
	forget()
	if _, err := os.Stat(filepath.Join(panesDir(), strconv.Itoa(os.Getpid()))); err == nil {
		t.Error("this pane's record outlives it")
	}
}

func TestRestartPaneWaitsForThePaneToWriteItsRecordAgain(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	pid := restartablePane(t)
	time.Sleep(20 * time.Millisecond)
	if !RestartPane(pid, 5*time.Second) {
		t.Fatal("the pane didn't come back")
	}
}

func TestRestartPaneGivesUpOnAPaneThatDoesntComeBack(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	command := exec.Command("sh", "-c", `trap '' USR1; while :; do sleep 0.05; done`)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { command.Process.Kill(); command.Wait() })
	pid := command.Process.Pid
	os.MkdirAll(panesDir(), 0o700)
	os.WriteFile(filepath.Join(panesDir(), strconv.Itoa(pid)), []byte(paneRecord("/clone", pid)), 0o600)
	time.Sleep(20 * time.Millisecond)
	if RestartPane(pid, 300*time.Millisecond) {
		t.Fatal("a pane that never wrote its record again came back")
	}
}

// restartablePane is a process with a pane record that it writes again on SIGUSR1.
func restartablePane(t *testing.T) int {
	t.Helper()
	os.MkdirAll(panesDir(), 0o700)
	script := `record="$1/$$"; trap 'cp "$record" "$record.new" && mv "$record.new" "$record"' USR1; while :; do sleep 0.05; done`
	command := exec.Command("sh", "-c", script, "sh", panesDir())
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { command.Process.Kill(); command.Wait() })
	pid := command.Process.Pid
	os.WriteFile(filepath.Join(panesDir(), strconv.Itoa(pid)), []byte(paneRecord("/clone", pid)), 0o600)
	return pid
}

func TestLastUpdateCheckIsKeptPerClone(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	if _, ok := ReadLastCheck("/clone"); ok {
		t.Fatal("a check is read before any was made")
	}
	at := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	RecordCheck("/clone", LastCheck{At: at, Status: UpstreamStatus{Head: "abc", Behind: 2}, OK: true})
	RecordCheck("/another-clone", LastCheck{At: at.Add(time.Hour)})
	check, ok := ReadLastCheck("/clone")
	if !ok || !check.At.Equal(at) || check.Status.Behind != 2 || !check.OK {
		t.Fatalf("check %+v, %v", check, ok)
	}
}

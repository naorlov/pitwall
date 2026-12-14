package widgets

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSettingsAreReadFromAnyLineAndTheLastCounts(t *testing.T) {
	s := ParseSettings("#!/bin/sh\n# title: not mine\n#widget title rclone copy\necho hi\n#widget every 2s\n  #widget every 500ms\n#widget size wide\n#widget height 12\n#widget step Copy to s2\n#widget colour red\n", "copy")
	if s.Title != "rclone copy" || s.Every != MinEvery || !s.Wide || s.Height != 12 || s.Step != "Copy to s2" {
		t.Errorf("got %+v", s)
	}
	if len(s.Problems) != 1 || !strings.Contains(s.Problems[0], "colour") {
		t.Errorf("problems %q", s.Problems)
	}
	if d := ParseSettings("", "x"); d.Title != "x" || d.Every != DefaultEvery {
		t.Errorf("defaults %+v", d)
	}
}

func TestAHiddenWidgetRunsAtTheLongerOfAMinuteAndItsOwnInterval(t *testing.T) {
	for _, c := range []struct {
		script       string
		shown, hiddn time.Duration
	}{
		{"", 5 * time.Second, time.Minute},
		{"#widget every 10m", 10 * time.Minute, 10 * time.Minute},
		{"#widget every 2s\n#widget hidden-every 10s", 2 * time.Second, 10 * time.Second},
	} {
		s := ParseSettings(c.script, "w")
		if s.Interval(true) != c.shown || s.Interval(false) != c.hiddn {
			t.Errorf("%q: shown %v hidden %v", c.script, s.Interval(true), s.Interval(false))
		}
	}
	if s := ParseSettings("#widget every 1s", "w"); s.RunTimeout() != time.Second {
		t.Errorf("timeout %v", s.RunTimeout())
	}
	if s := ParseSettings("#widget every 1m\n#widget timeout 5m", "w"); s.RunTimeout() != MaxTimeout {
		t.Errorf("timeout %v", s.RunTimeout())
	}
}

func TestAScriptIsStoppedAtItsTimeoutAndItsOutputCut(t *testing.T) {
	dir := t.TempDir()
	slow := filepath.Join(dir, "slow.sh")
	os.WriteFile(slow, []byte("echo started\nsleep 5\necho never\n"), 0o644)
	start := time.Now()
	run := RunScript(slow, dir, 300*time.Millisecond)
	if !run.TimedOut || time.Since(start) > 3*time.Second || !strings.Contains(run.Output, "started") {
		t.Errorf("slow run: %+v after %v", run, time.Since(start))
	}
	chatty := filepath.Join(dir, "chatty.sh")
	os.WriteFile(chatty, []byte("#!/bin/sh\nhead -c 200000 /dev/zero | tr '\\0' x\nexit 3\n"), 0o644)
	run = RunScript(chatty, dir, 5*time.Second)
	if !run.Truncated || len(run.Output) != OutputCap || run.ExitCode != 3 {
		t.Errorf("chatty run: cut %v, %d bytes, exit %d", run.Truncated, len(run.Output), run.ExitCode)
	}
}

func TestNumbersAreTakenFromTheLastMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, output string
		want            float64
	}{
		{`(\d+)%`, "10%\n42%\n", 42},
		{`Transferred:\s+(\d+ / \d+)`, "Transferred: 3 / 12, 25%", 25},
		{`rate (\S+)`, "rate 3.5MiB/s", 3.5},
	} {
		if got, ok := Number(regexp.MustCompile(c.pattern), c.output); !ok || got != c.want {
			t.Errorf("%s in %q: %v %v", c.pattern, c.output, got, ok)
		}
	}
}

func TestTheRunnerRunsAtTheIntervalAndReactsToTheOutput(t *testing.T) {
	var mu sync.Mutex
	outputs := []string{"copying 10%", "error: lost connection", "error: lost connection", "copied 100%"}
	runs, notified, told := 0, []string{}, []string{}
	r := &Runner{
		Notify:    func(title, message string) { mu.Lock(); notified = append(notified, title+": "+message); mu.Unlock() },
		TellAgent: func(request string) { mu.Lock(); told = append(told, request); mu.Unlock() },
		RunScript: func(file, dir string, timeout time.Duration) Run {
			mu.Lock()
			defer mu.Unlock()
			runs++
			return Run{Output: outputs[min(runs-1, len(outputs)-1)]}
		},
	}
	w := Widget{Name: "copy", File: "copy.sh", Settings: ParseSettings("#widget title Copy\n#widget progress (\\d+)%\n#widget done-when copied 100%\n#widget notify-when error\n#widget tell-agent-when lost connection", "copy")}
	settle := func() {
		for range 100 {
			if s := r.States()["copy"]; !s.Running {
				return
			}
			time.Sleep(time.Millisecond)
		}
	}
	now := time.Unix(0, 0)
	tick := func(shown bool, after time.Duration) {
		now = now.Add(after)
		r.Tick([]Widget{w}, map[string]bool{"copy": shown}, ".", now)
		settle()
	}
	tick(false, 0)
	tick(false, 30*time.Second)
	if runs != 1 {
		t.Fatalf("hidden, it ran again within a minute: %d runs", runs)
	}
	if s := r.States()["copy"]; !s.HasProgress || s.Progress != 10 {
		t.Errorf("progress %+v", s)
	}
	tick(true, time.Second)
	if runs != 2 {
		t.Fatalf("coming into view didn't run it: %d runs", runs)
	}
	tick(true, 5*time.Second)
	tick(true, 5*time.Second)
	tick(true, 5*time.Second)
	if runs != 4 || !r.States()["copy"].Done {
		t.Fatalf("%d runs, done %v", runs, r.States()["copy"].Done)
	}
	tick(true, 5*time.Second)
	if runs != 4 {
		t.Errorf("a done widget ran again")
	}
	if want := []string{"Copy: error: lost connection", "Copy: done: copied 100%"}; strings.Join(notified, "|") != strings.Join(want, "|") {
		t.Errorf("notified %q", notified)
	}
	if len(told) != 1 || !strings.HasPrefix(told[0], "@widget copy: ") || !strings.Contains(told[0], "lost connection") {
		t.Errorf("told %q", told)
	}
}

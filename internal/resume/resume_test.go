package resume

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"pitwall/internal/state"
)

// newSession is a session with steps, and fake systemd-run and systemctl that log their arguments.
func newSession(t *testing.T, steps string) (statusFile, log string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	bin := t.TempDir()
	log = filepath.Join(bin, "log")
	for _, name := range []string{"systemd-run", "systemctl", "launchctl"} {
		os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho "+name+" \"$@\" >> "+log+"\n"), 0o755)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	statusFile, err := state.CreateSessionFolder("zz-test-limited", t.TempDir(), "# Goal\nWork\n\n# Steps\n"+steps)
	if err != nil {
		t.Fatal(err)
	}
	return statusFile, log
}

func writeRateLimits(t *testing.T, statusFile string, fiveHour, sevenDay float64, fiveHourResets, sevenDayResets time.Time) {
	t.Helper()
	text := fmt.Sprintf(`{"read_at": %q, "rate_limits": {"five_hour": {"used_percentage": %g, "resets_at": %d}, "seven_day": {"used_percentage": %g, "resets_at": %d}}}`,
		time.Now().Format(time.RFC3339), fiveHour, fiveHourResets.Unix(), sevenDay, sevenDayResets.Unix())
	os.WriteFile(state.SessionFile(statusFile, "ratelimits.json"), []byte(text), 0o644)
}

func TestTheWindowThatRanOutIsTheFullOneOrTheFullestOnALimitStop(t *testing.T) {
	statusFile, _ := newSession(t, "- [>] Build\n")
	now := time.Now().Truncate(time.Second)
	soon, later := now.Add(2*time.Hour), now.Add(30*time.Hour)

	writeRateLimits(t, statusFile, 97, 60, soon, later)
	if window, ok := ExhaustedWindow(statusFile, false, now); ok {
		t.Errorf("a window at 97%% with no limit stop ran out: %+v", window)
	}
	if window, ok := ExhaustedWindow(statusFile, true, now); !ok || window.Name != "5h" || !window.ResetsAt.Equal(soon) {
		t.Errorf("on a limit stop, got %+v, %v; want the 5h window", window, ok)
	}
	writeRateLimits(t, statusFile, 100, 100, soon, later)
	if window, ok := ExhaustedWindow(statusFile, false, now); !ok || window.Name != "7d" {
		t.Errorf("with both full, got %+v, %v; want the weekly window, which resets last", window, ok)
	}
	writeRateLimits(t, statusFile, 100, 40, now.Add(-time.Minute), later)
	if window, ok := ExhaustedWindow(statusFile, false, now); ok {
		t.Errorf("a window that has already reset ran out: %+v", window)
	}
}

func TestArmRecordsTheWaitAndStartsAOneShotTimer(t *testing.T) {
	statusFile, log := newSession(t, "- [>] Build\n")
	resets := time.Now().Add(time.Hour).Truncate(time.Second)
	writeRateLimits(t, statusFile, 100, 50, resets, resets.Add(48*time.Hour))
	window, _ := ExhaustedWindow(statusFile, false, time.Now())
	if err := Arm(statusFile, window); err != nil {
		t.Fatal(err)
	}
	wait, ok := Read(statusFile)
	if !ok || wait.Window != "5h" || !wait.ResetsAt.Equal(resets) {
		t.Fatalf("the wait is %+v, %v", wait, ok)
	}
	ran, _ := os.ReadFile(log)
	if runtime.GOOS == "darwin" {
		checkLaunchAgent(t, string(ran), wait.FireAt())
		return
	}
	if !strings.Contains(string(ran), "systemd-run --user --unit=pitwall-resume-zz-test-limited") || !strings.Contains(string(ran), "resume-fire zz-test-limited") {
		t.Errorf("ran:\n%s", ran)
	}
	if !strings.Contains(string(ran), "--setenv=XDG_STATE_HOME="+os.Getenv("XDG_STATE_HOME")) {
		t.Errorf("the timer doesn't get the state dir:\n%s", ran)
	}
	seconds := int(time.Until(wait.FireAt()).Seconds())
	if !strings.Contains(string(ran), fmt.Sprintf("--on-active=%ds", seconds)) && !strings.Contains(string(ran), fmt.Sprintf("--on-active=%ds", seconds+1)) {
		t.Errorf("the timer isn't set for the reset plus %v (%ds):\n%s", Margin, seconds, ran)
	}
}

// checkLaunchAgent checks what macOS gets in place of systemd-run: a launchd agent that runs resume-fire
// with the state dir at the minute after at, bootstrapped with launchctl.
func checkLaunchAgent(t *testing.T, ran string, at time.Time) {
	t.Helper()
	if !strings.Contains(ran, "launchctl bootstrap gui/"+strconv.Itoa(os.Getuid())+" "+launchAgentFile("zz-test-limited")) {
		t.Errorf("the launchd agent wasn't bootstrapped; ran:\n%s", ran)
	}
	plist, _ := os.ReadFile(launchAgentFile("zz-test-limited"))
	minute := at.Local().Truncate(time.Minute).Add(time.Minute)
	for _, want := range []string{
		"<string>resume-fire</string>\n\t\t<string>zz-test-limited</string>",
		"<key>XDG_STATE_HOME</key>\n\t\t<string>" + os.Getenv("XDG_STATE_HOME") + "</string>",
		fmt.Sprintf("<key>Day</key>\n\t\t<integer>%d</integer>\n\t\t<key>Hour</key>\n\t\t<integer>%d</integer>\n\t\t<key>Minute</key>\n\t\t<integer>%d</integer>", minute.Day(), minute.Hour(), minute.Minute()),
	} {
		if !strings.Contains(string(plist), want) {
			t.Errorf("the launchd agent lacks %q:\n%s", want, plist)
		}
	}
}

func TestFireQueuesTheRequestOnceTheWaitIsOverAndOnlyOnce(t *testing.T) {
	statusFile, _ := newSession(t, "- [>] Build\n")
	resets := time.Now().Add(time.Hour)
	if err := write(statusFile, Wait{Window: "5h", ResetsAt: resets}); err != nil {
		t.Fatal(err)
	}
	inbox := state.SessionFile(statusFile, "inbox")
	if Fire(statusFile, resets.Add(Margin-time.Second)) || state.Exists(inbox) {
		t.Fatal("fired before the wait was over")
	}
	if !Fire(statusFile, resets.Add(Margin)) {
		t.Fatal("didn't fire once the wait was over")
	}
	if text, _ := os.ReadFile(inbox); string(text) != Request+"\n" {
		t.Errorf("the inbox holds %q", text)
	}
	if Fire(statusFile, resets.Add(time.Hour)) {
		t.Error("fired twice")
	}
	if state.Exists(File(statusFile)) {
		t.Error("the wait is left once it fired")
	}
}

func TestFireQueuesNothingAfterTheUserTypedOrWithNoStepInProgressOrTurnedOff(t *testing.T) {
	for name, setUp := range map[string]func(statusFile string){
		"typed since": func(statusFile string) {
			state.AppendRequest(state.SessionFile(statusFile, "delivered"), "stop for today")
		},
		"no step in progress": func(statusFile string) {
			os.WriteFile(statusFile, []byte("# Goal\nWork\n\n# Steps\n- [x] Build\n"), 0o644)
		},
		"turned off": func(statusFile string) { TurnOff(statusFile) },
	} {
		t.Run(name, func(t *testing.T) {
			statusFile, log := newSession(t, "- [>] Build\n")
			resets := time.Now().Add(time.Hour)
			write(statusFile, Wait{Window: "5h", ResetsAt: resets})
			setUp(statusFile)
			if Fire(statusFile, resets.Add(Margin)) {
				t.Error("fired")
			}
			if text, _ := os.ReadFile(state.SessionFile(statusFile, "inbox")); len(text) > 0 {
				t.Errorf("the inbox holds %q", text)
			}
			if name == "turned off" {
				stopped := "systemctl --user stop pitwall-resume-zz-test-limited.timer"
				if runtime.GOOS == "darwin" {
					stopped = "launchctl bootout gui/" + strconv.Itoa(os.Getuid()) + "/pitwall-resume-zz-test-limited"
				}
				if ran, _ := os.ReadFile(log); !strings.Contains(string(ran), stopped) {
					t.Errorf("the timer wasn't stopped; ran:\n%s", ran)
				}
			}
		})
	}
}

func TestStoppedOnLimitReadsTheTurnsLastAssistantEntry(t *testing.T) {
	dir := t.TempDir()
	for name, test := range map[string]struct {
		lines string
		want  bool
	}{
		"limit error": {`{"type":"user","message":{"content":"go on"}}
{"type":"assistant","isApiErrorMessage":true,"message":{"content":[{"type":"text","text":"You've hit your limit · resets 6:30am (Asia/Dubai)"}]}}
`, true},
		"rate_limit error field": {`{"type":"assistant","isApiErrorMessage":true,"error":"rate_limit","message":{"content":[{"type":"text","text":"API Error"}]}}
`, true},
		"other API error": {`{"type":"assistant","isApiErrorMessage":true,"message":{"content":[{"type":"text","text":"API Error: 500 Internal server error"}]}}
`, false},
		"limit talked about in an ordinary reply": {`{"type":"assistant","message":{"content":[{"type":"text","text":"Your usage limit resets at 6:30."}]}}
`, false},
		"error earlier, then a reply": {`{"type":"assistant","isApiErrorMessage":true,"message":{"content":[{"type":"text","text":"You've hit your limit · resets 6:30am"}]}}
{"type":"user","message":{"content":"go on"}}
{"type":"assistant","message":{"content":[{"type":"text","text":"Done."}]}}
`, false},
	} {
		path := filepath.Join(dir, strings.ReplaceAll(name, " ", "-")+".jsonl")
		os.WriteFile(path, []byte(test.lines), 0o644)
		if got := StoppedOnLimit(path); got != test.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

// Package widgets runs the scripts a session keeps in its folder's widgets/ and keeps their latest output.
package widgets

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	DefaultEvery   = 5 * time.Second
	MinEvery       = time.Second
	MinHiddenEvery = time.Minute
	DefaultTimeout = 10 * time.Second
	MaxTimeout     = time.Minute
	OutputCap      = 64 << 10
	// ChartPoints is how many of a chart's numbers are kept.
	ChartPoints = 120
)

var settingPattern = regexp.MustCompile(`^\s*#widget\s+(\S+)\s*(.*?)\s*$`)

// Settings are what a script's #widget lines ask for; with several of a key, the last counts.
type Settings struct {
	Title string
	Every time.Duration
	// HiddenEvery is how often it runs while hidden; 0 for the longer of a minute and Every.
	HiddenEvery time.Duration
	// Timeout is the longest run allowed; 0 for Every, at most 10 seconds.
	Timeout                             time.Duration
	DoneWhen, NotifyWhen, TellAgentWhen *regexp.Regexp
	Progress                            *regexp.Regexp
	// Charts are the numbers to chart, by series: "" for `chart`, the name for `chart:<name>`.
	Charts map[string]*regexp.Regexp
	Wide   bool
	Height int
	Step   string
	// Problems are the #widget lines that couldn't be read, to show in the widget's box.
	Problems []string
}

// Widget is a script in a session's widgets/ folder.
type Widget struct {
	Name, File string
	Settings
}

// List are the widgets in dir, by name.
func List(dir string) []Widget {
	files, _ := filepath.Glob(filepath.Join(dir, "*.sh"))
	slices.Sort(files)
	var found []Widget
	for _, file := range files {
		text, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		name := strings.TrimSuffix(filepath.Base(file), ".sh")
		found = append(found, Widget{Name: name, File: file, Settings: ParseSettings(string(text), name)})
	}
	return found
}

// ParseSettings reads the #widget lines of a script, wherever they are.
func ParseSettings(script, name string) Settings {
	s := Settings{Title: name, Every: DefaultEvery}
	duration := func(key, value string, least, most time.Duration) time.Duration {
		d, err := time.ParseDuration(value)
		if err != nil {
			s.Problems = append(s.Problems, key+": not a duration: "+value)
			return 0
		}
		return min(max(d, least), most)
	}
	pattern := func(key, value string) *regexp.Regexp {
		re, err := regexp.Compile(value)
		if err != nil {
			s.Problems = append(s.Problems, key+": "+err.Error())
		}
		return re
	}
	for _, line := range strings.Split(script, "\n") {
		match := settingPattern.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		key, value := match[1], match[2]
		if key == "chart" || strings.HasPrefix(key, "chart:") {
			name := strings.TrimPrefix(strings.TrimPrefix(key, "chart"), ":")
			if s.Charts == nil {
				s.Charts = map[string]*regexp.Regexp{}
			}
			s.Charts[name] = pattern(key, value)
			continue
		}
		switch key {
		case "title":
			s.Title = value
		case "every":
			if d := duration(key, value, MinEvery, 24*time.Hour); d > 0 {
				s.Every = d
			}
		case "hidden-every":
			s.HiddenEvery = duration(key, value, MinEvery, 24*time.Hour)
		case "timeout":
			s.Timeout = duration(key, value, time.Second, MaxTimeout)
		case "done-when":
			s.DoneWhen = pattern(key, value)
		case "notify-when":
			s.NotifyWhen = pattern(key, value)
		case "tell-agent-when":
			s.TellAgentWhen = pattern(key, value)
		case "progress":
			s.Progress = pattern(key, value)
		case "size":
			s.Wide = value == "wide"
		case "height":
			if n, err := strconv.Atoi(value); err == nil && n > 0 {
				s.Height = n
			} else {
				s.Problems = append(s.Problems, "height: not a number of lines: "+value)
			}
		case "step":
			s.Step = value
		default:
			s.Problems = append(s.Problems, "unknown setting: "+key)
		}
	}
	return s
}

// Interval is how often the widget runs, shown or hidden.
func (s Settings) Interval(shown bool) time.Duration {
	if shown {
		return s.Every
	}
	if s.HiddenEvery > 0 {
		return s.HiddenEvery
	}
	return max(MinHiddenEvery, s.Every)
}

// RunTimeout is how long a run may take before it is stopped.
func (s Settings) RunTimeout() time.Duration {
	if s.Timeout > 0 {
		return s.Timeout
	}
	return min(s.Every, DefaultTimeout)
}

// Run is one run of a widget's script.
type Run struct {
	Output    string
	ExitCode  int
	TimedOut  bool
	Truncated bool
	At        time.Time
}

// RunScript runs file in dir, its output and errors together, stopped after timeout and cut past OutputCap.
func RunScript(file, dir string, timeout time.Duration) Run {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	command := exec.CommandContext(ctx, "/bin/sh", file)
	if text, err := os.ReadFile(file); err == nil && strings.HasPrefix(string(text), "#!") {
		first, _, _ := strings.Cut(string(text), "\n")
		if fields := strings.Fields(strings.TrimPrefix(first, "#!")); len(fields) > 0 {
			command = exec.CommandContext(ctx, fields[0], append(fields[1:], file)...)
		}
	}
	command.Dir = dir
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The script's whole process group goes, so a child it started doesn't hold its output open.
	command.Cancel = func() error { return syscall.Kill(-command.Process.Pid, syscall.SIGKILL) }
	command.WaitDelay = time.Second
	output := &cappedBuffer{limit: OutputCap}
	command.Stdout, command.Stderr = output, output
	err := command.Run()
	run := Run{Output: output.String(), Truncated: output.cut, TimedOut: ctx.Err() == context.DeadlineExceeded}
	if exit, ok := err.(*exec.ExitError); ok {
		run.ExitCode = exit.ExitCode()
	} else if err != nil && !run.TimedOut {
		run.ExitCode, run.Output = -1, err.Error()
	}
	return run
}

type cappedBuffer struct {
	buffer bytes.Buffer
	limit  int
	cut    bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.limit - b.buffer.Len(); room < len(p) {
		b.cut = true
		b.buffer.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return b.buffer.Write(p)
}

func (b *cappedBuffer) String() string { return b.buffer.String() }

// Number is the number pattern takes from output, at its last match: its first group if it has one,
// else the whole match; "n/total" is n as a percentage of total.
func Number(pattern *regexp.Regexp, output string) (float64, bool) {
	matches := pattern.FindAllStringSubmatch(output, -1)
	if len(matches) == 0 {
		return 0, false
	}
	last := matches[len(matches)-1]
	text := last[0]
	if len(last) > 1 {
		text = last[1]
	}
	text = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(text), "%"))
	if done, total, ok := strings.Cut(text, "/"); ok {
		n, err1 := strconv.ParseFloat(strings.TrimSpace(done), 64)
		d, err2 := strconv.ParseFloat(strings.TrimSpace(total), 64)
		if err1 == nil && err2 == nil && d != 0 {
			return 100 * n / d, true
		}
	}
	if n, err := strconv.ParseFloat(text, 64); err == nil {
		return n, true
	}
	if found := numberPattern.FindString(text); found != "" {
		n, err := strconv.ParseFloat(found, 64)
		return n, err == nil
	}
	return 0, false
}

var numberPattern = regexp.MustCompile(`-?\d+(?:\.\d+)?`)

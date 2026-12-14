package widgets

import (
	"slices"
	"strings"
	"sync"
	"time"
)

// State is what the pane knows of a widget: its last run, and what that run's output matched.
type State struct {
	Last    *Run
	Running bool
	// Done is set once the output matched done-when; the widget runs no more.
	Done                 bool
	Progress             float64
	HasProgress          bool
	Charts               map[string][]float64
	started              time.Time
	wasShown             bool
	notifyWhenMatched    bool
	tellAgentWhenMatched bool
	file                 string
}

// Runner runs a session's widgets in the background, each at its interval.
type Runner struct {
	// Notify tells the user, as the pane does when a turn ends.
	Notify func(title, message string)
	// TellAgent sends the session a request.
	TellAgent func(request string)
	// RunScript runs a widget's script; RunScript by default.
	RunScript func(file, dir string, timeout time.Duration) Run

	mu     sync.Mutex
	states map[string]*State
}

// Tick starts each widget due: one shown that wasn't at the last tick, or whose interval has passed
// since its last run began. dir is where the scripts run.
func (r *Runner) Tick(found []Widget, shown map[string]bool, dir string, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.states == nil {
		r.states = map[string]*State{}
	}
	names := map[string]bool{}
	for _, w := range found {
		names[w.Name] = true
		state := r.states[w.Name]
		if state == nil || state.file != w.File {
			state = &State{file: w.File}
			r.states[w.Name] = state
		}
		cameIntoView := shown[w.Name] && !state.wasShown
		state.wasShown = shown[w.Name]
		if state.Running || state.Done {
			continue
		}
		if !state.started.IsZero() && !cameIntoView && now.Sub(state.started) < w.Interval(shown[w.Name]) {
			continue
		}
		state.Running, state.started = true, now
		go r.run(w, state, dir, now)
	}
	for name := range r.states {
		if !names[name] {
			delete(r.states, name)
		}
	}
}

func (r *Runner) run(w Widget, state *State, dir string, now time.Time) {
	runScript := r.RunScript
	if runScript == nil {
		runScript = RunScript
	}
	run := runScript(w.File, dir, w.RunTimeout())
	run.At = now
	r.mu.Lock()
	defer r.mu.Unlock()
	state.Running = false
	if r.states[w.Name] != state {
		return
	}
	state.Last = &run
	if w.Progress != nil {
		state.Progress, state.HasProgress = Number(w.Progress, run.Output)
	}
	for name, pattern := range w.Charts {
		if n, ok := Number(pattern, run.Output); ok {
			if state.Charts == nil {
				state.Charts = map[string][]float64{}
			}
			series := append(state.Charts[name], n)
			state.Charts[name] = series[max(len(series)-ChartPoints, 0):]
		}
	}
	if w.DoneWhen != nil && w.DoneWhen.MatchString(run.Output) {
		state.Done = true
		r.notify(w.Title, "done: "+matchingLine(w.DoneWhen, run.Output))
	}
	// notify-when and tell-agent-when fire as the output starts matching, not on every run that matches.
	if w.NotifyWhen != nil {
		matches := w.NotifyWhen.MatchString(run.Output)
		if matches && !state.notifyWhenMatched {
			r.notify(w.Title, matchingLine(w.NotifyWhen, run.Output))
		}
		state.notifyWhenMatched = matches
	}
	if w.TellAgentWhen != nil {
		matches := w.TellAgentWhen.MatchString(run.Output)
		if matches && !state.tellAgentWhenMatched && r.TellAgent != nil {
			r.TellAgent("@widget " + w.Name + ": its output matches `" + w.TellAgentWhen.String() + "`:\n" + lastLines(run.Output, 20))
		}
		state.tellAgentWhenMatched = matches
	}
}

func (r *Runner) notify(title, message string) {
	if r.Notify != nil {
		r.Notify(title, message)
	}
}

// States are a copy of every widget's state, by name.
func (r *Runner) States() map[string]State {
	r.mu.Lock()
	defer r.mu.Unlock()
	states := map[string]State{}
	for name, state := range r.states {
		copied := *state
		copied.Charts = map[string][]float64{}
		for name, series := range state.Charts {
			copied.Charts[name] = slices.Clone(series)
		}
		states[name] = copied
	}
	return states
}

func matchingLine(pattern interface{ MatchString(string) bool }, output string) string {
	for _, line := range strings.Split(output, "\n") {
		if pattern.MatchString(line) {
			return strings.TrimSpace(line)
		}
	}
	return lastLines(output, 1)
}

func lastLines(output string, n int) string {
	lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
	return strings.Join(lines[max(len(lines)-n, 0):], "\n")
}

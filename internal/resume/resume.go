// Package resume picks a session's work up again once the usage limit it stopped on resets: the
// gate records the wait in the session's folder and arms a one-shot timer, and whichever of the
// timer and the pane comes first queues one request that tells the agent to carry on.
package resume

import (
	"encoding/json"
	"io"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"pitwall/internal/ratelimits"
	"pitwall/internal/state"
	"pitwall/internal/status"
)

// FileName is the wait, in the session's folder, from the limit stop until the request is queued.
const FileName = "resume.json"

// Margin is how long after the window's reset the request is queued, so the reset has surely happened.
const Margin = 2 * time.Minute

// Request is what the session is sent once its limit has reset.
const Request = "Your usage limit has reset: carry on with the current step."

type Wait struct {
	// Window is the rate-limit window that ran out: 5h or 7d.
	Window   string    `json:"window"`
	ResetsAt time.Time `json:"resets_at"`
	// RequestBytesAtStop is how much the inbox and the delivered requests held at the stop; more later means the
	// user typed something, and the session is not resumed.
	RequestBytesAtStop int64 `json:"request_bytes_at_stop"`
	// Off is set by /resume-off: the wait still shows, but nothing is queued.
	Off bool `json:"off,omitempty"`
}

// FireAt is when the request is queued.
func (w Wait) FireAt() time.Time { return w.ResetsAt.Add(Margin) }

func File(statusFile string) string { return state.SessionFile(statusFile, FileName) }

func Read(statusFile string) (Wait, bool) {
	var wait Wait
	data, err := os.ReadFile(File(statusFile))
	if err != nil || json.Unmarshal(data, &wait) != nil || wait.ResetsAt.IsZero() {
		return Wait{}, false
	}
	return wait, true
}

func write(statusFile string, wait Wait) error {
	data, err := json.Marshal(wait)
	if err != nil {
		return err
	}
	file := File(statusFile)
	if err := os.WriteFile(file+".writing", data, 0o644); err != nil {
		return err
	}
	return os.Rename(file+".writing", file)
}

func requestBytes(statusFile string) int64 {
	var size int64
	for _, name := range []string{"inbox", "delivered"} {
		if info, err := os.Stat(state.SessionFile(statusFile, name)); err == nil {
			size += info.Size()
		}
	}
	return size
}

// ExhaustedWindow is the window that ran out and when it resets, from the rate limits last read: the full one
// that resets last, or, when stoppedOnLimit is set because the agent said it stopped on a limit, the fullest.
func ExhaustedWindow(statusFile string, stoppedOnLimit bool, now time.Time) (ratelimits.Window, bool) {
	reading, ok := ratelimits.ReadClaudeRateLimits(state.SessionFile(statusFile, ratelimits.FileName))
	if !ok {
		return ratelimits.Window{}, false
	}
	var full, fullest ratelimits.Window
	for _, window := range reading.Windows {
		if !window.ResetsAt.After(now) {
			continue
		}
		if window.UsedPercent >= 100 && window.ResetsAt.After(full.ResetsAt) {
			full = window
		}
		if fullest.Name == "" || window.UsedPercent > fullest.UsedPercent {
			fullest = window
		}
	}
	if full.Name != "" {
		return full, true
	}
	return fullest, stoppedOnLimit && fullest.Name != ""
}

// Arm records that the session stopped on window's limit and starts the timer that resumes it. A
// wait already recorded for a later reset is kept.
func Arm(statusFile string, window ratelimits.Window) error {
	if wait, ok := Read(statusFile); ok && !wait.ResetsAt.Before(window.ResetsAt) {
		return nil
	}
	wait := Wait{Window: window.Name, ResetsAt: window.ResetsAt, RequestBytesAtStop: requestBytes(statusFile)}
	if err := write(statusFile, wait); err != nil {
		return err
	}
	return armTimer(state.SessionIDOf(statusFile), wait.FireAt())
}

// TurnOff keeps the wait showing but queues nothing when the limit resets, and stops the timer.
func TurnOff(statusFile string) bool {
	wait, ok := Read(statusFile)
	if !ok {
		return false
	}
	wait.Off = true
	stopTimer(state.SessionIDOf(statusFile))
	return write(statusFile, wait) == nil
}

// Fire queues the request once the wait is over, unless the user typed something since the stop or no
// step is left in progress; either way it then removes the wait. It reports whether it queued it.
func Fire(statusFile string, now time.Time) bool {
	wait, ok := Read(statusFile)
	if !ok || now.Before(wait.FireAt()) {
		return false
	}
	// Whichever of the pane and the timer renames the wait first is the one to act on it.
	claimed := File(statusFile) + ".firing"
	if os.Rename(File(statusFile), claimed) != nil {
		return false
	}
	defer os.Remove(claimed)
	if wait.Off || requestBytes(statusFile) > wait.RequestBytesAtStop || !hasStepInProgress(statusFile) {
		return false
	}
	state.AppendRequest(state.SessionFile(statusFile, "inbox"), Request)
	return true
}

func hasStepInProgress(statusFile string) bool {
	text, err := os.ReadFile(statusFile)
	if err != nil {
		return false
	}
	for _, step := range status.Parse(string(text)).Steps {
		if step.IsCurrent() {
			return true
		}
	}
	return false
}

// limitMessage is how Claude Code words the error it ends a turn with once a usage limit is reached,
// such as "You've hit your limit · resets 6:30am" or "Claude AI usage limit reached|1765000000".
var limitMessage = regexp.MustCompile(`(?i)\blimit\b.*\b(reached|resets?)\b|hit your limit`)

// IsLimitMessage is whether text is Claude Code's message for a usage limit reached.
func IsLimitMessage(text string) bool { return limitMessage.MatchString(text) }

// StoppedOnLimit is whether the transcript's last assistant entry is the error Claude Code ends a turn
// with once a usage limit is reached.
func StoppedOnLimit(transcriptPath string) bool {
	file, err := os.Open(transcriptPath)
	if err != nil {
		return false
	}
	defer file.Close()
	const tail = 256 << 10
	if info, err := file.Stat(); err == nil && info.Size() > tail {
		file.Seek(info.Size()-tail, io.SeekStart)
	}
	data, _ := io.ReadAll(file)
	lines := strings.Split(string(data), "\n")
	for _, line := range slices.Backward(lines) {
		var entry struct {
			Type              string `json:"type"`
			IsAPIErrorMessage bool   `json:"isApiErrorMessage"`
			Error             string `json:"error"`
			Message           struct {
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal([]byte(line), &entry) != nil || entry.Type != "assistant" {
			continue
		}
		return entry.IsAPIErrorMessage && (entry.Error == "rate_limit" || limitMessage.Match(entry.Message.Content))
	}
	return false
}

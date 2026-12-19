// Package ratelimits reads how much of the agent's rate-limit windows is used, and words it for the pane.
package ratelimits

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"

	"pitwall/internal/state"
)

// Window is one of the account's rolling rate-limit windows.
type Window struct {
	// Name is what follows the @: 5h, 7d or 1mo.
	Name        string
	Length      time.Duration
	UsedPercent float64
	ResetsAt    time.Time
}

// Reading is the windows as last read, and when that was.
type Reading struct {
	Windows []Window
	ReadAt  time.Time
}

// FileName is where `pitwall statusline` keeps Claude Code's figures, in the session's folder.
const FileName = "ratelimits.json"

// StaleAfter is how old a reading gets before the pane dims it.
const StaleAfter = 10 * time.Minute

// Views are the ways the pane words a window, in the order /usage-view steps through them.
var Views = []string{"window", "percent", "delta", "clock"}

// Places are where the pane shows the windows, in the order /usage-place steps through them.
var Places = []string{"top", "footer", "both", "none"}

// A longer window than the 5-hour one shows only once its use runs this far ahead of its time.
const longWindowShownAtDelta = -10

type claudeFile struct {
	ReadAt     time.Time `json:"read_at"`
	RateLimits struct {
		FiveHour *claudeWindow `json:"five_hour"`
		SevenDay *claudeWindow `json:"seven_day"`
	} `json:"rate_limits"`
}

type claudeWindow struct {
	UsedPercentage float64 `json:"used_percentage"`
	ResetsAt       int64   `json:"resets_at"`
}

// SaveRateLimits keeps the rate limits in the JSON Claude Code pipes to its status line command, in
// ratelimits.json in the session's folder; a session with no folder, or JSON with no rate limits, is left be.
func SaveRateLimits(input []byte, now time.Time) error {
	var line struct {
		SessionID  string          `json:"session_id"`
		RateLimits json.RawMessage `json:"rate_limits"`
	}
	if err := json.Unmarshal(input, &line); err != nil {
		return err
	}
	dir := state.SessionDir(line.SessionID)
	if dir == "" || len(line.RateLimits) == 0 || string(line.RateLimits) == "null" {
		return nil
	}
	data, err := json.Marshal(map[string]any{"read_at": now.UTC().Format(time.RFC3339), "rate_limits": line.RateLimits})
	if err != nil {
		return err
	}
	// The pane may read it at any moment, so it never sees half a file.
	temporary := filepath.Join(dir, fmt.Sprintf(".%s.%d", FileName, os.Getpid()))
	if err := os.WriteFile(temporary, data, 0o644); err != nil {
		return err
	}
	return os.Rename(temporary, filepath.Join(dir, FileName))
}

// ReadClaudeRateLimits is the reading `pitwall statusline` kept at path; false when there is none.
func ReadClaudeRateLimits(path string) (Reading, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Reading{}, false
	}
	var file claudeFile
	if json.Unmarshal(data, &file) != nil {
		return Reading{}, false
	}
	reading := Reading{ReadAt: file.ReadAt}
	for _, window := range []struct {
		name   string
		length time.Duration
		read   *claudeWindow
	}{{"5h", 5 * time.Hour, file.RateLimits.FiveHour}, {"7d", 7 * 24 * time.Hour, file.RateLimits.SevenDay}} {
		if window.read != nil && window.read.ResetsAt > 0 {
			reading.Windows = append(reading.Windows, Window{window.name, window.length, window.read.UsedPercentage, time.Unix(window.read.ResetsAt, 0)})
		}
	}
	return reading, len(reading.Windows) > 0
}

// elapsed is how much of the window's time has gone by.
func (w Window) elapsed(now time.Time) time.Duration {
	return min(max(w.Length-w.ResetsAt.Sub(now), 0), w.Length)
}

func (w Window) elapsedPercent(now time.Time) float64 {
	return float64(w.elapsed(now)) / float64(w.Length) * 100
}

// Delta is the share of the window's time passed less the share used, in points: below zero when
// it is used faster than its time goes by.
func (w Window) Delta(now time.Time) int {
	return int(math.Round(w.elapsedPercent(now) - w.UsedPercent))
}

// Text words the window the way view says: 42%/2h10m@5h, 42/50@5h, +8@5h or 42%/2:10@5h.
func (w Window) Text(view string, now time.Time) string {
	used := int(math.Round(w.UsedPercent))
	switch view {
	case "percent":
		return fmt.Sprintf("%d/%d@%s", used, int(math.Round(w.elapsedPercent(now))), w.Name)
	case "delta":
		if delta := w.Delta(now); delta != 0 {
			return fmt.Sprintf("%+d@%s", delta, w.Name)
		}
		return "0@" + w.Name
	case "clock":
		return fmt.Sprintf("%d%%/%s@%s", used, clockDuration(w.elapsed(now)), w.Name)
	}
	return fmt.Sprintf("%d%%/%s@%s", used, compactDuration(w.elapsed(now)), w.Name)
}

// WindowsToShow are the windows the pane shows: the 5-hour one always, a longer one only once its use runs
// ahead of its time by longWindowShownAtDelta. With no 5-hour window, as on Claude's Ultra plan, the 7-day
// one shows always instead.
func WindowsToShow(windows []Window, now time.Time) []Window {
	alwaysShown := "7d"
	for _, window := range windows {
		if window.Name == "5h" {
			alwaysShown = "5h"
		}
	}
	var shown []Window
	for _, window := range windows {
		if window.Name == alwaysShown || window.Delta(now) <= longWindowShownAtDelta {
			shown = append(shown, window)
		}
	}
	return shown
}

// compactDuration is 45m, 2h10m or 3d4h.
func compactDuration(d time.Duration) string {
	minutes := int(d.Minutes())
	days, hours, minutes := minutes/(24*60), minutes/60%24, minutes%60
	switch {
	case days > 0 && hours > 0:
		return fmt.Sprintf("%dd%dh", days, hours)
	case days > 0:
		return fmt.Sprintf("%dd", days)
	case hours > 0 && minutes > 0:
		return fmt.Sprintf("%dh%dm", hours, minutes)
	case hours > 0:
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dm", minutes)
}

// clockDuration is 2:10 for hours and minutes, or 3:04 for days and hours once a day has gone.
func clockDuration(d time.Duration) string {
	minutes := int(d.Minutes())
	if minutes >= 24*60 {
		return fmt.Sprintf("%d:%02d", minutes/(24*60), minutes/60%24)
	}
	return fmt.Sprintf("%d:%02d", minutes/60, minutes%60)
}

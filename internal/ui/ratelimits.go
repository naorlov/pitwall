package ui

import (
	"os"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/ratelimits"
	"pitwall/internal/state"
)

const kimiRateLimitsInterval = 5 * time.Minute

// rateLimits is the reading to show for the session followed: a Kimi session's, or a pi's on Kimi
// Code's kimi-coding provider, as last fetched, starting a fetch when the last began
// kimiRateLimitsInterval ago; a Claude session's as `pitwall statusline` kept it; none for a pi on
// another provider.
func (m *Model) rateLimits() (ratelimits.Reading, bool) {
	_, isKimi := m.agent.(*agents.KimiProcess)
	fetch := m.FetchKimiRateLimits
	if pi, isPi := m.agent.(*agents.PiProcess); isPi {
		if pi.Record.Provider != "kimi-coding" {
			return ratelimits.Reading{}, false
		}
		isKimi, fetch = true, m.FetchPiKimiRateLimits
	}
	if isKimi {
		if fetch != nil && m.now().Sub(m.kimiFetchStartedAt) >= kimiRateLimitsInterval {
			m.kimiFetchStartedAt = m.now()
			go func() {
				if reading, ok := fetch(); ok {
					m.kimiRateLimits.Store(&reading)
				} else {
					m.kimiRateLimits.Store(nil)
				}
			}()
		}
		if reading := m.kimiRateLimits.Load(); reading != nil {
			return *reading, true
		}
		return ratelimits.Reading{}, false
	}
	path := state.SessionFile(m.path, ratelimits.FileName)
	info, err := os.Stat(path)
	if err != nil {
		return ratelimits.Reading{}, false
	}
	if !info.ModTime().Equal(m.claudeRateLimitsMtime) {
		m.claudeRateLimits, _ = ratelimits.ReadClaudeRateLimits(path)
		m.claudeRateLimitsMtime = info.ModTime()
	}
	return m.claudeRateLimits, len(m.claudeRateLimits.Windows) > 0
}

// rateLimitSegments are the windows to show, worded as the setting says: dimmed, but one used
// faster than its time passes in the warning colour, unless the reading is stale.
func (m *Model) rateLimitSegments() []Segment {
	reading, ok := m.rateLimits()
	if !ok {
		return nil
	}
	now := m.now()
	stale := now.Sub(reading.ReadAt) > ratelimits.StaleAfter
	var segments []Segment
	for _, window := range ratelimits.WindowsToShow(reading.Windows, now) {
		attr := Dim
		if window.Delta(now) < 0 && !stale {
			attr = Pair(WaitingColor)
		}
		if len(segments) > 0 {
			segments = append(segments, Segment{"  ", 0})
		}
		segments = append(segments, Segment{window.Text(m.usageView, now), attr})
	}
	return segments
}

// drawRateLimits draws segments at the right end of row y, after the used columns: all of them, or
// the first alone when they don't all fit, or none. It returns the column they start at, width-1 for none.
func drawRateLimits(screen *Screen, y, usedColumns, width int, segments []Segment) int {
	for _, shown := range [][]Segment{segments, segments[:min(len(segments), 1)]} {
		total := 0
		for _, segment := range shown {
			total += DisplayWidth(segment.Text)
		}
		if total == 0 || usedColumns+2+total > width-1 {
			continue
		}
		x := width - 1 - total
		start := x
		for _, segment := range shown {
			screen.AddStr(y, x, segment.Text, segment.Attr)
			x += DisplayWidth(segment.Text)
		}
		return start
	}
	return width - 1
}

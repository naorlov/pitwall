package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"pitwall/internal/agents"
	"pitwall/internal/ratelimits"
)

// writeRateLimits keeps rate limits for the session as `pitwall statusline` does, read at readAt.
func (p *testPane) writeRateLimits(readAt time.Time, fiveHourUsed float64, fiveHourResets time.Time, sevenDayUsed float64, sevenDayResets time.Time) {
	p.Write(p.SessionFile(ratelimits.FileName), fmt.Sprintf(`{"read_at":%q,"rate_limits":{"five_hour":{"used_percentage":%v,"resets_at":%d},"seven_day":{"used_percentage":%v,"resets_at":%d}}}`,
		readAt.UTC().Format(time.RFC3339), fiveHourUsed, fiveHourResets.Unix(), sevenDayUsed, sevenDayResets.Unix()))
}

func TestTheRateLimitsShowAtTheEndOfTheTabsLine(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	now := time.Now()
	// 2h10m of the 5 hours gone, 42% used; the week half gone and 20% used, far under pace.
	p.writeRateLimits(now, 42, now.Add(2*time.Hour+50*time.Minute), 20, now.Add(84*time.Hour))
	p.Open()
	p.Resize(100, testHeight)
	top := p.WaitFor(contains("42%/2h10m@5h"))
	if row := strings.Split(top, "\n")[0]; !strings.HasSuffix(strings.TrimRight(row, " "), "42%/2h10m@5h") || strings.Contains(row, "@7d") {
		t.Fatalf("tabs line %q", row)
	}
	if attr := p.AttrOf(0, "42%"); attr != Dim {
		t.Errorf("under pace drawn %v", attr)
	}

	// The week 10 points ahead of its time shows too, in the warning colour.
	p.writeRateLimits(now, 42, now.Add(2*time.Hour+50*time.Minute), 60, now.Add(84*time.Hour))
	p.WaitFor(contains("42%/2h10m@5h  60%/3d12h@7d"))
	if attr := p.AttrOf(0, "60%"); attr != Pair(WaitingColor) {
		t.Errorf("ahead of pace drawn %v", attr)
	}

	// A reading more than 10 minutes old is dimmed whole.
	p.Advance(11 * time.Minute)
	p.Rows()
	if attr := p.AttrOf(0, "60%"); attr != Dim {
		t.Errorf("stale drawn %v", attr)
	}
}

func TestUsageViewAndPlaceStepThroughTheirChoicesAndAreSaved(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	now := time.Now()
	p.writeRateLimits(now, 50, now.Add(150*time.Minute), 0, now.Add(7*24*time.Hour))
	p.Open()
	// Wide enough for the footer's keys and the rate limits beside them.
	p.Resize(140, testHeight)
	p.WaitFor(contains("50%/2h30m@5h"))
	p.Type("/usage-view")
	p.Press("Enter")
	p.WaitFor(contains("50/50@5h"))
	p.Type("/usage-view")
	p.Press("Enter")
	p.WaitFor(contains("0@5h"))
	p.Type("/usage-place")
	p.Press("Enter")
	rows := strings.Split(p.WaitFor(contains("0@5h")), "\n")
	if strings.Contains(rows[0], "@5h") || !strings.Contains(rows[len(rows)-1], "0@5h") {
		t.Fatalf("footer only:\n%s", strings.Join(rows, "\n"))
	}
	if saved := readSettings(p.model.settingsFile); saved.UsageView != "delta" || saved.UsagePlace != "footer" {
		t.Fatalf("saved %+v", saved)
	}
	p.Type("/usage-place")
	p.Press("Enter")
	p.Type("/usage-place")
	p.Press("Enter")
	if text := p.Text(); strings.Contains(text, "@5h") {
		t.Fatalf("none still shows them:\n%s", text)
	}
}

func TestAKimiSessionsRateLimitsAreFetchedEveryFiveMinutes(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.model.agent = agents.KimiProcessOf(p.session, 0)
	fetches := make(chan struct{}, 10)
	now := time.Now()
	p.model.FetchKimiRateLimits = func() (ratelimits.Reading, bool) {
		fetches <- struct{}{}
		return ratelimits.Reading{ReadAt: now, Windows: []ratelimits.Window{{Name: "5h", Length: 5 * time.Hour, UsedPercent: 42, ResetsAt: now.Add(2*time.Hour + 50*time.Minute)}}}, true
	}
	p.WaitFor(contains("42%/2h10m@5h"))
	p.Advance(time.Minute)
	p.Rows()
	if len(fetches) != 1 {
		t.Fatalf("fetched again within 5 minutes")
	}
	p.Advance(4 * time.Minute)
	p.WaitFor(func(string) bool { return len(fetches) == 2 })
}

func TestAPiShowsKimisRateLimitsOnlyOnKimiCodesProvider(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	pi := agents.PiProcessOf(p.session, 0)
	pi.Record.Provider = "anthropic"
	p.model.agent = pi
	now := time.Now()
	p.model.FetchKimiRateLimits = func() (ratelimits.Reading, bool) { t.Error("fetched with Kimi Code's sign-in"); return ratelimits.Reading{}, false }
	p.model.FetchPiKimiRateLimits = func() (ratelimits.Reading, bool) {
		return ratelimits.Reading{ReadAt: now, Windows: []ratelimits.Window{{Name: "5h", Length: 5 * time.Hour, UsedPercent: 42, ResetsAt: now.Add(2*time.Hour + 50*time.Minute)}}}, true
	}
	if _, shown := p.model.rateLimits(); shown {
		t.Fatal("a pi on another provider shows Kimi's rate limits")
	}
	pi.Record.Provider = "kimi-coding"
	p.WaitFor(contains("42%/2h10m@5h"))
}

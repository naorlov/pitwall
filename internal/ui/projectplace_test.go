package ui

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"pitwall/internal/state"
)

// writeProjectNamedFrom writes the session's project.json as naming the project after namedFrom.
func (p *testPane) writeProjectNamedFrom(namedFrom string) {
	p.t.Helper()
	if err := state.WriteProjectRecord(state.ProjectDirOf(p.StatusFile()), state.ProjectRecord{NamedFrom: namedFrom}); err != nil {
		p.t.Fatal(err)
	}
}

func TestTheProjectAndStatusAgeEndTheTabsLineBeforeTheRateLimits(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.writeProjectNamedFrom("https://user@github.com/team/app.git")
	p.Open()
	p.Resize(100, testHeight)
	top := strings.Split(p.WaitFor(contains("github:team/app")), "\n")[0]
	if !regexp.MustCompile(`github:team/app  \ds ago$`).MatchString(strings.TrimRight(top, " ")) {
		t.Fatalf("tabs line %q", top)
	}
	if attr := p.AttrOf(0, "github:team/app"); attr != Dim {
		t.Errorf("drawn %v", attr)
	}

	now := time.Now()
	p.writeRateLimits(now, 42, now.Add(2*time.Hour+50*time.Minute), 20, now.Add(84*time.Hour))
	top = strings.Split(p.WaitFor(contains("42%/2h10m@5h")), "\n")[0]
	if !regexp.MustCompile(`github:team/app  \ds ago  42%/2h10m@5h$`).MatchString(strings.TrimRight(top, " ")) {
		t.Fatalf("with the rate limits %q", top)
	}

	// The age gives way first.
	p.Resize(78, testHeight)
	top = p.Rows()[0]
	if strings.Contains(top, " ago") || !strings.Contains(top, "team/app") || !strings.Contains(top, "42%/2h10m@5h") {
		t.Fatalf("tabs line without room for the age %q", top)
	}

	// Too narrow for both: the project goes, the tabs and the rate limits stay.
	p.Resize(65, testHeight)
	top = p.Rows()[0]
	if strings.Contains(top, "team/app") || !strings.Contains(top, "42%/2h10m@5h") || !strings.Contains(top, "Status") {
		t.Fatalf("narrow tabs line %q", top)
	}
}

func TestTheProjectShowsItsOriginOrStartDirectoryElseItsFolderName(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Open()
	p.Resize(100, testHeight)
	folder := filepath.Base(state.ProjectDirOf(p.StatusFile()))
	p.WaitFor(contains(folder))
	p.writeProjectNamedFrom("~/Work")
	p.WaitFor(contains("~/Work"))
	p.writeProjectNamedFrom("git@github.com:team/app.git")
	p.WaitFor(contains("github:team/app"))
}

func TestProjectPlaceStepsThroughItsPlacesAndIsSaved(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Write(p.SessionFile(".plan"), "# The plan\n\n## Context\n\nWhy.\n")
	p.writeProjectNamedFrom("~/Work")
	p.Open()
	p.Resize(140, testHeight)
	p.Type("/status")
	p.Press("Enter")
	p.WaitFor(contains("Step 0", "~/Work"))
	step := func(want string) []string {
		t.Helper()
		p.Type("/project-place")
		p.Press("Enter")
		if saved := readSettings(p.model.settingsFile); saved.ProjectPlace != want {
			t.Fatalf("saved %q, want %q", saved.ProjectPlace, want)
		}
		return p.Rows()
	}

	// No Claude tab is shown to draw a frame on.
	if rows := step("agent-frame"); strings.Contains(strings.Join(rows, "\n"), "~/Work") {
		t.Fatalf("frame shows it outside the Claude tab:\n%s", strings.Join(rows, "\n"))
	}
	rows := step("footer")
	if footer := rows[len(rows)-1]; !strings.HasSuffix(strings.TrimRight(footer, " "), "~/Work") || strings.Contains(rows[0], "~/Work") {
		t.Fatalf("footer only:\n%s", strings.Join(rows, "\n"))
	}
	if rows := step("top-plan-artifacts-later"); strings.Contains(strings.Join(rows, "\n"), "~/Work") {
		t.Fatalf("top-plan-artifacts-later shows it beside the status:\n%s", strings.Join(rows, "\n"))
	}
	p.Type("/plan")
	p.Press("Enter")
	if top := strings.Split(p.WaitFor(contains("Context")), "\n")[0]; !strings.HasSuffix(strings.TrimRight(top, " "), "~/Work") {
		t.Fatalf("plan's tabs line %q", top)
	}
	if rows := step("none"); strings.Contains(strings.Join(rows, "\n"), "~/Work") {
		t.Fatalf("none still shows it:\n%s", strings.Join(rows, "\n"))
	}
	step("top")
}

func TestTheProjectShowsOnTheClaudeTabsFrameAfterItsDirectory(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.writeProjectNamedFrom("git@github.com:team/app.git")
	p.OpenWithClaude(`stty raw -echo; printf ready; cat > /dev/null`)
	p.model.projectPlace = "agent-frame"
	p.Press("C-S-t")
	text := p.WaitFor(contains("ready"))
	frame := ""
	for _, row := range strings.Split(text, "\n") {
		if strings.HasPrefix(row, "╭") && frame == "" {
			frame = row
		}
	}
	if !strings.Contains(frame, "github:team/app ─") {
		t.Fatalf("frame %q in:\n%s", frame, text)
	}
	if top := strings.Split(text, "\n")[0]; strings.Contains(top, "team/app") {
		t.Fatalf("on the tabs line too: %q", top)
	}
}

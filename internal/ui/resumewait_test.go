package ui

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"pitwall/internal/resume"
	"pitwall/internal/state"
)

func (p *testPane) writeResumeWait(resetsAt time.Time) {
	p.Write(state.SessionFile(p.StatusFile(), resume.FileName), fmt.Sprintf(`{"window":"5h","resets_at":%q,"request_bytes_at_stop":0}`, resetsAt.Format(time.RFC3339Nano)))
}

func TestASessionWaitingOnItsUsageLimitSaysWhenItResumesAndThenResumes(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.FakeCommand("systemctl", "exit 0")
	p.WriteSteps(1, "")
	resets := time.Now().Add(time.Hour)
	p.writeResumeWait(resets)
	p.Open()
	p.Resize(52, testHeight)
	at := resets.Add(resume.Margin).Local().Format("15:04")
	text := p.WaitFor(contains("Usage limit · resumes " + at + " (in 1h0"))
	if !strings.Contains(text, "waiting for the 5-hour limit to reset") {
		t.Errorf("the current step doesn't say it waits on the limit:\n%s", text)
	}
	inbox := state.SessionFile(p.StatusFile(), "inbox")
	if state.Exists(inbox) {
		t.Fatal("a request was queued before the limit reset")
	}

	p.Advance(time.Hour + resume.Margin)
	p.WaitFor(func(text string) bool { return !strings.Contains(text, "Usage limit") })
	if queued, _ := os.ReadFile(inbox); string(queued) != resume.Request+"\n" {
		t.Errorf("the inbox holds %q", queued)
	}
}

func TestResumeOffKeepsTheSessionWaitingOnItsLimit(t *testing.T) {
	p := newTestPaneInItsOwnHome(t)
	p.FakeCommand("systemctl", "exit 0")
	p.WriteSteps(1, "")
	resets := time.Now().Add(time.Hour)
	p.writeResumeWait(resets)
	p.Open()
	p.Resize(52, testHeight)
	p.WaitFor(contains("Usage limit · resumes"))
	p.Type("/resume-off")
	p.Press("Enter")
	p.WaitFor(contains("Usage limit · resets " + resets.Add(resume.Margin).Local().Format("15:04") + " · won't resume"))

	p.Advance(time.Hour + resume.Margin)
	p.Rows()
	if queued, _ := os.ReadFile(state.SessionFile(p.StatusFile(), "inbox")); len(queued) > 0 {
		t.Errorf("the inbox holds %q", queued)
	}
}

package ui

import (
	"os/exec"
	"path/filepath"
	"testing"

	"pitwall/internal/childterm"
)

func TestSlashRenameAndNewTypePisOwnCommandsAndSlashCdStartsPiAgainInTheNewDirectory(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	typed := filepath.Join(p.scratchDir, "typed")
	p.OpenWithAgent("pi", p.session, typingRecorder(typed))
	p.Type("/rename fix the build")
	p.Press("Enter")
	p.Type("/new")
	p.Press("Enter")
	waitForFile(t, typed, "/name fix the build\r/new\r")

	type start struct{ agent, dir, resume string }
	started := make(chan start, 1)
	p.model.StartAgent = func(agent, dir, resumeSessionID string) (*childterm.Child, string, error) {
		started <- start{agent, dir, resumeSessionID}
		child, err := childterm.Start(exec.Command("sleep", "30"), 80, 24)
		if err == nil {
			t.Cleanup(child.End)
		}
		return child, resumeSessionID, err
	}
	dir := t.TempDir()
	p.Type("/cd " + dir)
	p.Press("Enter")
	if got := <-started; got != (start{"pi", dir, p.session}) {
		t.Errorf("/cd started %+v", got)
	}
	p.Type("/cd " + filepath.Join(dir, "missing"))
	p.Press("Enter")
	p.WaitFor(contains("/cd: no directory"))
}

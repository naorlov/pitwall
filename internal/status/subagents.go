package status

import (
	"fmt"
	"os"
	"path/filepath"

	"pitwall/internal/state"
)

// SubagentFile is the file the subagent called name owns, in the session's folder:
// agents/<name>.md, in the status file's format.
func SubagentFile(statusFile, name string) string {
	return filepath.Join(state.SessionFile(statusFile, "agents"), name+".md")
}

// ReadSubagentFiles fills each step handed over to a subagent, at any level, from the subagent's file,
// when it has one with steps: they become the step's substeps, and the step's state follows them.
func (s *Status) ReadSubagentFiles(statusFile string) {
	readSubagentFiles(s.Steps, statusFile)
}

func readSubagentFiles(steps []Step, statusFile string) {
	for i := range steps {
		step := &steps[i]
		if !step.IsHandedOver() {
			readSubagentFiles(step.Substeps, statusFile)
			continue
		}
		path := SubagentFile(statusFile, step.Subagent)
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		text, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		step.SubagentFileMtime = info.ModTime()
		if subagentSteps := Parse(string(text)).Steps; len(subagentSteps) > 0 {
			step.Substeps, step.State = subagentSteps, stateFromSubsteps(subagentSteps)
		}
	}
}

// stateFromSubsteps is the state of a step whose substeps are steps: in progress while one is, paused
// while one is, done once all are, planned otherwise.
func stateFromSubsteps(steps []Step) string {
	allDone := true
	for _, state := range []string{">", "~"} {
		for _, step := range steps {
			if step.State == state {
				return state
			}
		}
	}
	for _, step := range steps {
		allDone = allDone && step.State == "x"
	}
	if allDone {
		return "x"
	}
	return " "
}

// SubagentStopReasons are why a subagent may not stop with its file reading so: each way its steps
// contradict themselves, and each step it left in progress, which it should tick if done or pause
// with a substep saying why it stopped.
func (s Status) SubagentStopReasons() []string {
	reasons := s.Contradictions()
	for _, step := range s.Steps {
		if step.State == ">" {
			reasons = append(reasons, fmt.Sprintf("`%s` is still [>]: tick it [x] if it is done, or mark it [~] with a substep saying why you stopped", step.Text))
		}
	}
	return reasons
}

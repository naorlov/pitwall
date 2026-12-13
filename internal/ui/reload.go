package ui

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"pitwall/internal/changes"
	"pitwall/internal/plans"
	"pitwall/internal/selfupdate"

	tea "charm.land/bubbletea/v2"
)

// reloadState is what the pane shows, kept across /update and SIGUSR1, which restart it on new code.
type reloadState struct {
	Tab                string            `json:"tab"`
	Scroll             int               `json:"scroll"`
	SelectingIn        map[string]bool   `json:"selecting_in"`
	SelectedKey        string            `json:"selected_key"`
	CentredScrolling   bool              `json:"centred_scrolling"`
	NotifyLevel        string            `json:"notify_level"`
	ReviewInStatus     bool              `json:"review_in_status"`
	OpenedFolds        []string          `json:"opened_folds"`
	PlanWasUnderReview bool              `json:"plan_was_under_review"`
	Selected           int               `json:"selected"`
	FoldedSections     []string          `json:"folded_sections"`
	ChosenPlan         string            `json:"chosen_plan"`
	FoldedInFileList   []changes.FileKey `json:"folded_in_file_list"`
	SplitView          map[string]bool   `json:"split_view"`
	// PlanWasUnderReview alone comes from an older pane, which knew only the older single-plan file `<session id>.plan`.
	PlansWereUnderReview  []string `json:"plans_were_under_review"`
	PanesNotRestartedNote string   `json:"panes_not_restarted_note"`
	FoldedSteps           []string `json:"folded_steps"`
	OpenedSteps           []string `json:"opened_steps"`
}

const reloadStateVariable = "PITWALL_RELOAD_STATE"

// reload quits, for the binary to start again in its place, with what the pane shows in the environment.
func (m *Model) reload() {
	saved := reloadState{m.tab, m.scroll, m.selectingIn, m.selectedKey, m.centredScrolling, m.notifyLevel, m.reviewInStatus, nil, len(m.plansWereUnderReview) > 0, m.selected, nil, m.chosenPlan, slices.Collect(maps.Keys(m.foldedInFileList)), m.splitView, m.plansWereUnderReview, m.panesNotRestartedNote, nil, nil}
	for fold, folded := range m.stepFoldOverrides {
		if folded {
			saved.FoldedSteps = append(saved.FoldedSteps, fold)
		} else {
			saved.OpenedSteps = append(saved.OpenedSteps, fold)
		}
	}
	for fold := range m.openedFolds {
		saved.OpenedFolds = append(saved.OpenedFolds, fold)
	}
	for heading := range m.foldedSections {
		saved.FoldedSections = append(saved.FoldedSections, heading)
	}
	data, _ := json.Marshal(saved)
	m.reloadStateJSON = string(data)
	m.quitting = true
}

func (m *Model) restore() {
	text := os.Getenv(reloadStateVariable)
	os.Unsetenv(reloadStateVariable)
	var saved reloadState
	if text == "" || json.Unmarshal([]byte(text), &saved) != nil {
		return
	}
	m.tab, m.scroll, m.selectedKey, m.centredScrolling = saved.Tab, saved.Scroll, saved.SelectedKey, saved.CentredScrolling
	m.notifyLevel, m.reviewInStatus, m.plansWereUnderReview = saved.NotifyLevel, saved.ReviewInStatus, saved.PlansWereUnderReview
	if saved.PlanWasUnderReview && saved.PlansWereUnderReview == nil {
		m.plansWereUnderReview = plans.PlansUnderReview(m.path)
	}
	for tab, selecting := range saved.SelectingIn {
		m.selectingIn[tab] = selecting
	}
	for _, fold := range saved.OpenedFolds {
		m.openedFolds[fold] = true
	}
	for _, heading := range saved.FoldedSections {
		m.foldedSections[heading] = true
	}
	for _, fold := range saved.FoldedSteps {
		m.stepFoldOverrides[fold] = true
	}
	for _, fold := range saved.OpenedSteps {
		m.stepFoldOverrides[fold] = false
	}
	maps.Copy(m.splitView, saved.SplitView)
	for _, folder := range saved.FoldedInFileList {
		m.foldedInFileList[folder] = true
	}
	m.selected, m.chosenPlan, m.panesNotRestartedNote = saved.Selected, saved.ChosenPlan, saved.PanesNotRestartedNote
	if indexOf(Tabs, m.tab) < 0 {
		m.tab = "Status"
	}
	m.scrollToSelection = true
}

// RestartIfReloadRequested starts the binary again in this process, as /update or SIGUSR1 asked, once the program has given back the terminal.
func (m *Model) RestartIfReloadRequested() error {
	if m.reloadStateJSON == "" {
		return nil
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	os.Setenv(reloadStateVariable, m.reloadStateJSON)
	if m.claude != nil {
		// The restarted pane goes on with the same agent, which stays its child across the exec.
		fd, pid := m.claude.Handover()
		os.Setenv(HandedOverAgentVariable, fmt.Sprintf("%d %d %s %s", fd, pid, m.path, strings.ToLower(m.agent.AgentName())))
	}
	return syscall.Exec(executable, os.Args, os.Environ())
}

// HandedOverAgentVariable hands the pane restarted on new code the agent the pane started: its
// terminal's file descriptor, its pid, the status file followed and the agent, claude or kimi,
// separated by spaces. It keeps the name it had when only Claude could be started, for the panes
// already open to hand theirs over.
const HandedOverAgentVariable = "PITWALL_HANDED_OVER_CLAUDE"

// RebuildMsg asks the pane to build its code again and restart on it, as SIGUSR1 does.
type RebuildMsg struct{}

// builtMsg is how building the pane's code again went: the build's last lines when it failed.
type builtMsg struct{ errorLines []string }

// CloneDir is the clone the running binary was built in, from its build/ directory; "" for a binary
// built elsewhere.
func CloneDir() string {
	executable, err := os.Executable()
	if err == nil {
		executable, err = filepath.EvalSymlinks(executable)
	}
	if clone := filepath.Dir(filepath.Dir(executable)); err == nil && fileExists(filepath.Join(clone, "go.mod")) {
		return clone
	}
	return ""
}

// rebuild builds the binary again in the clone it was built in, so code that fails to build
// leaves this one running. A binary from no clone is started again as it is.
func rebuild() tea.Msg {
	clone := CloneDir()
	if clone == "" {
		return builtMsg{}
	}
	output, err := selfupdate.Build(clone)
	if err == nil {
		return builtMsg{}
	}
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	if len(output) == 0 {
		lines = []string{err.Error()}
	}
	return builtMsg{lines[max(0, len(lines)-3):]}
}

package ui

import (
	"encoding/json"
	"os"

	"pitwall/internal/ratelimits"
	"pitwall/internal/state"
	"pitwall/internal/statesync"
)

// settings are the choices every pane shares, kept across restarts.
type settings struct {
	SplitView map[string]bool `json:"split_view"`
	// UpdateCheck false stops panes looking for new commits of pitwall.
	UpdateCheck *bool `json:"update_check,omitempty"`
	// How the rate-limit windows are worded and where they show: one of ratelimits.Views and of
	// ratelimits.Places, the first of each when unset.
	UsageView  string `json:"usage_view,omitempty"`
	UsagePlace string `json:"usage_place,omitempty"`
	// Where the session's project shows: one of projectPlaces, the first when unset.
	ProjectPlace string `json:"project_place,omitempty"`
}

// projectPlaces are where the pane shows the session's project, in the order /project-place steps
// through them: the tabs' line, the Claude tab's frame, the footer, the tabs' line only in Plan,
// Artifacts and Later, or nowhere.
var projectPlaces = []string{"top", "agent-frame", "footer", "top-plan-artifacts-later", "none"}

// defaultSettingsPath is settings.json, shared with the other machines the state dir syncs with,
// unless this machine keeps its settings to itself.
func defaultSettingsPath() string { return statesync.SettingsFile(state.Dir()) }

func readSettings(path string) settings {
	var saved settings
	if data, err := os.ReadFile(path); err == nil {
		json.Unmarshal(data, &saved)
	}
	if saved.SplitView == nil {
		saved.SplitView = map[string]bool{}
	}
	if indexOf(ratelimits.Views, saved.UsageView) < 0 {
		saved.UsageView = ratelimits.Views[0]
	}
	if indexOf(ratelimits.Places, saved.UsagePlace) < 0 {
		saved.UsagePlace = ratelimits.Places[0]
	}
	if indexOf(projectPlaces, saved.ProjectPlace) < 0 {
		saved.ProjectPlace = projectPlaces[0]
	}
	return saved
}

func (m *Model) splitViewIn(tab string) *bool {
	if beside, ok := m.splitView[tab]; ok {
		return &beside
	}
	return nil
}

// setSplitView shows or hides the list beside tab's text, and saves that for tab alone, keeping what
// another pane may have saved since for the other tabs.
func (m *Model) setSplitView(tab string, beside bool) {
	m.splitView[tab] = beside
	m.saveSetting(func(saved *settings) { saved.SplitView[tab] = beside })
}

// saveSetting saves the one change, keeping what another pane may have saved since for the rest.
func (m *Model) saveSetting(change func(*settings)) {
	saved := readSettings(m.settingsFile)
	change(&saved)
	if data, err := json.Marshal(saved); err == nil {
		os.WriteFile(m.settingsFile, data, 0o644)
	}
}

// stepUsageView words the rate limits the next way, and saves that.
func (m *Model) stepUsageView() {
	m.usageView = nextOf(ratelimits.Views, m.usageView)
	m.saveSetting(func(saved *settings) { saved.UsageView = m.usageView })
}

// stepUsagePlace shows the rate limits in the next place, and saves that.
func (m *Model) stepUsagePlace() {
	m.usagePlace = nextOf(ratelimits.Places, m.usagePlace)
	m.saveSetting(func(saved *settings) { saved.UsagePlace = m.usagePlace })
}

// stepProjectPlace shows the session's project in the next place, and saves that.
func (m *Model) stepProjectPlace() {
	m.projectPlace = nextOf(projectPlaces, m.projectPlace)
	m.saveSetting(func(saved *settings) { saved.ProjectPlace = m.projectPlace })
}

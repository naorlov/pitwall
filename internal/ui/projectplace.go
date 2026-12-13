package ui

import (
	"path/filepath"
	"slices"
	"strings"

	"pitwall/internal/state"
)

// projectLabel is the session's project as the pane shows it: what the project is named after, its
// repo's origin as host:path with a .com host shortened (github:team/app) or the directory it was
// started in, else its folder's name; "" for a pane whose status file is in no session folder.
func (m *Model) projectLabel() string {
	dir := state.ProjectDirOf(m.path)
	if dir == "" {
		return ""
	}
	namedFrom := state.ReadProjectRecord(dir).NamedFrom
	switch {
	case namedFrom == "":
		return filepath.Base(dir)
	case strings.HasPrefix(namedFrom, "~") || filepath.IsAbs(namedFrom):
		return namedFrom
	}
	hostPath := state.RemoteHostPath(namedFrom)
	if host, path, ok := strings.Cut(hostPath, ":"); ok {
		return strings.TrimSuffix(host, ".com") + ":" + path
	}
	return hostPath
}

// projectOnTabsLine is whether the project shows on the tabs' line while tab is shown.
func (m *Model) projectOnTabsLine(tab string) bool {
	return m.projectPlace == "top" || m.projectPlace == "top-plan-artifacts-later" && slices.Contains([]string{"Plan", "Artifacts", "Later"}, tab)
}

// drawProject draws label dimmed in row y, ending just before column right, when that leaves two
// columns after the usedColumns before it.
func drawProject(screen *Screen, y, usedColumns, right int, label string) {
	if x := right - DisplayWidth(label); label != "" && x >= usedColumns+2 {
		screen.AddStr(y, x, label, Dim)
	}
}

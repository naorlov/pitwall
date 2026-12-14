package ui

import (
	"image"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"syscall"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"pitwall/internal/changes"
	"pitwall/internal/status"
)

// claudeMouseEvent is msg as Claude's terminal takes it, at cell of its screen.
func claudeMouseEvent(msg tea.MouseMsg, cell image.Point) uv.MouseEvent {
	mouse := uv.Mouse(msg.Mouse())
	mouse.X, mouse.Y = cell.X, cell.Y
	switch msg.(type) {
	case tea.MouseClickMsg:
		return uv.MouseClickEvent(mouse)
	case tea.MouseReleaseMsg:
		return uv.MouseReleaseEvent(mouse)
	case tea.MouseWheelMsg:
		return uv.MouseWheelEvent(mouse)
	case tea.MouseMotionMsg:
		return uv.MouseMotionEvent(mouse)
	}
	return nil
}

func (m *Model) mouse(msg tea.MouseMsg) {
	f := &m.frame
	mouse := msg.Mouse()
	urlAt := func() string {
		// In the editor a click places the caret, on a link too.
		if f.editorShown && f.headerRows <= mouse.Y && mouse.Y < f.bodyBottom {
			return ""
		}
		for _, link := range f.links {
			if link.y == mouse.Y && link.x <= mouse.X && mouse.X < link.x+link.n {
				return link.url
			}
		}
		return ""
	}
	// Any mouse report takes the focus off the tabs, as any key but ←→ does. One with a modifier
	// held, but for Shift+click, and a drag, do nothing else.
	m.tabsFocused = false
	// A link Claude shows opens on a click, as one the pane draws does, whether or not Claude takes the mouse.
	_, isClick := msg.(tea.MouseClickMsg)
	_, isRelease := msg.(tea.MouseReleaseMsg)
	onLink := isClick && mouse.Button == tea.MouseLeft && mouse.Mod == 0 && m.opener != "" && urlAt() != "" || isRelease && m.pressedLink != nil
	if at := image.Pt(mouse.X, mouse.Y); m.claude != nil && at.In(f.claudeScreen) && !onLink {
		// Without mouse reporting, the wheel scrolls Claude's view through its scrollback, as a terminal's does.
		if _, isWheel := msg.(tea.MouseWheelMsg); isWheel && !m.claude.TakesMouse() {
			switch mouse.Button {
			case tea.MouseWheelUp:
				m.claude.ScrollBack(3)
			case tea.MouseWheelDown:
				m.claude.ScrollBack(-3)
			}
			return
		}
		if event := claudeMouseEvent(msg, at.Sub(f.claudeScreen.Min)); event != nil {
			m.claude.SendMouse(event)
		}
		return
	}
	shiftClick := isClick && mouse.Mod == tea.ModShift
	if mouse.Mod != 0 && !shiftClick {
		return
	}
	switch msg.(type) {
	case tea.MouseMotionMsg:
		return
	case tea.MouseWheelMsg:
		switch mouse.Button {
		case tea.MouseWheelUp:
			m.scroll -= 3
		case tea.MouseWheelDown:
			m.scroll += 3
		}
		return
	case tea.MouseReleaseMsg:
		// A link opens on a release where it was pressed.
		if url := urlAt(); url != "" && m.opener != "" && m.pressedLink != nil && *m.pressedLink == (pressedLink{url, mouse.Y, mouse.X}) {
			openLink(m.opener, url)
		}
		m.pressedLink = nil
		return
	case tea.MouseClickMsg:
		if mouse.Button != tea.MouseLeft {
			return
		}
		if url := urlAt(); url != "" && m.opener != "" {
			m.pressedLink = &pressedLink{url, mouse.Y, mouse.X}
			return
		}
	default:
		return
	}
	clickedTab := false
	if mouse.Y == 0 {
		for _, span := range f.tabSpans {
			if span.start <= mouse.X && mouse.X < span.end {
				fromTab := m.tab
				m.setTab(span.tab)
				m.footerNote = ""
				m.afterTabChange(fromTab, true)
				clickedTab = true
			}
		}
	}
	row, column := mouse.Y-f.headerRows, mouse.X
	if title := f.rangeTitle; m.tab == "Changes" && mouse.Y == 1 && title.start <= column && column < title.end {
		// A click on the base or the source in the header picks another, as /base and /source do.
		if title.sourceStart > 0 && column >= title.sourceStart {
			m.openRevisionPicker("source")
		} else {
			m.openRevisionPicker("base")
		}
		return
	}
	switch {
	case f.listArrowShown && row == 0 && column == 0 && changes.ChangesListWidth(UsableWidth(m.width), new(true)) == 0:
		// Too narrow for the list beside: the ◀ shows it in place, as Ctrl+B does.
		m.fileListFocused, m.planListFocused = m.tab == "Changes", m.tab != "Changes"
		return
	case f.listArrowShown && row == 0 && column == 0 || f.left > 0 && row >= 0 && column == f.left-1:
		// The ◀ shows the list beside, and its divider hides it, as Ctrl+B does.
		m.setSplitView(m.tab, f.left == 0)
		m.fileListFocused, m.planListFocused = false, false
		return
	case len(f.shownPlanListFiles) > 0 && (f.planListCoversBody || column < f.left):
		// Beside the plan the list keeps the focus; in its place, the plan clicked takes it back.
		if 0 <= row && row < len(f.shownPlanListFiles) {
			m.pickListEntry(f.shownPlanListFiles[row])
			m.planListFocused = f.left > 0
			m.selected, m.scroll, m.scrollToSelection = 0, 0, true
		}
		return
	case len(f.shownPlanListFiles) > 0:
		m.planListFocused = false
	}
	switch {
	case len(f.shownRowKeys) > 0 && (f.fileListCoversBody || column < f.left):
		// A click on a file shows its diff; beside the diff the list keeps the focus, else the diff takes its place.
		// A click on the directory or repo picked folds or opens it.
		if 0 <= row && row < len(f.shownRowKeys) && f.shownRowKeys[row] != nil {
			clicked := *f.shownRowKeys[row]
			switch {
			case clicked.IsFile():
				m.pickInFileList(f, clicked)
				m.fileListFocused = f.left > 0
			case m.fileListFocused && m.currentDirectory != nil && *m.currentDirectory == clicked:
				m.foldedInFileList[clicked] = !m.foldedInFileList[clicked]
				if !m.foldedInFileList[clicked] {
					delete(m.foldedInFileList, clicked)
				}
			default:
				m.pickInFileList(f, clicked)
				m.fileListFocused = true
			}
		}
		return
	case f.left > 0 && !clickedTab:
		m.fileListFocused = false
	}
	if row < 0 || row >= len(f.shown) || f.shown[row].Index < 0 {
		return
	}
	bodyRow := f.shown[row].Index
	if f.editorShown && column >= f.left && f.sources[bodyRow] >= 0 {
		line := f.sources[bodyRow]
		m.editor.HasFocus = true
		m.editor.PlaceCaret(line, bodyRow-slices.Index(f.sources, line), column-f.textLeft, f.editorWidth)
	}
	clickedText := strings.TrimSpace(f.shown[row].Text)
	if clickedText == "" {
		return
	}
	item := slices.Index(f.plan.SelectableLineRows, f.sources[bodyRow])
	switch {
	case item < 0 || m.editor != nil:
	case shiftClick && f.selecting:
		// Shift+click extends the selection from the line selected to the one clicked.
		m.startRangeSelection()
		m.selected = item
	case item == m.selected && f.selecting && m.tab == "Changes" && m.openedChange == nil && f.canOpen(item):
		// A click on the selected line opens it, as Enter does.
		line, _ := f.selectedChangeLine(item)
		m.openChange(line)
	default:
		// A click selects the line, in select mode if the tab was in input mode.
		m.selected, m.selectingIn[m.tab], m.selectionAnchor = item, true, nil
	}
	clickedKey, clicked := "", false
	if f.document == nil {
		clickedKey, clicked = f.render.SelectableByLine[f.sources[bodyRow]]
	}
	if clicked {
		// Shift+click extends the selection from the line selected to the one clicked.
		if shiftClick && f.selecting {
			m.startRangeSelection()
		} else {
			m.selectionAnchor = nil
		}
		m.selectedKey, m.selectingIn[m.tab] = clickedKey, true
	}
	// A row that a long step wraps onto is the start of that step's line only on its first row.
	for line, fold := range f.render.FoldKeyByLine {
		if !strings.HasPrefix(line, clickedText) {
			continue
		}
		if status.IsStepFoldKey(fold) {
			// A step folds or opens only from its mark, so a click on its text just selects it.
			if mark := f.textLeft + leadingSpaces(f.shown[row].Text); column == mark || column == mark+1 {
				m.stepFoldOverrides[fold] = !f.render.StepShownFolded[fold]
			}
			break
		}
		m.openedFolds[fold] = !m.openedFolds[fold]
		if !m.openedFolds[fold] {
			delete(m.openedFolds, fold)
		}
		if clicked {
			// The fold's line and its first step take each other's place, and the selection goes with them.
			m.selectedKey = status.FoldSelectionKey(fold)
			if m.openedFolds[fold] {
				m.selectedKey = fold
			}
		}
		break
	}
}

// linkOpener is the command that opens a link in the browser, when the pane runs on the machine the
// user sits at: not over SSH, and on Linux only with a display.
func linkOpener() string {
	switch {
	case os.Getenv("SSH_CONNECTION") != "":
		return ""
	case runtime.GOOS == "darwin":
		return "open"
	case os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != "":
		return "xdg-open"
	}
	return ""
}

func openLink(opener, url string) {
	command := exec.Command(opener, url)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if command.Start() == nil {
		go command.Wait()
	}
}

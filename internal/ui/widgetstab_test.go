package ui

import (
	"strings"
	"testing"

	"pitwall/internal/state"
)

func (p *testPane) writeWidget(name, script string) {
	p.t.Helper()
	p.Write(state.SessionFile(p.StatusFile(), "widgets")+"/"+name+".sh", script)
}

func TestTheWidgetsTabShowsEachWidgetInABoxOfItsOwn(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.Open()
	if strings.Contains(p.Text(), "Widgets") {
		t.Fatalf("the tab shows with no widget:\n%s", p.Text())
	}
	p.writeWidget("copy", "#widget title rclone copy\n#widget progress (\\d+)%\necho 'copying 42%'\n")
	p.writeWidget("disk", "#!/bin/sh\n#widget title disk\nprintf '\\033[31mfull\\033[0m\\n'\nexit 2\n")
	p.Press("M-w")
	text := p.WaitFor(contains("copying 42%", "full", "exit 2"))
	if !strings.Contains(text, "┌─ rclone copy ━") || !strings.Contains(text, "42% ┐") {
		t.Errorf("no progress along the title:\n%s", text)
	}
}

func TestArrowsMoveBetweenBoxesAndACommentNamesTheWidget(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.writeWidget("first", "echo one\n")
	p.writeWidget("second", "echo two\n")
	p.writeWidget("third", "echo three\n")
	p.Open()
	p.Press("M-w")
	p.WaitFor(contains("one", "two"))
	box := p.model.frame.widgetBoxes
	if len(box) != 3 || box[1].top != box[0].top+box[0].height {
		t.Fatalf("at 60 columns the boxes stack: %+v", box)
	}
	p.Press("Down", "Down")
	if p.model.selectedWidget != "third" {
		t.Fatalf("selected %q", p.model.selectedWidget)
	}
	p.WaitFor(contains("three"))
	p.Type("restart it")
	p.Press("Enter")
	p.inboxIs("@widget third: restart it\n")
	state.TakeInbox(p.StatusFile())

	p.Press("Enter")
	p.WaitFor(contains("Esc back", "three"))
	for !strings.Contains(p.SelectedRow(), "three") {
		p.Press("Down")
	}
	p.Type("why?")
	p.Press("Enter")
	p.inboxIs(`@widget third: @3 ("three") why?` + "\n")
	p.Press("Escape")
	if p.model.openedWidget != "" {
		t.Errorf("Esc left %q open", p.model.openedWidget)
	}
}

func TestAStepMarkedWithAWidgetShowsOneLineOfItAndEnterOpensTheWidget(t *testing.T) {
	p := newParallelTestPane(t)
	p.Write(p.StatusFile(), "# Goal\nTest\n\n# Steps\n- [>] Copy to s2 ⧉ copy\n- [ ] Check it ⧉ check\n")
	p.writeWidget("copy", "#widget progress (\\d+/\\d+)\necho 'copied 3/12 files'\n")
	p.writeWidget("check", "echo 'all fine'\necho 'second line'\n")
	p.Open()
	text := p.WaitFor(contains("⧉ █████░░░░░░░░░░░░░░░ 25%", "⧉ all fine"))
	if strings.Contains(text, "copied 3/12 files") || strings.Contains(text, "second line") {
		t.Errorf("more than one line under a step:\n%s", text)
	}
	p.Press("C-r")
	for !strings.Contains(p.SelectedRow(), "Check it") {
		p.Press("Down")
	}
	p.Press("Enter")
	if p.model.tab != "Widgets" || p.model.selectedWidget != "check" {
		t.Errorf("Enter on the step: tab %q, widget %q", p.model.tab, p.model.selectedWidget)
	}
}

func TestWidgetBoxesFillAWidePaneWithTheirRightBordersShowing(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.writeWidget("copy", "#widget size wide\n#widget progress (\\d+)%\necho 'copying 42%'\n")
	p.writeWidget("disk", "echo disk\n")
	p.Open()
	p.Resize(160, 30)
	p.Press("M-w")
	text := p.WaitFor(contains("copying 42%", "disk"))
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "─ copy ") && !strings.HasSuffix(strings.TrimRight(line, " "), "42% ┐") {
			t.Errorf("the wide box is cut short: %q", line)
		}
		if strings.Contains(line, "│ disk") && !strings.HasSuffix(strings.TrimRight(line, " "), "│") {
			t.Errorf("the box doesn't fill its row: %q", line)
		}
	}
}

func TestShiftArrowsResizeTheBoxPickedAndTheSizeIsKept(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.writeWidget("first", "#widget height 5\necho one\n")
	p.writeWidget("second", "echo two\n")
	p.Open()
	p.Resize(100, 30)
	p.Press("M-w")
	p.WaitFor(contains("one", "two"))
	box := p.model.frame.widgetBoxes
	if box[0].top != box[1].top || box[0].height != 5+2 {
		t.Fatalf("not side by side at 100 columns: %+v", box)
	}
	p.Press("S-Right", "S-Down", "S-Down")
	box = p.model.frame.widgetBoxes
	if box[1].left != 0 || box[1].top != box[0].top+7+2 {
		t.Fatalf("Shift+→ and Shift+↓ twice: %+v", box)
	}
	for range 10 {
		p.Press("S-Up")
	}
	if h := p.model.frame.widgetBoxes[0].height; h != 3+2 {
		t.Errorf("shrinks to %d rows, not 3 lines and the borders", h)
	}
	if len(p.model.frame.widgets) != 2 {
		t.Errorf("the sizes file is taken for a widget: %+v", p.model.frame.widgets)
	}

	p.Press("S-Left")
	p.model.widgetSizes = nil
	p.Resize(100, 30)
	box = p.model.frame.widgetBoxes
	if box[0].top != box[1].top || box[0].height != 3+2 {
		t.Fatalf("the kept size is lost: %+v", box)
	}

	p.Type("/widget-size-reset")
	p.Press("Enter")
	if h := p.model.frame.widgetBoxes[0].height; h != 5+2 {
		t.Errorf("reset leaves %d rows, not the script's 5 lines and the borders", h)
	}
}

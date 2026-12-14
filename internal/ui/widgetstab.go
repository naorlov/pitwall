package ui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/charmbracelet/x/ansi"

	"pitwall/internal/state"
	"pitwall/internal/status"
	"pitwall/internal/widgets"
)

const NoWidgetsText = "No widgets yet. A script in the session's widgets/ folder shows here, its latest output in a box of its own."

const (
	widgetBoxMinWidth      = 36
	widgetBoxDefaultHeight = 6
)

// widgetMarkPattern is the end of a step that shows a widget under it: ` ⧉ <name>`.
var widgetMarkPattern = regexp.MustCompile(`\s⧉\s+([A-Za-z0-9][A-Za-z0-9._-]*)\s*$`)

// widgetBox is where a widget's box is drawn in the grid, in rows of the body and columns of the text.
type widgetBox struct {
	name                     string
	top, height, left, width int
}

// widgetEvents are the notifications and requests the widgets' runs asked for, kept until a frame sends them,
// since the runs finish off the render loop.
type widgetEvents struct {
	mu            sync.Mutex
	notifications [][2]string
	requests      []string
}

func (m *Model) newWidgetRunner() *widgets.Runner {
	events := &widgetEvents{}
	m.widgetEvents = events
	return &widgets.Runner{
		Notify: func(title, message string) {
			events.mu.Lock()
			events.notifications = append(events.notifications, [2]string{title, message})
			events.mu.Unlock()
		},
		TellAgent: func(request string) {
			events.mu.Lock()
			events.requests = append(events.requests, request)
			events.mu.Unlock()
		},
	}
}

// tickWidgets finds the session's widgets, starts those due, and sends what their runs asked for.
func (m *Model) tickWidgets(f *frame, dir string) {
	if m.widgetRunner == nil {
		m.widgetRunner = m.newWidgetRunner()
	}
	f.widgets = widgets.List(state.SessionFile(m.path, "widgets"))
	if m.widgetSizes == nil {
		m.widgetSizes = readWidgetSizes(widgetSizesFile(m.path))
	}
	for i, w := range f.widgets {
		if size, ok := m.widgetSizes[w.Name]; ok {
			f.widgets[i].Wide, f.widgets[i].Height = size.Wide, size.Height
		}
	}
	f.widgetByStep = widgetsByStep(m.status, f.widgets)
	shown := map[string]bool{}
	for _, w := range f.widgets {
		shown[w.Name] = m.tab == "Widgets" && (m.openedWidget == "" || m.openedWidget == w.Name)
	}
	if m.tab == "Status" {
		for _, name := range f.widgetByStep {
			shown[name] = true
		}
	}
	if dir == "" {
		dir = state.SessionFile(m.path, "widgets")
	}
	m.widgetRunner.Tick(f.widgets, shown, dir, m.now())
	f.widgetStates = m.widgetRunner.States()
	events := m.widgetEvents
	events.mu.Lock()
	notifications, requests := events.notifications, events.requests
	events.notifications, events.requests = nil, nil
	events.mu.Unlock()
	for _, n := range notifications {
		if m.notifyLevel != "off" {
			Notify(n[1], n[0])
			m.pendingBell = true
		}
	}
	for _, request := range requests {
		state.AppendRequest(m.line.Inbox, request)
	}
	if !slices.ContainsFunc(f.widgets, func(w widgets.Widget) bool { return w.Name == m.openedWidget }) {
		m.openedWidget = ""
	}
	if len(f.widgets) > 0 && !slices.ContainsFunc(f.widgets, func(w widgets.Widget) bool { return w.Name == m.selectedWidget }) {
		m.selectedWidget = f.widgets[0].Name
	}
}

// widgetSize is the size the user gave a widget's box in the grid, over the one its script asks for.
type widgetSize struct {
	Wide   bool `json:"wide"`
	Height int  `json:"height"`
}

const widgetBoxMinHeight = 3

// widgetSizesFile keeps the sizes the user gave widgets, beside their scripts, which the runner leaves be.
func widgetSizesFile(statusFile string) string {
	return filepath.Join(state.SessionFile(statusFile, "widgets"), "sizes.json")
}

func readWidgetSizes(file string) map[string]widgetSize {
	sizes := map[string]widgetSize{}
	if data, err := os.ReadFile(file); err == nil {
		json.Unmarshal(data, &sizes)
	}
	return sizes
}

// resizeSelectedWidget grows or shrinks the selected widget's box by a line, or makes it wide or not,
// and keeps the size for the next time; reset goes back to what its script asks for.
func (m *Model) resizeSelectedWidget(f *frame, key Key, reset bool) {
	at := slices.IndexFunc(f.widgets, func(w widgets.Widget) bool { return w.Name == m.selectedWidget })
	if at < 0 {
		return
	}
	w := f.widgets[at]
	size := widgetSize{Wide: w.Wide, Height: cmp.Or(w.Height, widgetBoxDefaultHeight)}
	switch {
	case reset:
		delete(m.widgetSizes, w.Name)
	case key.Is("shift+up"):
		size.Height = max(size.Height-1, widgetBoxMinHeight)
	case key.Is("shift+down"):
		size.Height = min(size.Height+1, max(f.bodyHeight, widgetBoxMinHeight))
	case key.Is("shift+right"):
		size.Wide = true
	case key.Is("shift+left"):
		size.Wide = false
	}
	if !reset {
		m.widgetSizes[w.Name] = size
	}
	file := widgetSizesFile(m.path)
	if data, err := json.MarshalIndent(m.widgetSizes, "", "  "); err == nil && os.MkdirAll(filepath.Dir(file), 0o755) == nil {
		os.WriteFile(file, append(data, '\n'), 0o644)
	}
	m.scrollToSelection = true
}

// widgetsByStep are the widgets shown under steps, by the step's text: a step ending ` ⧉ <name>`, or
// the step a widget's `#widget step` names.
func widgetsByStep(s *status.Status, found []widgets.Widget) map[string]string {
	byStep := map[string]string{}
	if s == nil {
		return byStep
	}
	names := map[string]bool{}
	for _, w := range found {
		names[w.Name] = true
	}
	var visit func(steps []status.Step)
	visit = func(steps []status.Step) {
		for _, step := range steps {
			if match := widgetMarkPattern.FindStringSubmatch(step.Text); match != nil && names[match[1]] {
				byStep[step.Text] = match[1]
			}
			for _, w := range found {
				if w.Step != "" && strings.TrimSpace(step.Text) == w.Step {
					byStep[step.Text] = w.Name
				}
			}
			visit(step.Substeps)
		}
	}
	visit(s.Steps)
	return byStep
}

// widgetStepRequestLine is the one line a widget shows under its step, dimmed: its progress, else the first
// line of its output. Enter on the step opens the Widgets tab, which shows the full output.
func widgetStepRequestLine(st widgets.State) RequestLine {
	line := "running…"
	switch {
	case st.HasProgress:
		line = progressBar(st.Progress, 20) + fmt.Sprintf(" %.0f%%", st.Progress)
	case st.Last != nil:
		line, _, _ = strings.Cut(strings.TrimLeft(ansi.Strip(st.Last.Output), "\n"), "\n")
	}
	return RequestLine{Text: "⧉ " + line, Attr: Dim}
}

func progressBar(percent float64, width int) string {
	filled := min(max(int(percent/100*float64(width)+0.5), 0), width)
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}

var sparkBlocks = []rune("▁▂▃▄▅▆▇█")

func sparkline(values []float64, width int) string {
	values = values[max(len(values)-width, 0):]
	if len(values) == 0 {
		return ""
	}
	low, high := slices.Min(values), slices.Max(values)
	var b strings.Builder
	for _, v := range values {
		level := len(sparkBlocks) - 1
		if high > low {
			level = int((v - low) / (high - low) * float64(len(sparkBlocks)-1))
		}
		b.WriteRune(sparkBlocks[level])
	}
	return b.String()
}

// widgetGridRows draws the widgets as boxes in a grid width columns wide, and where each box is.
func widgetGridRows(found []widgets.Widget, states map[string]widgets.State, selected string, width int, now time.Time) ([]Row, []widgetBox) {
	columns := max(1, min(len(found), width/widgetBoxMinWidth))
	var rows []Row
	var boxes []widgetBox
	var line []widgets.Widget
	flush := func() {
		if len(line) == 0 {
			return
		}
		var drawn [][]widgetLine
		height, left := 0, 0
		for i, w := range line {
			// The boxes of a row share its width, so a row short of boxes still fills it.
			boxWidth := width / len(line)
			if i == len(line)-1 {
				boxWidth = width - left
			}
			box := widgetBoxLines(w, states[w.Name], w.Name == selected, boxWidth, now)
			drawn = append(drawn, box)
			height = max(height, len(box))
			boxes = append(boxes, widgetBox{w.Name, len(rows), len(box), left, boxWidth})
			left += boxWidth
		}
		for y := range height {
			var row Row
			for i, box := range drawn {
				if y < len(box) {
					appendWidgetLine(&row, box[y])
				} else {
					appendWidgetLine(&row, widgetLine{text: strings.Repeat(" ", boxes[len(boxes)-len(drawn)+i].width)})
				}
			}
			rows = append(rows, row)
		}
		line = nil
	}
	for _, w := range found {
		if w.Wide {
			flush()
			line = []widgets.Widget{w}
			flush()
			continue
		}
		line = append(line, w)
		if len(line) == columns {
			flush()
		}
	}
	flush()
	return rows, boxes
}

// widgetLine is a row of a box, with its colours by rune.
type widgetLine struct {
	text    string
	colours []ColourSpan
}

func appendWidgetLine(row *Row, line widgetLine) {
	offset := len([]rune(row.Text))
	for _, c := range line.colours {
		row.Colours = append(row.Colours, ColourSpan{c.Start + offset, c.End + offset, c.Attr})
	}
	row.Text += line.text
}

// widgetBoxLines draws a widget's box: its title, with its progress along the top, the start of its
// last output, a sparkline of its chart, and along the bottom what became of its last run.
func widgetBoxLines(w widgets.Widget, st widgets.State, selected bool, width int, now time.Time) []widgetLine {
	inner := max(width-4, 4)
	border := Dim
	if selected {
		border = Pair(CurrentColor) | Bold
	}
	title := " " + w.Title + " "
	titleAttr := border | Bold
	if st.Last != nil && st.Last.ExitCode != 0 {
		title += "exit " + strconv.Itoa(st.Last.ExitCode) + " "
		titleAttr = Pair(ContradictedColor) | Bold
	}
	if st.Done {
		title += "✓ done "
		titleAttr = Pair(AddedColor) | Bold
	}
	percent := ""
	if st.HasProgress {
		percent = fmt.Sprintf(" %.0f%% ", st.Progress)
	}
	title = ansi.Truncate(title, max(width-2-DisplayWidth(percent)-2, 1), "…")
	fill := max(width-2-DisplayWidth(title)-DisplayWidth(percent)-1, 0)
	filled := 0
	if st.HasProgress {
		filled = min(max(int(st.Progress/100*float64(fill)+0.5), 0), fill)
	}
	top := "┌─" + title + strings.Repeat("━", filled) + strings.Repeat("─", fill-filled) + percent + "┐"
	titleStart := 2
	titleEnd := titleStart + len([]rune(title))
	topLine := widgetLine{text: top, colours: []ColourSpan{
		{0, len([]rune(top)), border}, {titleStart, titleEnd, titleAttr},
		{titleEnd, titleEnd + filled, Pair(AddedColor)}, {titleEnd + fill, len([]rune(top)) - 1, Pair(AddedColor) | Bold},
	}}
	if !st.HasProgress {
		topLine.colours = topLine.colours[:2]
	}
	lines := []widgetLine{topLine}
	height := widgetBoxDefaultHeight
	if w.Height > 0 {
		height = w.Height
	}
	var content []widgetLine
	for _, problem := range w.Problems {
		content = append(content, widgetLine{text: problem, colours: []ColourSpan{{0, len([]rune(problem)), Pair(ContradictedColor)}}})
	}
	hidden := 0
	placed := map[string]bool{}
	if st.Last != nil {
		output := strings.Split(strings.TrimRight(strings.ReplaceAll(st.Last.Output, "\r\n", "\n"), "\n"), "\n")
		for _, text := range output {
			content = append(content, placeCharts(colouredLine(text), w.Charts, st.Charts, inner, placed))
		}
	} else {
		content = append(content, widgetLine{text: "running…", colours: []ColourSpan{{0, 8, Dim}}})
	}
	var unplaced []string
	for name := range w.Charts {
		if !placed[name] {
			unplaced = append(unplaced, name)
		}
	}
	slices.Sort(unplaced)
	room := max(height-len(unplaced), 0)
	if len(content) > room {
		hidden, content = len(content)-room, content[:room]
	}
	for _, name := range unplaced {
		spark := sparkline(st.Charts[name], inner)
		content = append(content, widgetLine{text: spark, colours: []ColourSpan{{0, len([]rune(spark)), Pair(QueuedColor)}}})
	}
	for len(content) < height {
		content = append(content, widgetLine{})
	}
	for _, c := range content {
		text, colours := fitWidgetLine(c, inner)
		line := widgetLine{text: "│ " + text + " │", colours: []ColourSpan{{0, 1, border}}}
		for _, colour := range colours {
			line.colours = append(line.colours, ColourSpan{colour.Start + 2, colour.End + 2, colour.Attr})
		}
		end := len([]rune(line.text))
		line.colours = append(line.colours, ColourSpan{end - 1, end, border})
		lines = append(lines, line)
	}
	var notes []string
	if hidden > 0 {
		notes = append(notes, fmt.Sprintf("+%d lines", hidden))
	}
	if st.Last != nil && st.Last.Truncated {
		notes = append(notes, "cut at 64 kB")
	}
	if st.Last != nil && st.Last.TimedOut {
		notes = append(notes, "timed out")
	}
	if st.Running {
		notes = append(notes, "running")
	} else if st.Last != nil {
		notes = append(notes, FormatAge(now.Sub(st.Last.At).Seconds())+" ago")
	}
	note := ""
	if len(notes) > 0 {
		note = ansi.Truncate(" "+strings.Join(notes, " · ")+" ", max(width-4, 1), "…")
	}
	bottom := "└" + strings.Repeat("─", max(width-2-DisplayWidth(note)-1, 0)) + note + "─┘"
	lines = append(lines, widgetLine{text: bottom, colours: []ColourSpan{{0, len([]rune(bottom)), border}}})
	return lines
}

// chartPlacePattern is where a line of a widget's output puts a chart: `{chart}`, `{chart:<name>}`, or
// `{chart:<name>:<width>}`.
var chartPlacePattern = regexp.MustCompile(`\{chart(?::([A-Za-z0-9._-]*))?(?::(\d+))?\}`)

// placeCharts puts the sparkline of each chart a line names in its place, as wide as asked or as the rest
// of the line leaves, and notes the series placed.
func placeCharts(line widgetLine, patterns map[string]*regexp.Regexp, series map[string][]float64, width int, placed map[string]bool) widgetLine {
	for {
		loc := chartPlacePattern.FindStringSubmatchIndex(line.text)
		if loc == nil {
			return line
		}
		name := ""
		if loc[2] >= 0 {
			name = line.text[loc[2]:loc[3]]
		}
		before, after := line.text[:loc[0]], line.text[loc[1]:]
		spark, sparkRunes := "", 0
		if _, ok := patterns[name]; ok {
			placed[name] = true
			sparkWidth := width - DisplayWidth(before) - DisplayWidth(chartPlacePattern.ReplaceAllString(after, ""))
			if loc[4] >= 0 {
				sparkWidth, _ = strconv.Atoi(line.text[loc[4]:loc[5]])
			}
			sparkWidth = max(sparkWidth, 1)
			spark = sparkline(series[name], sparkWidth)
			sparkRunes = len([]rune(spark))
			spark += strings.Repeat(" ", sparkWidth-sparkRunes)
		}
		start, end := len([]rune(before)), len([]rune(line.text[:loc[1]]))
		shift := len([]rune(spark)) - (end - start)
		var colours []ColourSpan
		for _, c := range line.colours {
			switch {
			case c.End <= start:
				colours = append(colours, c)
			case c.Start >= end:
				colours = append(colours, ColourSpan{c.Start + shift, c.End + shift, c.Attr})
			}
		}
		if sparkRunes > 0 {
			colours = append(colours, ColourSpan{start, start + sparkRunes, Pair(QueuedColor)})
			slices.SortFunc(colours, func(a, b ColourSpan) int { return a.Start - b.Start })
		}
		line = widgetLine{text: before + spark + after, colours: colours}
	}
}

// fitWidgetLine cuts or pads a line to width columns, keeping the colours of what is kept.
func fitWidgetLine(line widgetLine, width int) (string, []ColourSpan) {
	runes := []rune(line.text)
	columns, end := 0, 0
	for end < len(runes) {
		w := DisplayWidth(string(runes[end]))
		if columns+w > width {
			break
		}
		columns += w
		end++
	}
	var colours []ColourSpan
	for _, c := range line.colours {
		if c.Start < end {
			colours = append(colours, ColourSpan{c.Start, min(c.End, end), c.Attr})
		}
	}
	return string(runes[:end]) + strings.Repeat(" ", width-columns), colours
}

var sgrPattern = regexp.MustCompile(`\x1b\[([0-9;]*)m`)

// colouredLine is a line of a script's output without its escapes, its SGR colours kept as spans.
func colouredLine(text string) widgetLine {
	var plain strings.Builder
	var colours []ColourSpan
	attr, start, at := Attr(0), 0, 0
	closeSpan := func() {
		if attr != 0 && at > start {
			colours = append(colours, ColourSpan{start, at, attr})
		}
		start = at
	}
	rest := strings.ReplaceAll(text, "\t", "    ")
	for {
		loc := sgrPattern.FindStringSubmatchIndex(rest)
		chunk := rest
		if loc != nil {
			chunk = rest[:loc[0]]
		}
		chunk = ansi.Strip(chunk)
		plain.WriteString(chunk)
		at += len([]rune(chunk))
		if loc == nil {
			break
		}
		closeSpan()
		attr = sgrAttr(attr, rest[loc[2]:loc[3]])
		rest = rest[loc[1]:]
	}
	closeSpan()
	return widgetLine{text: plain.String(), colours: colours}
}

var sgrColours = map[int]int{31: ContradictedColor, 32: AddedColor, 33: CurrentColor, 34: ItemNumberColor, 35: WaitingColor, 36: QueuedColor,
	91: ContradictedColor, 92: AddedColor, 93: CurrentColor, 94: ItemNumberColor, 95: WaitingColor, 96: QueuedColor}

func sgrAttr(attr Attr, codes string) Attr {
	if codes == "" {
		return 0
	}
	for _, field := range strings.Split(codes, ";") {
		code, _ := strconv.Atoi(field)
		switch {
		case code == 0:
			attr = 0
		case code == 1:
			attr |= Bold
		case code == 2:
			attr |= Dim
		case code == 4:
			attr |= Underline
		case code == 22:
			attr &^= Bold | Dim
		case code == 39:
			attr &^= ColorMask
		case sgrColours[code] != 0:
			attr = attr.WithPair(sgrColours[code])
		}
	}
	return attr
}

// widgetDocument is what an opened widget shows: its title and its whole last output.
func widgetDocument(w widgets.Widget, st widgets.State, width int) string {
	output := "running…"
	if st.Last != nil {
		placed := map[string]bool{}
		var lines []string
		for _, text := range strings.Split(strings.TrimRight(ansi.Strip(st.Last.Output), "\n"), "\n") {
			lines = append(lines, placeCharts(widgetLine{text: text}, w.Charts, st.Charts, width, placed).text)
		}
		for _, name := range slices.Sorted(maps.Keys(w.Charts)) {
			if !placed[name] {
				lines = append(lines, sparkline(st.Charts[name], width))
			}
		}
		output = strings.Join(lines, "\n")
	}
	fence := "```"
	for strings.Contains(output, fence) {
		fence += "`"
	}
	return "# " + w.Title + "\n\n" + fence + "\n" + output + "\n" + fence + "\n"
}

// moveWidgetSelection moves the selection to the box beside the selected one on the screen, by the arrow
// pressed; off the top it goes to the tabs.
func (m *Model) moveWidgetSelection(key Key) {
	boxes := m.frame.widgetBoxes
	at := slices.IndexFunc(boxes, func(b widgetBox) bool { return b.name == m.selectedWidget })
	if at < 0 {
		return
	}
	current := boxes[at]
	best, bestDistance := -1, 0
	for i, b := range boxes {
		var ok bool
		var distance int
		switch {
		case key.Is("left"):
			ok, distance = b.top == current.top && b.left < current.left, current.left-b.left
		case key.Is("right"):
			ok, distance = b.top == current.top && b.left > current.left, b.left-current.left
		case key.Is("up"):
			ok, distance = b.top < current.top, (current.top-b.top)*1000+abs(b.left+b.width/2-current.left-current.width/2)
		case key.Is("down"):
			ok, distance = b.top > current.top, (b.top-current.top)*1000+abs(b.left+b.width/2-current.left-current.width/2)
		}
		if ok && (best < 0 || distance < bestDistance) {
			best, bestDistance = i, distance
		}
	}
	switch {
	case best >= 0:
		m.selectedWidget, m.scrollToSelection = boxes[best].name, true
	case key.Is("up"):
		m.tabsFocused = true
	}
}

// sendWidgetComment sends what was typed on the selected box as a request about its widget.
func (m *Model) sendWidgetComment() {
	m.line.Queue("@widget "+m.selectedWidget+": "+m.line.Draft, m.frame.numberedItems)
}

// queueWidgetComment sends a request typed on the opened widget as one about it, and says whether it did.
func (m *Model) queueWidgetComment(sent string) bool {
	if m.tab != "Widgets" || m.openedWidget == "" {
		return false
	}
	state.AppendRequest(m.line.Inbox, "@widget "+m.openedWidget+": "+sent)
	return true
}

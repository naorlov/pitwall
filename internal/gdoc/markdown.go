package gdoc

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Line is a Markdown line as a Doc paragraph: its text without the Markdown, the inline styles over that
// text, and what kind of paragraph it is.
type Line struct {
	Text    string
	Styles  []Span
	Heading int
	List    ListKind
}

type ListKind int

const (
	NotList ListKind = iota
	Bulleted
	Numbered
	Checkbox
)

// Span is an inline style over Line.Text, from Start to End in UTF-16 code units, as the Docs API counts.
type Span struct {
	Start, End              int
	Bold, Italic, Underline bool
	Link                    string
}

var (
	headingPattern  = regexp.MustCompile(`^(#{1,6})\s+`)
	checkboxPattern = regexp.MustCompile(`^[-*+]\s+\[[ xX]\]\s+`)
	bulletPattern   = regexp.MustCompile(`^[-*+]\s+`)
	numberedPattern = regexp.MustCompile(`^\d+[.)]\s+`)
)

func ParseLine(markdown string) Line {
	rest := strings.TrimSpace(markdown)
	var line Line
	if m := headingPattern.FindStringSubmatch(rest); m != nil {
		line.Heading = len(m[1])
		rest = rest[len(m[0]):]
	}
	for _, kind := range []struct {
		pattern *regexp.Regexp
		list    ListKind
	}{{checkboxPattern, Checkbox}, {bulletPattern, Bulleted}, {numberedPattern, Numbered}} {
		if m := kind.pattern.FindString(rest); m != "" {
			line.List, rest = kind.list, rest[len(m):]
			break
		}
	}
	rest = strings.TrimPrefix(rest, "> ")
	line.Text, line.Styles = inline(rest)
	return line
}

// PlainText is how a Markdown line and a Doc paragraph are matched: the text alone, its spaces collapsed.
func PlainText(text string) string { return strings.Join(strings.Fields(text), " ") }

// inline takes **bold**, *italic* or _italic_, <u>underline</u>, [links](url), `code` and \-escapes out of text.
func inline(text string) (string, []Span) {
	var out []rune
	var spans []Span
	bold, italic, underline := -1, -1, -1
	runes := []rune(text)
	units := func() int { return len(utf16.Encode(out)) }
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case hasPrefixAt(runes, i, "<u>"):
			underline, i = units(), i+2
		case hasPrefixAt(runes, i, "</u>") && underline >= 0:
			spans = append(spans, Span{Start: underline, End: units(), Underline: true})
			underline, i = -1, i+3
		case r == '\\' && i+1 < len(runes):
			i++
			out = append(out, runes[i])
		case r == '`':
			end := indexRune(runes, '`', i+1)
			if end < 0 {
				out = append(out, r)
				continue
			}
			out = append(out, runes[i+1:end]...)
			i = end
		case r == '[':
			closeText := indexRune(runes, ']', i+1)
			if closeText < 0 || closeText+1 >= len(runes) || runes[closeText+1] != '(' {
				out = append(out, r)
				continue
			}
			closeURL := indexRune(runes, ')', closeText+2)
			if closeURL < 0 {
				out = append(out, r)
				continue
			}
			label, labelSpans := inline(string(runes[i+1 : closeText]))
			start := units()
			for _, span := range labelSpans {
				span.Start, span.End = span.Start+start, span.End+start
				spans = append(spans, span)
			}
			out = append(out, []rune(label)...)
			spans = append(spans, Span{Start: start, End: units(), Link: string(runes[closeText+2 : closeURL])})
			i = closeURL
		case (r == '*' || r == '_') && i+1 < len(runes) && runes[i+1] == r:
			if bold >= 0 {
				spans = append(spans, Span{Start: bold, End: units(), Bold: true})
				bold = -1
			} else {
				bold = units()
			}
			i++
		case r == '*' || r == '_' && wordBoundary(runes, i):
			if italic >= 0 {
				spans = append(spans, Span{Start: italic, End: units(), Italic: true})
				italic = -1
			} else {
				italic = units()
			}
		default:
			out = append(out, r)
		}
	}
	return string(out), spans
}

// wordBoundary is whether the _ at i starts or ends a word, not one inside it as in snake_case.
func wordBoundary(runes []rune, i int) bool {
	isWord := func(j int) bool {
		return j >= 0 && j < len(runes) && (runes[j] == '_' || runes[j] >= '0' && runes[j] <= '9' ||
			runes[j] >= 'a' && runes[j] <= 'z' || runes[j] >= 'A' && runes[j] <= 'Z')
	}
	return !isWord(i-1) || !isWord(i+1)
}

func hasPrefixAt(runes []rune, at int, prefix string) bool {
	return strings.HasPrefix(string(runes[at:min(len(runes), at+len(prefix))]), prefix)
}

func indexRune(runes []rune, r rune, from int) int {
	for i := from; i < len(runes); i++ {
		if runes[i] == r {
			return i
		}
	}
	return -1
}

// UTF16Len is the length of text in UTF-16 code units.
func UTF16Len(text string) int { return len(utf16.Encode([]rune(text))) }

// NonBlankLines are a Markdown text's lines that hold text, which are what map to a Doc's paragraphs.
func NonBlankLines(markdown string) []string {
	var lines []string
	for _, line := range strings.Split(markdown, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.TrimRight(line, " \t\r"))
		}
	}
	return lines
}

// TabMarkdown is a Doc tab's text as Markdown: its paragraphs with text, list items one to a line and the
// rest a blank line apart, so that each line holding text is one paragraph.
func TabMarkdown(tab Tab) string {
	var out strings.Builder
	numbers := map[string]int{}
	wasListItem := false
	for _, paragraph := range tab.Paragraphs {
		if PlainText(paragraph.Text) == "" {
			continue
		}
		if out.Len() > 0 {
			out.WriteString("\n")
			if !(wasListItem && paragraph.Bullet) {
				out.WriteString("\n")
			}
		}
		wasListItem = paragraph.Bullet
		prefixed := paragraph.Heading > 0 || paragraph.Bullet
		if paragraph.Heading > 0 {
			out.WriteString(strings.Repeat("#", paragraph.Heading) + " ")
		}
		if paragraph.Bullet {
			out.WriteString(strings.Repeat("  ", paragraph.Nesting))
			switch paragraph.List {
			case Numbered:
				key := paragraph.ListID + "/" + strconv.Itoa(paragraph.Nesting)
				numbers[key]++
				out.WriteString(strconv.Itoa(numbers[key]) + ". ")
			case Checkbox:
				out.WriteString("- [ ] ")
			default:
				out.WriteString("- ")
			}
		}
		out.WriteString(runsMarkdown(paragraph.Runs, !prefixed))
	}
	if out.Len() == 0 {
		return ""
	}
	return out.String() + "\n"
}

// runsMarkdown is a paragraph's runs as inline Markdown, those of a style the same as the run before
// joined to it, the spaces at a run's ends kept outside its marks.
func runsMarkdown(runs []Run, lineStart bool) string {
	var joined []Run
	for _, run := range runs {
		if n := len(joined); n > 0 && sameStyle(joined[n-1], run) {
			joined[n-1].Text += run.Text
		} else {
			joined = append(joined, run)
		}
	}
	var out strings.Builder
	for i, run := range joined {
		if i == len(joined)-1 {
			run.Text = strings.TrimRight(run.Text, " ")
		}
		core := strings.TrimLeft(run.Text, " ")
		lead := run.Text[:len(run.Text)-len(core)]
		trimmed := strings.TrimRight(core, " ")
		trail := core[len(trimmed):]
		if i == 0 {
			lead = ""
		}
		text := escapeMarkdown(trimmed, lineStart && i == 0)
		if trimmed != "" {
			if run.Italic {
				text = "*" + text + "*"
			}
			if run.Bold {
				text = "**" + text + "**"
			}
			if run.Underline {
				text = "<u>" + text + "</u>"
			}
			if run.Link != "" {
				text = "[" + text + "](" + run.Link + ")"
			}
		}
		out.WriteString(lead + text + trail)
	}
	return out.String()
}

func sameStyle(a, b Run) bool {
	return a.Bold == b.Bold && a.Italic == b.Italic && a.Underline == b.Underline && a.Link == b.Link
}

var lineStartPattern = regexp.MustCompile(`^(#{1,6}\s|[-*+]\s|\d+[.)]\s|>\s)`)

// escapeMarkdown keeps text as it is through ParseLine: a \ before what it would read as Markdown.
func escapeMarkdown(text string, lineStart bool) string {
	runes := []rune(text)
	var out strings.Builder
	for i, r := range runes {
		escape := strings.ContainsRune("\\*`[", r) || r == '_' && wordBoundary(runes, i) ||
			r == '<' && (hasPrefixAt(runes, i, "<u>") || hasPrefixAt(runes, i, "</u>"))
		if escape {
			out.WriteRune('\\')
		}
		out.WriteRune(r)
	}
	escaped := out.String()
	if m := lineStartPattern.FindString(escaped); lineStart && m != "" {
		// The mark that would start a heading, a list item or a quote: its last character before the space.
		at := len(m) - 2
		escaped = escaped[:at] + "\\" + escaped[at:]
	}
	return escaped
}

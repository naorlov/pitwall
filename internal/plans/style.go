package plans

import (
	"slices"
	"strings"

	"pitwall/internal/memo"
)

// Style is how a plan line is drawn; a row takes one style, so bold and code spans are drawn
// without their marks.
type Style uint8

const (
	Bold Style = 1 << iota
	Underline
	Dim
)

// StyleLine is a plan line as drawn: a heading at the left edge without its #s, anything else two
// columns in. A heading's level shows in its style: # and ## underlined, ### bold only, deeper dimmed.
func StyleLine(source string, inCode bool) (string, Style) {
	styled := styledLineCache.Get(styledLineKey{source, inCode}, func(key styledLineKey) styledLine {
		text, style := styleLine(key.source, key.inCode)
		return styledLine{text, style}
	})
	return styled.text, styled.style
}

type styledLineKey struct {
	source string
	inCode bool
}

type styledLine struct {
	text  string
	style Style
}

var styledLineCache = memo.New[styledLineKey, styledLine](10000)

func styleLine(source string, inCode bool) (string, Style) {
	if inCode {
		return "  " + source, Dim
	}
	source = withoutInlineMarkup(source)
	if heading := HeadingPattern.FindStringSubmatch(source); heading != nil {
		switch len(heading[1]) {
		case 1, 2:
			return heading[2], Bold | Underline
		case 3:
			return heading[2], Bold
		default:
			return heading[2], Bold | Dim
		}
	}
	if item := ListItemPattern.FindStringSubmatchIndex(source); item != nil {
		indent, text := source[item[2]:item[3]], source[item[6]:item[7]]
		switch {
		case item[4] < 0:
			return "  " + indent + "• " + text, 0
		case source[item[4]:item[5]] == " ":
			return "  " + indent + "○ " + text, 0
		default:
			return "  " + indent + "✓ " + text, Dim
		}
	}
	if ListItemStartPattern.MatchString(source) {
		return "  " + rstrip(source), 0
	}
	if rest, quoted := strings.CutPrefix(source, ">"); quoted {
		return "  │ " + strip(rest), Dim
	}
	if CommitGraphRowPattern.MatchString(source) {
		return "  " + rstrip(source), 0
	}
	return "  " + strip(source), 0
}

// withoutInlineMarkup takes the marks off **bold**, <u>underline</u> and `code` spans, as Python's
// \*\*(?=\S)(.+?)(?<=\S)\*\*|`([^`]+)` replaced by its group does, which Go's regexp can't say,
// and draws a [text](url) link as its text.
func withoutInlineMarkup(source string) string {
	text := []rune(source)
	var shown []rune
	for at := 0; at < len(text); {
		if inner, end, _, ok := linkAt(text, at); ok {
			shown, at = append(shown, []rune(withoutInlineMarkup(string(inner)))...), end
		} else if inner, end, ok := boldAt(text, at); ok {
			shown, at = append(shown, []rune(withoutLinkMarkup(string(inner)))...), end
		} else if inner, end, ok := underlineAt(text, at); ok {
			shown, at = append(shown, []rune(withoutInlineMarkup(string(inner)))...), end
		} else if inner, end, ok := codeAt(text, at); ok {
			shown, at = append(shown, inner...), end
		} else {
			shown, at = append(shown, text[at]), at+1
		}
	}
	return string(shown)
}

// withoutLinkMarkup draws each [text](url) link as its text, leaving any other mark as it is.
func withoutLinkMarkup(source string) string {
	text := []rune(source)
	var shown []rune
	for at := 0; at < len(text); {
		if inner, end, _, ok := linkAt(text, at); ok {
			shown, at = append(shown, inner...), end
		} else {
			shown, at = append(shown, text[at]), at+1
		}
	}
	return string(shown)
}

// linkAt is the [text](url) link at, its text, where it ends and its URL: an http(s) URL
// without spaces.
func linkAt(text []rune, at int) ([]rune, int, string, bool) {
	if text[at] != '[' {
		return nil, 0, "", false
	}
	close := slices.Index(text[at+1:], ']')
	if close <= 0 {
		return nil, 0, "", false
	}
	close += at + 1
	if close+1 >= len(text) || text[close+1] != '(' {
		return nil, 0, "", false
	}
	end := slices.Index(text[close+2:], ')')
	if end < 0 {
		return nil, 0, "", false
	}
	end += close + 2
	url := string(text[close+2 : end])
	if !(strings.HasPrefix(url, "https://") || strings.HasPrefix(url, "http://")) || strings.ContainsFunc(url, isSpace) {
		return nil, 0, "", false
	}
	return text[at+1 : close], end + 1, url, true
}

// MarkdownLink is a [text](url) link of a line: its text as drawn, and its URL.
type MarkdownLink struct {
	Text, URL string
}

// MarkdownLinks are the line's [text](url) links, in order.
func MarkdownLinks(source string) []MarkdownLink {
	text := []rune(source)
	var targets []MarkdownLink
	for at := 0; at < len(text); {
		if inner, end, url, ok := linkAt(text, at); ok {
			targets, at = append(targets, MarkdownLink{withoutInlineMarkup(string(inner)), url}), end
		} else if _, end, ok := codeAt(text, at); ok {
			at = end
		} else {
			at++
		}
	}
	return targets
}

func boldAt(text []rune, at int) ([]rune, int, bool) {
	if at+2 >= len(text) || text[at] != '*' || text[at+1] != '*' || isSpace(text[at+2]) {
		return nil, 0, false
	}
	for end := at + 3; end+1 < len(text); end++ {
		if text[end-1] == '\n' {
			break
		}
		if !isSpace(text[end-1]) && text[end] == '*' && text[end+1] == '*' {
			return text[at+2 : end], end + 2, true
		}
	}
	return nil, 0, false
}

func underlineAt(text []rune, at int) ([]rune, int, bool) {
	if !runesAt(text, at, "<u>") {
		return nil, 0, false
	}
	for end := at + 3; end < len(text); end++ {
		if runesAt(text, end, "</u>") {
			return text[at+3 : end], end + 4, true
		}
	}
	return nil, 0, false
}

func runesAt(text []rune, at int, s string) bool {
	return string(text[at:min(len(text), at+len(s))]) == s
}

func codeAt(text []rune, at int) ([]rune, int, bool) {
	if text[at] != '`' {
		return nil, 0, false
	}
	for end := at + 1; end < len(text); end++ {
		if text[end] == '`' {
			return text[at+1 : end], end + 1, end > at+1
		}
	}
	return nil, 0, false
}

// InlineSpan is a **bold** or `code` span of a line, in runes, its marks included.
type InlineSpan struct {
	Start, End int
	Bold       bool
}

// MarkWidth is how many runes each of the span's two marks takes.
func (s InlineSpan) MarkWidth() int {
	if s.Bold {
		return 2
	}
	return 1
}

// InlineSpans are the line's bold and code spans, as withoutInlineMarkup finds them.
func InlineSpans(source string) []InlineSpan {
	text := []rune(source)
	var spans []InlineSpan
	for at := 0; at < len(text); {
		if _, end, ok := boldAt(text, at); ok {
			spans, at = append(spans, InlineSpan{at, end, true}), end
		} else if _, end, ok := codeAt(text, at); ok {
			spans, at = append(spans, InlineSpan{at, end, false}), end
		} else {
			at++
		}
	}
	return spans
}

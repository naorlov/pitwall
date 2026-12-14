package gdoc

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"pitwall/internal/difflib"
)

// Conflict is a part of the Doc the agent changed that someone else changed too since it was read,
// or that the pane can't find in the Doc: their lines, and what the agent made of them.
type Conflict struct {
	Base, Ours, Theirs []string
}

// hunk turns base[I1:I2] into ours[J1:J2], over the lines that hold text.
type hunk struct{ I1, I2, J1, J2 int }

func hunks(base, ours []string) []hunk {
	var found []hunk
	for _, code := range difflib.New(base, ours, false).OpCodes() {
		switch {
		case code.Tag == "replace" && code.I2-code.I1 == code.J2-code.J1:
			// Line by line, so that a conflict on one line holds back only that line.
			for k := range code.I2 - code.I1 {
				found = append(found, hunk{code.I1 + k, code.I1 + k + 1, code.J1 + k, code.J1 + k + 1})
			}
		case code.Tag != "equal":
			found = append(found, hunk{code.I1, code.I2, code.J1, code.J2})
		}
	}
	return found
}

// alignment is, for each line of a text, the line of another it is the same line as, else -1.
func alignment(from, to []string) []int {
	mapped := slices.Repeat([]int{-1}, len(from))
	for _, code := range difflib.New(from, to, false).OpCodes() {
		if code.Tag == "equal" {
			for k := range code.I2 - code.I1 {
				mapped[code.I1+k] = code.J1 + k
			}
		}
	}
	return mapped
}

// withUnderlines puts <u>…</u> around the runs doc has underlined, in the Markdown export of it, which
// drops underline. A run is wrapped only where its line holds it once.
func withUnderlines(markdown string, doc Document) string {
	lines := strings.Split(markdown, "\n")
	var lineAt []int
	var texts []string
	for i, line := range lines {
		if strings.TrimSpace(line) != "" {
			lineAt, texts = append(lineAt, i), append(texts, PlainText(ParseLine(line).Text))
		}
	}
	var withText []Paragraph
	var paragraphTexts []string
	for _, paragraph := range doc.Paragraphs {
		if text := PlainText(paragraph.Text); text != "" {
			withText, paragraphTexts = append(withText, paragraph), append(paragraphTexts, text)
		}
	}
	for k, p := range alignment(texts, paragraphTexts) {
		if p < 0 {
			continue
		}
		for _, run := range withText[p].UnderlinedRuns {
			lines[lineAt[k]] = wrapUnderlined(lines[lineAt[k]], strings.TrimSpace(run))
		}
	}
	return strings.Join(lines, "\n")
}

// wrapUnderlined finds run in a Markdown line, where the export may have escaped its punctuation.
func wrapUnderlined(line, run string) string {
	if run == "" {
		return line
	}
	var pattern strings.Builder
	for _, r := range run {
		if unicode.IsPunct(r) || unicode.IsSymbol(r) {
			pattern.WriteString(`\\?`)
		}
		pattern.WriteString(regexp.QuoteMeta(string(r)))
	}
	found := regexp.MustCompile(pattern.String()).FindAllStringIndex(line, 2)
	if len(found) != 1 {
		return line
	}
	return line[:found[0][0]] + "<u>" + line[found[0][0]:found[0][1]] + "</u>" + line[found[0][1]:]
}

func plainTexts(lines []string) []string {
	texts := make([]string, len(lines))
	for i, line := range lines {
		texts[i] = PlainText(ParseLine(line).Text)
	}
	return texts
}

// batchUpdateRequests are the Docs API requests that make the agent's changes from base to ours in doc,
// leaving out, as conflicts, those to lines doc no longer has as they were in base.
func batchUpdateRequests(base, ours string, doc Document, theirs string) ([]map[string]any, []Conflict) {
	baseLines, ourLines := NonBlankLines(base), NonBlankLines(ours)
	var withText []Paragraph
	var paragraphTexts []string
	for _, paragraph := range doc.Paragraphs {
		if text := PlainText(paragraph.Text); text != "" {
			withText = append(withText, paragraph)
			paragraphTexts = append(paragraphTexts, text)
		}
	}
	paragraphOf := alignment(plainTexts(baseLines), paragraphTexts)
	theirLines := NonBlankLines(theirs)
	theirLineOf := alignment(baseLines, theirLines)
	var requests []map[string]any
	var conflicts []Conflict
	found := hunks(baseLines, ourLines)
	for _, h := range slices.Backward(found) {
		old := paragraphOf[h.I1:h.I2]
		anchor := -1
		if h.I1 > 0 {
			anchor = paragraphOf[h.I1-1]
		}
		contiguous := !slices.Contains(old, -1) && (h.I1 == 0 || anchor >= 0 || len(old) > 0)
		for k := 1; contiguous && k < len(old); k++ {
			contiguous = old[k] == old[k-1]+1
		}
		if !contiguous {
			conflicts = append(conflicts, Conflict{baseLines[h.I1:h.I2], ourLines[h.J1:h.J2], theirsBetween(theirLineOf, theirLines, h)})
			continue
		}
		var paragraphs []Paragraph
		for _, index := range old {
			paragraphs = append(paragraphs, withText[index])
		}
		var after *Paragraph
		switch {
		case len(paragraphs) > 0:
			after = &paragraphs[len(paragraphs)-1]
		case anchor >= 0:
			after = &withText[anchor]
		}
		lastInBody := len(doc.Paragraphs) > 0 && len(paragraphs) > 0 && paragraphs[len(paragraphs)-1].End == doc.Paragraphs[len(doc.Paragraphs)-1].End
		var firstInBody *Paragraph
		if len(doc.Paragraphs) > 0 {
			firstInBody = &doc.Paragraphs[0]
		}
		requests = append(requests, hunkRequests(paragraphs, ourLines[h.J1:h.J2], after, firstInBody, lastInBody)...)
	}
	return requests, conflicts
}

// theirsBetween are their lines in place of the hunk's base lines: those between the last line
// before it and the first after it that both texts still share.
func theirsBetween(theirLineOf []int, theirLines []string, h hunk) []string {
	from, to := 0, len(theirLines)
	for i := h.I1 - 1; i >= 0; i-- {
		if theirLineOf[i] >= 0 {
			from = theirLineOf[i] + 1
			break
		}
	}
	for i := h.I2; i < len(theirLineOf); i++ {
		if theirLineOf[i] >= 0 {
			to = theirLineOf[i]
			break
		}
	}
	if from > to {
		return nil
	}
	return theirLines[from:to]
}

// hunkRequests replace paragraphs with lines, adding the lines beyond them after `after`, or at the
// start of the body without it, and deleting the paragraphs beyond the lines. They run from the end of
// the hunk to its start, so each request's indexes still hold when it runs.
func hunkRequests(paragraphs []Paragraph, lines []string, after, firstInBody *Paragraph, lastInBody bool) []map[string]any {
	var requests []map[string]any
	paired := min(len(paragraphs), len(lines))
	if added := lines[paired:]; len(added) > 0 {
		parsed := make([]Line, len(added))
		texts := make([]string, len(added))
		for i, line := range added {
			parsed[i] = ParseLine(line)
			texts[i] = parsed[i].Text
		}
		at, start, inherited := 1, 1, firstInBody != nil && firstInBody.Bullet
		text := strings.Join(texts, "\n") + "\n"
		if after != nil {
			at, start, inherited = after.End-1, after.End, after.Bullet
			text = "\n" + strings.Join(texts, "\n")
		}
		requests = append(requests, insertText(at, text))
		for _, line := range parsed {
			requests = append(requests, paragraphRequests(start, line, -1, inherited)...)
			start += UTF16Len(line.Text) + 1
		}
	}
	for i := len(paragraphs) - 1; i >= paired; i-- {
		paragraph := paragraphs[i]
		if i == len(paragraphs)-1 && lastInBody {
			// The body's last newline can't be deleted, so the one before it goes instead.
			requests = append(requests, deleteRange(paragraph.Start-1, paragraph.End-1))
		} else {
			requests = append(requests, deleteRange(paragraph.Start, paragraph.End))
		}
	}
	for i := paired - 1; i >= 0; i-- {
		paragraph, line := paragraphs[i], ParseLine(lines[i])
		if paragraph.End-1 > paragraph.Start {
			requests = append(requests, deleteRange(paragraph.Start, paragraph.End-1))
		}
		if line.Text != "" {
			requests = append(requests, insertText(paragraph.Start, line.Text))
		}
		requests = append(requests, paragraphRequests(paragraph.Start, line, paragraph.Heading, paragraph.Bullet)...)
	}
	return requests
}

// paragraphRequests style a paragraph at start just given line's text: its heading, unless it already has
// it, its bullet, and its inline styles over styles it took from the text around it.
func paragraphRequests(start int, line Line, heading int, bullet bool) []map[string]any {
	length := UTF16Len(line.Text)
	whole := textRange(start, start+max(length, 1))
	var requests []map[string]any
	if line.Heading != heading {
		requests = append(requests, map[string]any{"updateParagraphStyle": map[string]any{
			"range": whole, "paragraphStyle": map[string]string{"namedStyleType": namedStyle(line.Heading)}, "fields": "namedStyleType",
		}})
	}
	switch {
	case line.List != NotList && !bullet:
		requests = append(requests, map[string]any{"createParagraphBullets": map[string]any{"range": whole, "bulletPreset": bulletPreset(line.List)}})
	case line.List == NotList && bullet:
		requests = append(requests, map[string]any{"deleteParagraphBullets": map[string]any{"range": whole}})
	}
	if length == 0 {
		return requests
	}
	requests = append(requests, map[string]any{"updateTextStyle": map[string]any{
		"range": textRange(start, start+length), "textStyle": map[string]any{}, "fields": "bold,italic,underline,link",
	}})
	for _, span := range line.Styles {
		style, fields := map[string]any{}, []string{}
		if span.Bold {
			style["bold"], fields = true, append(fields, "bold")
		}
		if span.Italic {
			style["italic"], fields = true, append(fields, "italic")
		}
		if span.Underline {
			style["underline"], fields = true, append(fields, "underline")
		}
		if span.Link != "" {
			style["link"], fields = map[string]string{"url": span.Link}, append(fields, "link")
		}
		if len(fields) > 0 && span.End > span.Start {
			requests = append(requests, map[string]any{"updateTextStyle": map[string]any{
				"range": textRange(start+span.Start, start+span.End), "textStyle": style, "fields": strings.Join(fields, ","),
			}})
		}
	}
	return requests
}

func bulletPreset(kind ListKind) string {
	switch kind {
	case Numbered:
		return "NUMBERED_DECIMAL_ALPHA_ROMAN"
	case Checkbox:
		return "BULLET_CHECKBOX"
	}
	return "BULLET_DISC_CIRCLE_SQUARE"
}

func textRange(start, end int) map[string]int {
	return map[string]int{"startIndex": start, "endIndex": end}
}

func insertText(at int, text string) map[string]any {
	return map[string]any{"insertText": map[string]any{"location": map[string]int{"index": at}, "text": text}}
}

func deleteRange(start, end int) map[string]any {
	return map[string]any{"deleteContentRange": map[string]any{"range": textRange(start, end)}}
}

// merge3 is ours with the changes theirs made to base that ours didn't make too; where both changed the
// same lines, ours stays, and the lines are given as a conflict.
func merge3(base, ours, theirs []string) ([]string, []Conflict) {
	ourHunks, theirHunks := hunks(base, ours), hunks(base, theirs)
	overlaps := func(a, b hunk) bool {
		return max(a.I1, b.I1) < min(a.I2, b.I2) || a.I1 == b.I1 ||
			a.I1 == a.I2 && b.I1 < a.I1 && a.I1 < b.I2 || b.I1 == b.I2 && a.I1 < b.I1 && b.I1 < a.I2
	}
	var merged []string
	var conflicts []Conflict
	at, o, t := 0, 0, 0
	for o < len(ourHunks) || t < len(theirHunks) {
		switch {
		case o < len(ourHunks) && t < len(theirHunks) && overlaps(ourHunks[o], theirHunks[t]):
			// The overlapping hunks of both sides make one region; ours stays in it.
			lo, hi := min(ourHunks[o].I1, theirHunks[t].I1), max(ourHunks[o].I2, theirHunks[t].I2)
			firstOurs, firstTheirs := o, t
			for grew := true; grew; {
				grew = false
				for o < len(ourHunks) && ourHunks[o].I1 <= hi && (ourHunks[o].I1 < hi || ourHunks[o].I1 == ourHunks[o].I2) {
					hi, o, grew = max(hi, ourHunks[o].I2), o+1, true
				}
				for t < len(theirHunks) && theirHunks[t].I1 <= hi && (theirHunks[t].I1 < hi || theirHunks[t].I1 == theirHunks[t].I2) {
					hi, t, grew = max(hi, theirHunks[t].I2), t+1, true
				}
			}
			merged = append(merged, base[at:lo]...)
			ourRegion := applyHunks(base, ours, ourHunks[firstOurs:o], lo, hi)
			merged = append(merged, ourRegion...)
			conflicts = append(conflicts, Conflict{base[lo:hi], ourRegion, applyHunks(base, theirs, theirHunks[firstTheirs:t], lo, hi)})
			at = hi
		case t >= len(theirHunks) || o < len(ourHunks) && ourHunks[o].I1 <= theirHunks[t].I1:
			h := ourHunks[o]
			merged = append(append(merged, base[at:h.I1]...), ours[h.J1:h.J2]...)
			at, o = h.I2, o+1
		default:
			h := theirHunks[t]
			merged = append(append(merged, base[at:h.I1]...), theirs[h.J1:h.J2]...)
			at, t = h.I2, t+1
		}
	}
	return append(merged, base[at:]...), conflicts
}

// applyHunks is base[lo:hi] with a side's hunks in that region made.
func applyHunks(base, side []string, sideHunks []hunk, lo, hi int) []string {
	var lines []string
	at := lo
	for _, h := range sideHunks {
		lines = append(append(lines, base[at:h.I1]...), side[h.J1:h.J2]...)
		at = h.I2
	}
	return append(lines, base[at:hi]...)
}

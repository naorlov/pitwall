package plans

import (
	"reflect"
	"testing"
)

func TestLinesJoinWrappedParagraphsAndListItems(t *testing.T) {
	got := Lines("# Plan\n\nalpha\nbeta\n\n- one\n  two\n- three\n", true)
	want := []Line{{"# Plan", false, "", 0, 1}, {"", false, "", 1, 2}, {"alpha beta", false, "", 2, 4}, {"", false, "", 4, 5}, {"- one two", false, "", 5, 7}, {"- three", false, "", 7, 8}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestEachListItemStartsALineOfItsOwn(t *testing.T) {
	got := texts(Lines("Intro\n- item\n  continued\n* other\n+ plus\n1) first\nwrapped\n2. two\n   more\n@3 graph\n○ commit\nnot joined\n", true))
	want := []string{"Intro", "- item continued", "* other", "+ plus", "1) first wrapped", "2. two more", "@3 graph", "○ commit", "not joined"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestHeadingsQuotesAndTableRowsTakeNoContinuation(t *testing.T) {
	got := texts(Lines("# A\nb\n> q\nr\n| a |\n| b |\nc\n> d\n", true))
	want := []string{"# A", "b", "> q", "r", "| a |", "| b |", "c", "> d"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

func TestCodeFencesAreLeftOutAndCodeIsNeverJoined(t *testing.T) {
	got := Lines("para\n```go\ncode one\ncode two\n```\nafter\n~~~\n", true)
	want := []Line{{"para", false, "", 0, 1}, {"code one", true, "go", 2, 3}, {"code two", true, "go", 3, 4}, {"after", false, "", 5, 6}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

func TestWithoutJoiningEachSourceLineIsALine(t *testing.T) {
	got := texts(Lines("alpha\nbeta   \n\n- one\n  two\r\n", false))
	want := []string{"alpha", "beta", "", "- one", "  two"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q", got)
	}
}

func texts(lines []Line) []string {
	var found []string
	for _, line := range lines {
		found = append(found, line.Text)
	}
	return found
}

func TestShortQuoteStopsAtTheFirstSentence(t *testing.T) {
	for item, want := range map[string]string{
		"Keep the plan apart. It is long.": "Keep the plan apart. …",
		"Why? Because.":                    "Why? …",
		"One sentence only.":               "One sentence only.",
		"e.g. this. That":                  "e.g. …",
		"Version 1.2 is out":               "Version 1.2 is out",
		"No end":                           "No end",
	} {
		if got := ShortQuote(item); got != want {
			t.Errorf("ShortQuote(%q) = %q, want %q", item, got, want)
		}
	}
}

func TestLineMovedToFindsTheSameOrTheClosestText(t *testing.T) {
	items := []string{"# Plan", "## Decision", "Keep the plan apart from the status file.", "Keep the plan apart from the status.", "x", "Keep the plan apart from the status."}
	line := "Keep the plan apart from the status."
	for _, c := range []struct {
		index int
		items []string
		want  int
		found bool
	}{
		{4, items, 3, true},
		{0, items, 3, true},
		{5, items, 5, true},
		{2, items[:3], 2, true},
		{2, items[:2], 0, false},
	} {
		if got, found := LineMovedTo(line, c.index, c.items); got != c.want || found != c.found {
			t.Errorf("from %d in %q: %d %v, want %d %v", c.index, c.items, got, found, c.want, c.found)
		}
	}
}

func TestMentionedLinesAreInPlanOrder(t *testing.T) {
	if got := MentionedLines("@5 and @3, @3 again, @9 and @2", 3, 4); !reflect.DeepEqual(got, []int{0, 2}) {
		t.Errorf("got %v", got)
	}
	if got := MentionedLines("nothing", 1, 3); got != nil {
		t.Errorf("got %v", got)
	}
}

func TestUnderTickedItemByLineMarksWhatIsNestedUnderATickedItem(t *testing.T) {
	text := "- [x] Settled?\n  - why\n\n    more\n  ```\n  code\n  ```\n  - [ ] still open\n- [ ] Open?\n  - why\n- [x] Last\n# Heading\n  indented"
	lines := Lines(text, true)
	var under []string
	for index, marked := range UnderTickedItemByLine(lines) {
		if marked {
			under = append(under, lines[index].Text)
		}
	}
	if want := []string{"  - why", "    more", "  - [ ] still open"}; !reflect.DeepEqual(under, want) {
		t.Errorf("got %q, want %q", under, want)
	}
}

func TestStyleLine(t *testing.T) {
	for _, c := range []struct {
		source string
		code   bool
		text   string
		style  Style
	}{
		{"1. **Keep it** in `<id>.plan`, as `**` reads.", false, "  1. Keep it in <id>.plan, as ** reads.", 0},
		{"# Plan", false, "Plan", Bold | Underline},
		{"## **Decision**", false, "Decision", Bold | Underline},
		{"### Order of work", false, "Order of work", Bold},
		{"#### Playback", false, "Playback", Bold | Dim},
		{"###### Deepest", false, "Deepest", Bold | Dim},
		{"- [ ] Keep every approved plan?", false, "  ○ Keep every approved plan?", 0},
		{"  - [x] Name of the file", false, "    ✓ Name of the file", Dim},
		{"* item", false, "  • item", 0},
		{"> a quote ", false, "  │ a quote", Dim},
		{"│ ○ graph row  ", false, "  │ ○ graph row", 0},
		{"  indented text  ", false, "  indented text", 0},
		{"** not bold**", false, "  ** not bold**", 0},
		{"  x = 1", true, "    x = 1", Dim},
	} {
		if text, style := StyleLine(c.source, c.code); text != c.text || style != c.style {
			t.Errorf("StyleLine(%q) = %q %v, want %q %v", c.source, text, style, c.text, c.style)
		}
	}
}

func TestALineEndingInALineBreakIsNotJoinedToTheNext(t *testing.T) {
	got := texts(Lines("simple text  \nunderline\\\n*just italics*\n**bold**\n", true))
	want := []string{"simple text", "underline\\", "*just italics* **bold**"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestUnderlineTagsAreNotShown(t *testing.T) {
	if got := withoutInlineMarkup("an <u>underlined **word**</u> and <u>an open one"); got != "an underlined word and <u>an open one" {
		t.Errorf("got %q", got)
	}
}

package status

import (
	"strings"
	"testing"
)

// outline is the steps as text, each level two spaces further in.
func outline(steps []Step, indent string) string {
	var lines []string
	for _, step := range steps {
		lines = append(lines, indent+"["+step.State+"] "+step.Text)
		if len(step.Substeps) > 0 {
			lines = append(lines, outline(step.Substeps, indent+"  "))
		}
	}
	return strings.Join(lines, "\n")
}

func TestSubstepsNestByComparingEachIndentWithTheOnesAbove(t *testing.T) {
	for _, c := range []struct{ name, steps, want string }{
		{"two spaces a level", "- [~] A\n  - [~] a\n    - [x] a1\n      - [x] a1i\n    - [ ] a2\n  - [ ] b\n- [ ] B",
			"[~] A\n  [~] a\n    [x] a1\n      [x] a1i\n    [ ] a2\n  [ ] b\n[ ] B"},
		{"odd indents", "- [>] A\n   - [>] a\n     - [ ] a1\n   - [ ] b",
			"[>] A\n  [>] a\n    [ ] a1\n  [ ] b"},
		{"an indent between two levels closes up to the shallower", "- [>] A\n  - [>] a\n      - [ ] a1\n    - [ ] a2\n - [ ] b",
			"[>] A\n  [>] a\n    [ ] a1\n    [ ] a2\n  [ ] b"},
		{"a tab reaches the next multiple of four", "- [>] A\n\t- [>] a\n\t  - [ ] a1\n    - [ ] b\n  \t- [ ] c",
			"[>] A\n  [>] a\n    [ ] a1\n  [ ] b\n  [ ] c"},
		{"deeper than three levels reads as the third", "- [>] A\n  - [>] a\n    - [>] a1\n      - [ ] a1i\n        - [ ] a1ii\n      - [ ] a1iii",
			"[>] A\n  [>] a\n    [>] a1\n      [ ] a1i\n      [ ] a1ii\n      [ ] a1iii"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := outline(Parse("# Steps\n"+c.steps+"\n").Steps, ""); got != c.want {
				t.Fatalf("read as\n%s\nnot\n%s", got, c.want)
			}
		})
	}
}

func TestWaitingOnYouFlagsAQuestionNotWrittenAsAnItem(t *testing.T) {
	for _, c := range []struct{ name, waiting, want string }{
		{"a question as a - item", "- Commit it?\n  - Yes\n  - No", ""},
		{"a question as a plain line", "Commit it?\n- Yes\n- No", "text before the first `- ` item, which the pane drops: `Commit it?`"},
		{"options with no question", "  - Yes\n  - No", "options with no `- ` question above them"},
		{"a plain line saying nothing waits", "Nothing at the moment.", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := strings.Join(Parse("# Waiting on you\n"+c.waiting+"\n\n# Steps\n").WaitingOnYouFormatErrors(), "; "); got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

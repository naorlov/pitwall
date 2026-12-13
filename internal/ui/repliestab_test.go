package ui

import (
	"strings"
	"testing"
)

const twoReplies = "## Why are the tests slow?\n\nThe disk.\n\n## Which tab draws it?\n\nThe plan's.\n"

func paneWithReplies(t *testing.T, replies string) *testPane {
	p := newParallelTestPane(t)
	p.WriteSteps(2, "")
	p.Write(p.SessionFile(".replies.md"), replies)
	return p.Open()
}

// showsButNot is a match for a screen holding each of shown and none of hidden.
func showsButNot(shown []string, hidden ...string) func(string) bool {
	return func(text string) bool {
		for _, part := range hidden {
			if strings.Contains(text, part) {
				return false
			}
		}
		return contains(shown...)(text)
	}
}

func (p *testPane) openRepliesTab() {
	p.WaitFor(contains("Replies ·2"))
	p.Type("/replies")
	p.Press("Enter")
}

func TestTheRepliesTabShowsTheNewestReplyFirstAndCtrlYFoldsADismissedOne(t *testing.T) {
	p := paneWithReplies(t, twoReplies)
	p.openRepliesTab()
	text := p.WaitFor(contains("The disk.", "The plan's."))
	if strings.Index(text, "Which tab draws it?") > strings.Index(text, "Why are the tests slow?") {
		t.Fatalf("the older reply is first:\n%s", text)
	}
	p.Press("C-y")
	p.WaitFor(showsButNot([]string{"Replies ·1", "Which tab draws it?", "The disk."}, "The plan's."))
	if dismissed := p.Read(p.SessionFile(".replies.dismissed")); dismissed != "Which tab draws it?\n" {
		t.Fatalf("the dismissed file holds %q", dismissed)
	}
	p.Press("C-y")
	p.WaitFor(contains("Replies ·2", "The plan's."))
}

func TestAReplyCardLetsTypingThroughCtrlYDismissesItAndEnterOpensTheRepliesTab(t *testing.T) {
	p := paneWithReplies(t, "## Why are the tests slow?\n\nThe disk.\n")
	p.WaitFor(contains("╭─ Why are the tests slow? ", "The disk.", "Step 1"))
	p.Type("hello there")
	p.Press("Enter")
	p.WaitFor(contains("Why are the tests slow?"))
	p.inboxIs("hello there\n")
	p.Press("C-y")
	p.WaitFor(showsButNot(nil, "The disk.", "Why are the tests slow?"))
	p.Append(p.SessionFile(".replies.md"), "\n## Which tab draws it?\n\nThe plan's.\n")
	p.WaitFor(contains("╭─ Which tab draws it? "))
	p.Press("Enter")
	p.WaitFor(showsButNot([]string{"The plan's.", "Why are the tests slow?"}, "╭─"))
}

func TestWithSelectionOnEnterOpensTheRepliesTabFromAReplyCardButStillPicksASelectedOption(t *testing.T) {
	p := selectingPane(t)
	p.Append(p.SessionFile(".replies.md"), "## Which tab draws it?\n\nThe plan's.\n")
	p.WaitFor(contains("╭─ Which tab draws it? "))
	p.Press("Enter")
	p.WaitFor(showsButNot([]string{"The plan's."}, "╭─"))

	p = selectingPane(t)
	p.Append(p.SessionFile(".replies.md"), "## Which tab draws it?\n\nThe plan's.\n")
	p.WaitFor(contains("╭─ Which tab draws it? "))
	p.Press("Up", "Up", "Up")
	p.Press("Enter")
	p.WaitFor(contains("▶ blue", "╭─ Which tab draws it? "))
	p.inboxIs(`@4 ("Pick one: › blue")` + "\n")
}

func TestInTheRepliesTabShiftArrowsFoldAndOpenADismissedReplyAndCtrlYResetsItsFold(t *testing.T) {
	p := paneWithReplies(t, twoReplies)
	p.openRepliesTab()
	p.WaitFor(contains("The plan's."))
	p.Press("C-y")
	p.WaitFor(showsButNot([]string{"Replies ·1"}, "The plan's."))
	p.Press("S-Right")
	p.WaitFor(contains("Replies ·1", "The plan's."))
	p.Press("S-Left")
	p.WaitFor(showsButNot(nil, "The plan's."))
	p.Press("C-y")
	p.WaitFor(contains("Replies ·2", "The plan's."))
	p.Press("S-Left")
	p.WaitFor(showsButNot([]string{"Replies ·2"}, "The plan's."))
}

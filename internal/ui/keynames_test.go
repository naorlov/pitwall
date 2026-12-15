package ui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

func TestAShortcutTypedInTheRussianLayoutBecomesTheShortcutOfTheEnglishKeyInTheSamePlace(t *testing.T) {
	for sent, want := range map[string]string{
		// The kitty keyboard protocol, with the English key reported, without it, and with Shift.
		"\x1b[1077::116;5u": "ctrl+t",
		"\x1b[1077;5u":      "ctrl+t",
		"\x1b[1077;6u":      "ctrl+shift+t",
		"\x1b[1083;5u":      "ctrl+k",
		// Alt as Escape and the letter, as a terminal without the protocol sends it.
		"\x1bн": "alt+y",
		"\x1bН": "alt+shift+y",
		// Typing, and shortcuts already on English keys, stay as they are.
		"е":           "е",
		"Е":           "Е",
		"\x1b[116;5u": "ctrl+t",
		"\x14":        "ctrl+t",
		"\x1b[1;5A":   "ctrl+up",
	} {
		msgs, err := decodeTyping(sent)
		if err != nil || len(msgs) != 1 {
			t.Fatalf("%q decodes as %v, %v", sent, msgs, err)
		}
		msg := tea.KeyPressMsg(shortcutOnEnglishKey(uv.Key(msgs[0].(tea.KeyPressMsg))))
		if got := KeyOf(msg).Name; got != want {
			t.Errorf("%q is %q, not %q", sent, got, want)
		}
	}
}

func TestCyrillicTypedWithoutCtrlOrAltKeepsItsText(t *testing.T) {
	msgs, _ := decodeTyping("привет")
	var typed string
	for _, msg := range msgs {
		typed += KeyOf(tea.KeyPressMsg(shortcutOnEnglishKey(uv.Key(msg.(tea.KeyPressMsg))))).Text
	}
	if typed != "привет" {
		t.Fatalf("typed %q", typed)
	}
}

package ui

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
)

// keyBytes are what tmux sends for the key names its send-keys takes, as an xterm does.
var keyBytes = map[string]string{
	"Enter": "\r", "Escape": "\x1b", "BSpace": "\x7f", "Tab": "\t", "BTab": "\x1b[Z", "Space": " ",
	"Up": "\x1b[A", "Down": "\x1b[B", "Right": "\x1b[C", "Left": "\x1b[D",
	"Home": "\x1b[1~", "End": "\x1b[4~", "DC": "\x1b[3~",
	// Shift+Enter as the kitty keyboard protocol sends it, and Alt+Enter as Escape and Enter.
	"S-Enter": "\x1b[13;2u", "M-Enter": "\x1b\r",
	"PageUp": "\x1b[5~", "PPage": "\x1b[5~", "PageDown": "\x1b[6~", "NPage": "\x1b[6~",
}

var arrowFinals = map[string]string{"Up": "A", "Down": "B", "Right": "C", "Left": "D"}

// The xterm modifier parameter of S-, M- and C- and their sums.
var modifierParameters = map[string]int{"S-": 2, "M-": 3, "M-S-": 4, "C-": 5, "C-S-": 6, "C-M-": 7}

func bytesOfKey(key string) string {
	if bytes, ok := keyBytes[key]; ok {
		return bytes
	}
	if m := regexp.MustCompile(`^((?:[CMS]-)+)(Up|Down|Right|Left)$`).FindStringSubmatch(key); m != nil {
		if parameter, ok := modifierParameters[m[1]]; ok {
			return fmt.Sprintf("\x1b[1;%d%s", parameter, arrowFinals[m[2]])
		}
	}
	if letter, ok := strings.CutPrefix(key, "C-S-"); ok && len(letter) == 1 {
		// As the kitty keyboard protocol sends it, which tells it apart from C- alone.
		return fmt.Sprintf("\x1b[%d;6u", letter[0])
	}
	if letter, ok := strings.CutPrefix(key, "C-"); ok && len(letter) == 1 {
		return string(rune(letter[0] & 0x1f))
	}
	if letter, ok := strings.CutPrefix(key, "M-"); ok && len(letter) == 1 {
		return "\x1b" + letter
	}
	return key
}

// decodeTyping is what the pane receives for text typed into its terminal: its runes as keys, and any
// mouse report in it as the mouse.
func decodeTyping(text string) ([]tea.Msg, error) {
	var decoder uv.EventDecoder
	var msgs []tea.Msg
	for buf := []byte(text); len(buf) > 0; {
		n, event := decoder.Decode(buf)
		if n == 0 {
			return nil, fmt.Errorf("can't decode %q", buf)
		}
		buf = buf[n:]
		switch event := event.(type) {
		case uv.KeyPressEvent:
			msgs = append(msgs, tea.KeyPressMsg(event))
		case uv.MouseClickEvent:
			msgs = append(msgs, tea.MouseClickMsg(event))
		case uv.MouseReleaseEvent:
			msgs = append(msgs, tea.MouseReleaseMsg(event))
		case uv.MouseMotionEvent:
			msgs = append(msgs, tea.MouseMotionMsg(event))
		case uv.MouseWheelEvent:
			msgs = append(msgs, tea.MouseWheelMsg(event))
		default:
			return nil, fmt.Errorf("%q decodes as %T, which a terminal doesn't send as typing", text, event)
		}
	}
	return msgs, nil
}

// englishKeyOfCyrillic is the key of the English (US) layout on the same place as each letter of the Russian and
// Ukrainian layouts, for terminals that don't report it themselves.
var englishKeyOfCyrillic = map[rune]rune{
	'й': 'q', 'ц': 'w', 'у': 'e', 'к': 'r', 'е': 't', 'н': 'y', 'г': 'u', 'ш': 'i', 'щ': 'o', 'з': 'p', 'х': '[', 'ъ': ']', 'ї': ']',
	'ф': 'a', 'ы': 's', 'і': 's', 'в': 'd', 'а': 'f', 'п': 'g', 'р': 'h', 'о': 'j', 'л': 'k', 'д': 'l', 'ж': ';', 'э': '\'', 'є': '\'',
	'я': 'z', 'ч': 'x', 'с': 'c', 'м': 'v', 'и': 'b', 'т': 'n', 'ь': 'm', 'б': ',', 'ю': '.', 'ё': '`',
}

// shortcutOnEnglishKey turns a Ctrl or Alt shortcut typed in a layout that isn't Latin, such as Ctrl+е
// in the Russian one, into the shortcut on the same key of the English (US) layout, Ctrl+T, as the
// pane's shortcuts and the agent's are named. Keys without Ctrl or Alt are returned unchanged.
func shortcutOnEnglishKey(key uv.Key) uv.Key {
	if key.Mod&(uv.ModCtrl|uv.ModAlt) == 0 || key.Code <= unicode.MaxASCII {
		return key
	}
	english := key.BaseCode
	if english == 0 || english > unicode.MaxASCII {
		english = englishKeyOfCyrillic[unicode.ToLower(key.Code)]
	}
	if english == 0 {
		return key
	}
	if unicode.IsUpper(key.Code) {
		key.Mod |= uv.ModShift
	}
	key.Code, key.BaseCode, key.ShiftedCode, key.Text = english, 0, 0, ""
	return key
}

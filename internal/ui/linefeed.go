package ui

import (
	"bytes"
	"os"

	"github.com/charmbracelet/x/ansi"
)

// LineFeedAsIndWriter wraps the renderer's output, sending each line feed as IND (ESC D). The
// renderer moves down a row with a bare line feed and counts on the column staying put, but a
// terminal in newline mode (LNM, ANSI mode 20), such as bb.app's (xterm.js with convertEol), also
// returns the carriage, and resetting the mode would leave the terminal changed after the program
// exits. IND moves down and keeps the column in any mode.
type LineFeedAsIndWriter struct{ *os.File }

func (t LineFeedAsIndWriter) Write(p []byte) (int, error) {
	if bytes.IndexByte(p, '\n') < 0 {
		return t.File.Write(p)
	}
	if _, err := t.File.Write(bytes.ReplaceAll(p, []byte{'\n'}, []byte(ansi.Index))); err != nil {
		return 0, err
	}
	return len(p), nil
}

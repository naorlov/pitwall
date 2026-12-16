package ui

import (
	"io"
	"os"
	"testing"

	"charm.land/cvt"
	"github.com/charmbracelet/x/ansi"
)

func TestLineFeedsKeepTheColumnInATerminalInNewlineMode(t *testing.T) {
	terminal := cvt.NewEmulator(20, 4)
	terminal.WriteString(ansi.SetMode(ansi.ModeLineFeedNewLine))
	pipeRead, pipeWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipeRead.Close()
	if _, err := (LineFeedAsIndWriter{pipeWrite}).Write([]byte(ansi.CursorPosition(5, 1) + "ab\nc")); err != nil {
		t.Fatal(err)
	}
	pipeWrite.Close()
	written, _ := io.ReadAll(pipeRead)
	terminal.Write(written)
	if cell := terminal.CellAt(6, 1); cell == nil || cell.Content != "c" {
		t.Fatalf("the cell after the line feed isn't below where it left off:\n%s", terminal.String())
	}
}

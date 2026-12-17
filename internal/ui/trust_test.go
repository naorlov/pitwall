package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pitwall/internal/agents"
)

// claudesTrustQuestion is Claude Code's question before it works in a folder it hasn't been told to
// trust, its cursor on the choice that exits.
const claudesTrustQuestion = `Accessing workspace:\r\n/tmp/folder\r\nQuick safety check: Is this a project you created or one you trust?\r\n`

// trustQuestionRecorder stands in for an agent asking whether to trust its folder, with choices as
// its two choices: ↓ and ↑ move its ❯ between them, drawn again in full, and every key it is sent is
// kept in keys. With moves false, its cursor stays put.
func trustQuestionRecorder(question string, choices [2]string, keys string, moves bool) string {
	draw := func(cursor int) string {
		lines := question
		for i, choice := range choices {
			mark := "  "
			if i == cursor {
				mark = "❯ "
			}
			lines += mark + choice + `\r\n`
		}
		return fmt.Sprintf(`printf '\033[2J\033[H%s'`, lines)
	}
	if !moves {
		return fmt.Sprintf(`stty raw -echo; %s; cat > %q`, draw(0), keys)
	}
	return fmt.Sprintf(`stty raw -echo; %s; cursor=0; while key=$(dd bs=1 count=1 2>/dev/null); do printf '%%s' "$key" >> %q; case "$key" in A) cursor=0; %s;; B) cursor=1; %s;; esac; done`,
		draw(0), keys, draw(0), draw(1))
}

func TestNoRequestIsTypedIntoAClaudeAskingWhetherToTrustItsFolderAndThePaneSaysSo(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	keys := filepath.Join(p.scratchDir, "keys")
	p.OpenWithClaude(trustQuestionRecorder(claudesTrustQuestion, [2]string{"No, exit", "Yes, I trust this folder"}, keys, false))
	p.SetClaudeStatus("idle")
	p.WaitFor(contains("Claude asks whether to trust this folder"))
	p.Press("Escape")
	p.Type("use a dataclass")
	p.Press("Enter")
	p.Advance(5 * time.Second)
	p.Rows()
	time.Sleep(100 * time.Millisecond)
	p.Rows()
	if typed, _ := os.ReadFile(keys); len(typed) > 0 {
		t.Fatalf("typed into Claude while it asked about trust: %q", typed)
	}
	if !strings.Contains(p.Read(p.SessionFile(".inbox")), "use a dataclass") {
		t.Fatal("the request didn't wait in the inbox")
	}
	if !strings.Contains(strings.Join(p.model.status.WaitingOnYou, "\n"), "/trust") {
		t.Fatalf("Waiting on you doesn't name /trust: %q", p.model.status.WaitingOnYou)
	}
}

func TestSlashTrustMovesClaudesCursorToTheTrustingChoiceBeforePressingEnter(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	keys := filepath.Join(p.scratchDir, "keys")
	p.OpenWithClaude(trustQuestionRecorder(claudesTrustQuestion, [2]string{"No, exit", "Yes, I trust this folder"}, keys, true))
	p.WaitFor(contains("asks whether to trust this folder"))
	p.Press("Escape")
	p.Type("/trust")
	p.Press("Enter")
	for deadline := time.Now().Add(5 * time.Second); !strings.HasSuffix(readText(keys), "\r"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("Enter never pressed; keys sent: %q", readText(keys))
		}
		p.Advance(50 * time.Millisecond)
		p.Rows()
	}
	if sent := readText(keys); sent != "\x1b[B\r" && sent != "\x1bOB\r" {
		t.Fatalf("keys sent: %q, not one ↓ then Enter", sent)
	}
}

func TestSlashTrustPressesEnterAtOnceWhenKimisCursorIsOnTheTrustingChoice(t *testing.T) {
	p := newParallelTestPane(t)
	keys := filepath.Join(p.scratchDir, "keys")
	p.OpenWithAgent("kimi", agents.KimiPendingSessionID, trustQuestionRecorder(`Trust this project?\r\n/tmp/folder\r\n`, [2]string{"Trust and continue", "Exit"}, keys, true))
	p.WaitFor(contains("Kimi asks whether to trust this folder"))
	p.Press("C-t")
	p.Type("/trust")
	p.Press("Enter")
	for deadline := time.Now().Add(5 * time.Second); readText(keys) != "\r"; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("keys sent: %q, not Enter alone", readText(keys))
		}
		p.Advance(time.Second)
		p.Rows()
	}
}

func TestSlashTrustGivesUpWithoutEnterWhenTheCursorWontMove(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	keys := filepath.Join(p.scratchDir, "keys")
	p.OpenWithClaude(trustQuestionRecorder(claudesTrustQuestion, [2]string{"No, exit", "Yes, I trust this folder"}, keys, false))
	p.WaitFor(contains("asks whether to trust this folder"))
	p.Press("Escape")
	p.Type("/trust")
	p.Press("Enter")
	for range 10 {
		p.Advance(time.Second)
		p.Rows()
		time.Sleep(20 * time.Millisecond)
	}
	p.WaitFor(contains("/trust couldn't reach"))
	if sent := readText(keys); strings.Contains(sent, "\r") || strings.Count(sent, "B") != trustKeysAtMost {
		t.Fatalf("keys sent: %q", sent)
	}
}

func readText(path string) string {
	text, _ := os.ReadFile(path)
	return string(text)
}

func TestAutoTrustHomeAnswersTheTrustQuestionInTheHomeDirectory(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.Write(p.Transcript("home"), fmt.Sprintf(`{"type": "user", "cwd": %q}`+"\n", homeDir()))
	keys := filepath.Join(p.scratchDir, "keys")
	p.OpenWithClaude(trustQuestionRecorder(claudesTrustQuestion, [2]string{"No, exit", "Yes, I trust this folder"}, keys, true))
	p.model.autoTrust = "home"
	for deadline := time.Now().Add(5 * time.Second); !strings.HasSuffix(readText(keys), "\r"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("Enter never pressed; keys sent: %q", readText(keys))
		}
		p.Advance(50 * time.Millisecond)
		p.Rows()
	}
}

func TestAutoTrustHomeLeavesAnotherDirectoryToTheUser(t *testing.T) {
	p := newParallelTestPane(t)
	p.WriteSteps(1, "")
	p.Write(p.Transcript("work"), `{"type": "user", "cwd": "/work/app"}`+"\n")
	keys := filepath.Join(p.scratchDir, "keys")
	p.OpenWithClaude(trustQuestionRecorder(claudesTrustQuestion, [2]string{"No, exit", "Yes, I trust this folder"}, keys, true))
	p.model.autoTrust = "home"
	p.WaitFor(contains("asks whether to trust this folder"))
	for range 5 {
		p.Advance(time.Second)
		p.Rows()
		time.Sleep(20 * time.Millisecond)
	}
	if sent := readText(keys); sent != "" {
		t.Fatalf("keys sent outside home: %q", sent)
	}
}

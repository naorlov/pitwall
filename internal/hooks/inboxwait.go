package hooks

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"pitwall/internal/handover"
	"pitwall/internal/state"
)

// InboxWait waits until the session's inbox has something in it, then takes the requests out and
// prints them. The agent runs it in the background, so Claude Code wakes the session with them.
// Meanwhile it hands over the next comment on a plan or an artifact once the last is answered.
func InboxWait(sessionID string, stdout io.Writer) int {
	if state.PanePastesRequests() {
		fmt.Fprintln(stdout, "The pitwall pane types the user's requests into this session's input: there is nothing to wait for.")
		return 0
	}
	path := state.StatusFile(sessionID)
	pidFile := state.SessionFile(path, "waiter.pid")
	inbox := state.SessionFile(path, "inbox")
	os.WriteFile(pidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644)
	cleanUp := func() {
		os.Remove(pidFile)
		os.Remove(inbox + ".taken")
	}
	defer cleanUp()
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		handover.Comments(path, time.Now())
		if info, err := os.Stat(inbox); err == nil && info.Size() > 0 {
			break
		}
		select {
		case <-signals:
			return 1
		case <-ticker.C:
		}
	}
	// Renaming first means a line the pane appends meanwhile lands in a fresh inbox, not lost.
	if os.Rename(inbox, inbox+".taken") != nil {
		return 1
	}
	taken, _ := os.ReadFile(inbox + ".taken")
	fmt.Fprintf(stdout, "%s\n%s", InboxHeader, taken)
	if delivered, err := os.OpenFile(state.SessionFile(path, "delivered"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644); err == nil {
		delivered.Write(taken)
		delivered.Close()
	}
	return 0
}

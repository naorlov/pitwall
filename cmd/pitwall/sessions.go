package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"pitwall/internal/sessionlist"
)

// printSessions prints the sessions of the working directory, newest first: as JSON, or else
// tab-separated for scripts, or in aligned columns on a terminal.
func printSessions(all, asJSON bool) int {
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "pitwall sessions:", err)
		return 1
	}
	if asJSON {
		return printJSON(sessionsJSON(sessionlist.In(dir, all)))
	}
	info, _ := os.Stdout.Stat()
	writeSessions(os.Stdout, sessionlist.In(dir, all), info != nil && info.Mode()&os.ModeCharDevice != 0, time.Now())
	return 0
}

func writeSessions(out io.Writer, sessions []sessionlist.Session, aligned bool, now time.Time) {
	if aligned {
		columns := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		fmt.Fprintln(columns, "SESSION\tAGENT\tACTIVE\tSTEPS\t?\t\tTITLE\tGOAL")
		out = columns
		defer columns.Flush()
	}
	for _, session := range sessions {
		active := session.LastActive.Format(time.RFC3339)
		if aligned {
			active = sessionlist.Ago(session.LastActive, now)
		}
		mark := ""
		switch {
		case !session.Resumable:
			mark = "not here"
		case session.Live:
			mark = "live"
		}
		fields := []string{session.ID, session.Agent, active, fmt.Sprintf("%d/%d", session.StepsDone, session.StepCount),
			strconv.Itoa(session.QuestionCount), mark, oneLine(session.Title), oneLine(session.Goal)}
		fmt.Fprintln(out, strings.Join(fields, "\t"))
	}
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

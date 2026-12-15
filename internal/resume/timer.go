package resume

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"pitwall/internal/statesync"
)

// The timer runs `pitwall resume-fire <session id>` once, at the wait's end, so a session resumes
// with no pane running: a transient systemd timer on Linux, a launchd agent on macOS that the run
// removes.
func timerName(sessionID string) string { return "pitwall-resume-" + sessionID }

func launchAgentFile(sessionID string) string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", timerName(sessionID)+".plist")
}

func armTimer(sessionID string, at time.Time) error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	env := statesync.TimerEnvironment()
	stopTimer(sessionID)
	if runtime.GOOS == "darwin" {
		file := launchAgentFile(sessionID)
		os.MkdirAll(filepath.Dir(file), 0o755)
		if err := os.WriteFile(file, []byte(launchAgent(sessionID, binary, at.Local().Truncate(time.Minute).Add(time.Minute), env)), 0o644); err != nil {
			return err
		}
		return run("launchctl", "bootstrap", "gui/"+strconv.Itoa(os.Getuid()), file)
	}
	args := []string{"--user", "--unit=" + timerName(sessionID), "--collect", "--timer-property=AccuracySec=5s",
		"--on-active=" + strconv.Itoa(max(int(time.Until(at).Seconds()), 1)) + "s"}
	for _, name := range slices.Sorted(maps.Keys(env)) {
		args = append(args, "--setenv="+name+"="+env[name])
	}
	return run("systemd-run", append(args, binary, "resume-fire", sessionID)...)
}

func stopTimer(sessionID string) {
	if runtime.GOOS == "darwin" {
		os.Remove(launchAgentFile(sessionID))
		run("launchctl", "bootout", "gui/"+strconv.Itoa(os.Getuid())+"/"+timerName(sessionID))
		return
	}
	run("systemctl", "--user", "stop", timerName(sessionID)+".timer")
}

// RemoveFiredTimer removes what is left of the timer once it has run: on macOS its launchd agent, which
// would otherwise fire again on the same date a year on.
func RemoveFiredTimer(sessionID string) {
	if runtime.GOOS == "darwin" {
		stopTimer(sessionID)
	}
}

func launchAgent(sessionID, binary string, at time.Time, env map[string]string) string {
	var variables strings.Builder
	for _, name := range slices.Sorted(maps.Keys(env)) {
		fmt.Fprintf(&variables, "\t\t<key>%s</key>\n\t\t<string>%s</string>\n", escapeXML(name), escapeXML(env[name]))
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>resume-fire</string>
		<string>%s</string>
	</array>
	<key>StartCalendarInterval</key>
	<dict>
		<key>Month</key>
		<integer>%d</integer>
		<key>Day</key>
		<integer>%d</integer>
		<key>Hour</key>
		<integer>%d</integer>
		<key>Minute</key>
		<integer>%d</integer>
	</dict>
	<key>EnvironmentVariables</key>
	<dict>
%s	</dict>
</dict>
</plist>
`, timerName(sessionID), escapeXML(binary), escapeXML(sessionID), at.Month(), at.Day(), at.Hour(), at.Minute(), variables.String())
}

func escapeXML(text string) string {
	var escaped bytes.Buffer
	xml.EscapeText(&escaped, []byte(text))
	return escaped.String()
}

func run(name string, args ...string) error {
	output, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), cmp.Or(strings.TrimSpace(string(output)), err.Error()))
	}
	return nil
}

// pitwall shows an agent session's live status beside it, and answers the agent's hooks.
package main

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"pitwall/internal/agents"
	"pitwall/internal/artifacts"
	"pitwall/internal/childterm"
	"pitwall/internal/hooks"
	"pitwall/internal/install"
	"pitwall/internal/later"
	"pitwall/internal/layout"
	"pitwall/internal/plans"
	"pitwall/internal/projects"
	"pitwall/internal/ratelimits"
	"pitwall/internal/resume"
	"pitwall/internal/selfupdate"
	"pitwall/internal/state"
	"pitwall/internal/statesync"
	"pitwall/internal/status"
	"pitwall/internal/ui"
)

// lineFeedAsIndWriter wraps the renderer's output, sending each line feed as IND (ESC D). The
// renderer moves down a row with a bare line feed and counts on the column staying put, but a
// terminal in newline mode (LNM, ANSI mode 20), such as bb.app's (xterm.js with convertEol), also
// returns the carriage, and resetting the mode would leave the terminal changed after pitwall exits.
// IND moves down and keeps the column in any mode.
type lineFeedAsIndWriter struct{ *os.File }

func (t lineFeedAsIndWriter) Write(p []byte) (int, error) {
	if bytes.IndexByte(p, '\n') < 0 {
		return t.File.Write(p)
	}
	if _, err := t.File.Write(bytes.ReplaceAll(p, []byte{'\n'}, []byte(ansi.Index))); err != nil {
		return 0, err
	}
	return len(p), nil
}

const usage = `usage: pitwall [<session id> | --resume [<session id>]]
       pitwall claude|kimi|pi [--resume [<session id>]]
       pitwall sessions [--all] [--json]
       pitwall --version | version [--json]
       pitwall setup [--dry-run] [--json]
       pitwall update [--yes] [--dry-run] [--json]
       pitwall switch release|homebrew|aur|npm|source [--yes] [--dry-run] [--json]
       pitwall uninstall [--keep-binary] [--purge] [--yes] [--dry-run] [--json]
       pitwall doctor [--fix] [--yes] [--json]
       pitwall help maintenance
       pitwall gate [--agent claude|kimi|pi]
       pitwall start [--agent claude|kimi|pi]
       pitwall statusline [-- <command>]
       pitwall inbox-wait <session id>
       pitwall queue [--session <session id>] [--old] [--range <base>..<source>] [--line-text <text>] <file>:<line>[-<line>]
       pitwall queue [--session <session id>] [--open <fold key>]...
       pitwall paths [<session id>]
       pitwall quota
       pitwall project move <from> <to>
       pitwall migrate [--force]
       pitwall sync [init <remote> | settings [on|off] | timer [on|off]]
       pitwall status --progress|--stop-reasons
       pitwall status|replies|plans|artifacts|changes --json [--session <session id>]
       pitwall later --json
       pitwall plan approve|reject|stash [--session <session id>] [--note <text>] <name>
       pitwall replies dismiss [--session <session id>] <question>
       pitwall later add
       pitwall revisions --json [--side base|source] <repo>
       pitwall screen [--session <session id>] [--size <columns>x<rows>] [--tab <tab>] [--keys <key>,...] [--ansi]
       pitwall range [--session <session id>] [--default] [--base <revision>] [--source <revision>] [--exact|--fork] [--swap] <repo>

Shows an agent session's live status, plans, changes and ideas put off for later, and takes
requests for it. With no session id, inside Rex it follows the Claude Code, Kimi Code or pi
session in another pane of its tab; in tmux, the Claude Code in another pane of
its window. With none beside it, it starts Claude Code itself, in the working directory, or Kimi
Code when only kimi is on the PATH, and shows the agent's own screen in a tab named after it; the
agent ends with the pane, and /agent puts another in its place. It starts pi only when asked. With
neither on the PATH, it follows the session whose status was written last.

  <session id>  follow that session: a Claude Code or pi session id, or Kimi Code's session_<uuid>
  --resume      start Claude Code itself on the working directory's last session; with a session
                id, start that session's agent on it, in the directory it last worked in
  claude, kimi, pi
                start that agent itself, on a new session or, with --resume, the directory's last
                or the one named
  sessions      print the working directory's past sessions, newest first, to resume: tab-separated,
                or in columns on a terminal, or as JSON; --all adds those whose agent's record isn't here
  version       print the version, or the commit of a source build; with --json, also the install
                kind (clone, release, homebrew, aur, npm) and path, the state dir's layout and the
                latest release
  setup         point Claude Code's hooks, status line, CLAUDE.md import and plugins, Kimi Code's
                and pi's config, and the links in ~/.claude/bin and on the PATH at this install
  update        update the install its own kind's way: a clone pulls and installs again, a release
                or npm install takes the latest release, Homebrew's runs brew upgrade; then set it
                up again. Open panes take the new code with /update
  switch        move the install to another kind: install the new one beside it, set it up, check
                it answers, then move the old one aside, or on failure point everything back
  uninstall     undo what setup did, copying each config file into a backup folder first, and
                remove the install; --keep-binary leaves it for a package manager to remove,
                --purge removes the state dir too
  doctor        check the install and say how to fix each problem; --fix sets it up again
  help maintenance
                the rules for an agent asked to update or repair pitwall
  gate          the Stop, PreToolUse and PostToolUse hook
  start         the SessionStart hook
  statusline    Claude Code's status line command: keeps the rate limits it is given for the pane,
                then runs <command>, the status line it wraps, on the same input; prints only
                what that prints
  inbox-wait    wait for requests queued in the pane, and print them
  queue         queue the comment on stdin, on lines of a file, for the session, as one typed on
                lines of a diff in the pane: --old for lines of a diff's old side, --range for
                the revisions it compares, --line-text for the first line as the editor shows it.
                On a plan under review or an artifact, the comment joins its comments, as one typed
                in the Plan or Artifacts tab, for the session that owns it, which needs no
                --session while it runs, else for the session given, which takes it over. With no
                lines named, queue the request on stdin, each @N in it followed by its item's text
                as status --json numbers them, with the same --open folds
  paths         print the session's status file and folders, and its project's: this session's
                ($CLAUDE_CODE_SESSION_ID or $KIMI_CODE_SESSION_ID) with no session id; the Later
                list is that of the project of the directory it runs in
  project move  move the plans, artifacts, Later list and sessions of one project into another,
                merging them, as when a repo's origin changes; each is named by the project's
                name, a remote's URL or a checkout's path
  migrate       move this machine's state dir, laid out as before session folders, into a folder
                per project; it refuses while a pane or an agent session runs, unless --force,
                as for a copy of the state dir that XDG_STATE_HOME names
  sync          commit the state dir's Later lists, plans, artifacts and settings, take the
                remote's changes and push: the state dir is a git repo's working tree
    init        make the state dir a repo with <remote> as its origin, and sync
    settings    share the panes' settings with other machines, on, or keep settings.local.json
                to this one, off; this machine's choice, kept in the repo's own config
    timer       sync every two minutes, on, from a launchd agent on macOS and a systemd user
                timer elsewhere; off stops it
  status        print the progress line of the status on stdin, with --progress; with
                --stop-reasons, why a subagent may not stop with that file, a reason a line
  --json        print what a tab of the pane shows of the session as JSON, for another front end:
                status, its lines numbered as @N names them, with --open <fold key> for each fold
                opened; replies; plans; artifacts, with --versions for each version's text;
                changes, --scope since_review|uncommitted|commits|branch, with diffs; later, the
                Later list of the directory's project. The session is this one with no --session
  plan          approve, reject or stash the session's plan under review <name>, as /build,
                /reject and /stash do, and tell the agent, with --note after it; a stashed plan
                goes in the Later list of the project of the directory it runs in
  replies dismiss  dismiss the session's reply to <question>, as /dismiss does
  later add     add the idea on stdin to the Later list of the directory's project
  revisions     print as JSON what /base or /source offers in <repo>: its branches, jj bookmarks,
                tags and recent commits, each a name and a label, with the files on disk first
                for --side source
  range         change the session's range of the branch scope in <repo>, which the pane shows
                too, as /base, /source, /scope branch exact|default and Ctrl+R in their menu do:
                --default first goes back to the defaults, --exact compares the two ends and
                --fork from where the source forked, and --swap, last, swaps base and source
  screen        print the session's pane as it would draw it, 100x30 unless --size, on --tab, after the
                keys pressed in turn, named as tmux names them (M-p, C-b, S-Down, Enter) or Rex does
                (alt+p, ctrl+b, shift+down, enter), any other name typed; with --ansi in colour. It
                runs on a copy of the session's project folder, so it changes nothing, sends nothing
                typed, and syncs no Google Doc; widgets do run, to show their output
  gdoc login    sign in to Google, through your own Google Cloud project's OAuth client, for /gdoc
  -h, --help    show this`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		return view("", "", "")
	}
	switch args[0] {
	case "--resume":
		if len(args) == 1 {
			return view("", "claude", ui.ResumeLastSession)
		}
		if len(args) == 2 {
			return view("", agents.SessionAgent(args[1]), args[1])
		}
	case "claude", "kimi", "pi":
		switch {
		case len(args) == 1:
			return view("", args[0], "")
		case len(args) == 2 && args[1] == "--resume":
			return view("", args[0], ui.ResumeLastSession)
		case len(args) == 3 && args[1] == "--resume":
			if agents.SessionAgent(args[2]) != args[0] {
				fmt.Fprintf(os.Stderr, "pitwall: %s is no %s session\n", args[2], args[0])
				return 2
			}
			return view("", args[0], args[2])
		}
	case "sessions":
		if rest := slices.DeleteFunc(slices.Clone(args[1:]), func(arg string) bool { return arg == "--all" || arg == "--json" }); len(rest) == 0 {
			return printSessions(slices.Contains(args, "--all"), slices.Contains(args, "--json"))
		}
	case "-h", "--help":
		fmt.Println(usage)
		return 0
	case "--version":
		if len(args) == 1 {
			fmt.Println(install.VersionString())
			return 0
		}
	case "version":
		return versionCommand(args[1:])
	case "setup":
		return setupCommand(args[1:])
	case "uninstall":
		return uninstallCommand(args[1:])
	case "update":
		return updateCommand(args[1:])
	case "switch":
		return switchCommand(args[1:])
	case "doctor":
		return doctorCommand(args[1:])
	case "help":
		if len(args) == 2 && args[1] == "maintenance" {
			fmt.Println(maintenanceHelp)
			return 0
		}
	case "gate":
		agent, ok := agents.ByName(agentName(args))
		if !ok {
			fmt.Fprintf(os.Stderr, "pitwall gate: no agent named %q\n", agentName(args))
			return 2
		}
		// A state dir a newer pitwall laid out is left alone: the agent works on, unwatched.
		if layout.ReadOnlyMessage() != "" {
			io.Copy(io.Discard, os.Stdin)
			return 0
		}
		return hooks.Gate(agent, os.Stdin, os.Stdout, os.Stderr)
	case "start":
		if layout.ReadOnlyMessage() != "" {
			io.Copy(io.Discard, os.Stdin)
			return 0
		}
		return hooks.Start(agentName(args), os.Stdin, os.Stdout)
	case "statusline":
		if len(args) == 1 || args[1] == "--" {
			return statusLine(args[min(len(args), 2):], os.Stdin, os.Stdout, os.Stderr)
		}
	case "resume-fire":
		if len(args) == 2 {
			if path := state.StatusFile(args[1]); state.Exists(path) {
				resume.Fire(path, time.Now())
			}
			resume.RemoveFiredTimer(args[1])
			return 0
		}
	case "inbox-wait":
		if len(args) == 2 {
			return hooks.InboxWait(args[1], os.Stdout)
		}
	case "queue":
		return queue(args[1:], os.Stdin)
	case "quota":
		if len(args) == 1 {
			return printQuota()
		}
	case "paths":
		if len(args) <= 2 {
			return printPaths(args[1:])
		}
	case "project":
		if len(args) == 4 && args[1] == "move" {
			return moveProject(args[2], args[3])
		}
	case "migrate":
		if len(args) == 1 || len(args) == 2 && args[1] == "--force" {
			return migrate(len(args) == 2)
		}
	case "sync":
		if code, ok := syncCommand(args[1:]); ok {
			return code
		}
	case "status":
		if slices.Contains(args, "--progress") {
			text, _ := io.ReadAll(os.Stdin)
			fmt.Println(status.Parse(string(text)).Progress())
			return 0
		}
		if slices.Contains(args, "--stop-reasons") {
			text, _ := io.ReadAll(os.Stdin)
			for _, reason := range status.Parse(string(text)).SubagentStopReasons() {
				fmt.Println(reason)
			}
			return 0
		}
		if code, ok := readCommand(args[0], args[1:]); ok {
			return code
		}
	case "replies", "plans", "artifacts", "later", "changes":
		code, ok := readCommand(args[0], args[1:])
		switch {
		case !ok && args[0] == "replies":
			code, ok = repliesCommand(args[1:])
		case !ok && args[0] == "later":
			code, ok = laterCommand(args[1:], os.Stdin)
		}
		if ok {
			return code
		}
	case "plan":
		return planCommand(args[1:])
	case "revisions":
		if code, ok := revisionsCommand(args[1:]); ok {
			return code
		}
	case "range":
		return rangeCommand(args[1:])
	case "screen":
		return screenCommand(args[1:])
	case "gdoc":
		if code, ok := gdocCommand(args[1:]); ok {
			return code
		}
	default:
		if strings.HasPrefix(args[0], "-") {
			fmt.Fprintf(os.Stderr, "pitwall: unknown option %s\n\n%s\n", args[0], usage)
			return 2
		}
		if len(args) == 1 {
			return view(args[0], "", "")
		}
	}
	fmt.Fprintln(os.Stderr, usage)
	return 2
}

// view shows the session's pane; with no session id, that of the agent beside the pane, or else of an
// agent the pane starts itself, on a session of its own or on the one resume names (see startAgent),
// in the directory that session last worked in. The agent is the one named, or with none Claude Code,
// or Kimi Code when only it is on the PATH.
func view(sessionID, agent, resumeSessionID string) int {
	if message := layout.ReadOnlyMessage(); message != "" {
		fmt.Fprintln(os.Stderr, message)
		return 1
	}
	if code, stop := checkSetup(); stop {
		return code
	}
	if _, err := layout.MigrateWhenSafe(state.Dir(), layout.Known, projects.RunningPanesAndSessions); err != nil {
		fmt.Fprintln(os.Stderr, "pitwall:", err)
	}
	child, adoptedPath, adoptedAgentName, err := adoptedAgent()
	if err != nil {
		fmt.Fprintln(os.Stderr, "pitwall:", err)
		return 1
	}
	if child != nil {
		defer func() { child.End() }()
		sessionID, agent = state.SessionIDOf(adoptedPath), adoptedAgentName
	}
	if sessionID == "" && agent == "" {
		sessionID = cmp.Or(agents.RexAgentSessionID(), agents.TmuxAgentSessionID())
	}
	if agent == "" {
		agent = agentOnPath()
	}
	if child == nil && sessionID == "" && agent != "" {
		dir, err := os.Getwd()
		if resumeSessionID != "" && resumeSessionID != ui.ResumeLastSession {
			if dir = agents.SessionCwd(resumeSessionID); dir == "" {
				err = fmt.Errorf("no session %s on this machine", resumeSessionID)
			}
		}
		if err == nil {
			child, sessionID, err = startAgent(agent, agent, dir, resumeSessionID)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "pitwall:", err)
			return 1
		}
		defer func() { child.End() }()
	}
	path, err := agents.StatusFileToShow(sessionID)
	if err != nil {
		fmt.Fprintln(os.Stderr, "pitwall:", err)
		return 1
	}
	if os.Getenv("REX_BLOCK") != "" {
		// Rex picks a pane's tab icon by the app id a program reports and has no pitwall
		// artwork, so the viewer borrows top's.
		fmt.Print("\x1b]7501;state=idle:app=top\x07")
	}
	var model *ui.Model
	if child != nil {
		model = ui.NewWithAgent(path, child, agent)
		model.StartAgent = func(agent, dir, resumeSessionID string) (*childterm.Child, string, error) {
			return startAgent(agent, agent, dir, resumeSessionID)
		}
		// /agent may have put another agent in the one started here's place.
		defer func() { child = model.StartedAgent() }()
	} else {
		model = ui.New(path)
	}
	model.FetchKimiRateLimits = func() (ratelimits.Reading, bool) {
		return ratelimits.FetchKimi(&http.Client{Timeout: 8 * time.Second}, agents.KimiDir(), time.Now())
	}
	model.FetchPiKimiRateLimits = func() (ratelimits.Reading, bool) {
		return ratelimits.FetchKimiForPi(&http.Client{Timeout: 8 * time.Second}, agents.PiAgentDir(), time.Now())
	}
	// PITWALL_PPROF=localhost:6060 serves Go's profiles, for `go tool pprof http://localhost:6060/debug/pprof/profile`.
	if address := os.Getenv("PITWALL_PPROF"); address != "" {
		go http.ListenAndServe(address, nil)
	}
	program := tea.NewProgram(model, tea.WithOutput(lineFeedAsIndWriter{os.Stdout}))
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGUSR1)
	go func() {
		for range signals {
			program.Send(ui.RebuildMsg{})
		}
	}()
	// Recorded only once SIGUSR1 is handled, which would otherwise end the pane.
	defer selfupdate.RecordPane(ui.CloneDir())()
	// A terminal that hung up fails the last write, and has nobody left to tell.
	if _, err := program.Run(); err != nil && !ui.TerminalHungUp() {
		fmt.Fprintln(os.Stderr, "pitwall:", err)
		return 1
	}
	if err := model.RestartIfReloadRequested(); err != nil {
		fmt.Fprintln(os.Stderr, "pitwall: restart:", err)
		return 1
	}
	return 0
}

// agentOnPath is the agent a bare pitwall starts: claude, or kimi when only it is on the PATH, or "".
func agentOnPath() string {
	for _, agent := range []string{"claude", "kimi"} {
		if _, err := exec.LookPath(agent); err == nil {
			return agent
		}
	}
	return ""
}

// moveProject moves the project from into to, and says what moved.
func moveProject(fromArg, toArg string) int {
	from, err := projects.ProjectNameFromArg(fromArg)
	if err == nil {
		var to string
		if to, err = projects.ProjectNameFromArg(toArg); err == nil {
			fromDir, toDir := state.ProjectDir(from), state.ProjectDir(to)
			if !state.Exists(fromDir) {
				err = fmt.Errorf("no project %s in %s", from, state.Dir())
			} else {
				var moves projects.Moves
				moves, err = projects.MoveProject(fromDir, toDir)
				projects.TellMovedSessions(fromDir, moves)
				fmt.Printf("Moved %d files and folders from %s into %s.\n", len(moves), fromDir, toDir)
			}
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "pitwall project move:", err)
		return 1
	}
	return 0
}

// migrate moves the state dir's files into a folder per project, and says what it did.
func migrate(force bool) int {
	if running := projects.RunningPanesAndSessions(); len(running) > 0 && !force {
		fmt.Fprintf(os.Stderr, "pitwall migrate: stop these first, so that nothing writes the files it moves:\n  %s\n", strings.Join(running, "\n  "))
		return 1
	}
	migration, err := projects.Migrate(state.Dir())
	fmt.Print(migration.Summary())
	if err != nil {
		fmt.Fprintln(os.Stderr, "pitwall migrate:", err)
		return 1
	}
	return 0
}

// printQuota prints how much of the Kimi Code quota each rate-limit window has used, fetched once with
// Kimi Code's sign-in and once with pi's, so the agent sees the figures without ever reading a token.
func printQuota() int {
	client := &http.Client{Timeout: 8 * time.Second}
	for _, source := range []struct {
		name  string
		fetch func() (ratelimits.Reading, bool)
	}{
		{"Kimi Code", func() (ratelimits.Reading, bool) { return ratelimits.FetchKimi(client, agents.KimiDir(), time.Now()) }},
		{"pi (kimi-coding)", func() (ratelimits.Reading, bool) {
			return ratelimits.FetchKimiForPi(client, agents.PiAgentDir(), time.Now())
		}},
	} {
		reading, ok := source.fetch()
		if !ok {
			fmt.Printf("%s: no reading\n", source.name)
			continue
		}
		for _, window := range reading.Windows {
			fmt.Printf("%s: %.0f%% of %s, resets %s\n", source.name, window.UsedPercent, window.Name, window.ResetsAt.Local().Format("15:04 Jan 2"))
		}
	}
	return 0
}

// printPaths prints where the session's files are, and its project's.
func printPaths(args []string) int {
	id := cmp.Or(strings.Join(args, ""), os.Getenv("CLAUDE_CODE_SESSION_ID"), os.Getenv("KIMI_CODE_SESSION_ID"))
	if id == "" {
		fmt.Fprintln(os.Stderr, "pitwall paths: no session id given, and none in $CLAUDE_CODE_SESSION_ID or $KIMI_CODE_SESSION_ID")
		return 2
	}
	statusFile := state.StatusFile(id)
	fmt.Printf("status file     %s\nsession folder  %s\n", statusFile, filepath.Dir(statusFile))
	if project := state.ProjectDirOf(statusFile); project != "" {
		fmt.Printf("project folder  %s\nplans           %s\nartifacts       %s\n", project, plans.PlansDir(statusFile), artifacts.Dir(statusFile))
	}
	if cwd, err := os.Getwd(); err == nil {
		if ideas := later.IdeasDir(state.Dir(), cwd); ideas != "" {
			fmt.Printf("later           %s\n", ideas)
		}
	}
	return 0
}

// syncCommand runs pitwall sync and its subcommands; ok is false for arguments it doesn't take.
func syncCommand(args []string) (code int, ok bool) {
	fail := func(err error) int {
		fmt.Fprintln(os.Stderr, "pitwall sync:", err)
		return 1
	}
	switch {
	case len(args) == 0:
		outcome, err := statesync.Sync(state.Dir())
		if err == statesync.ErrBusy {
			fmt.Println("Another pitwall sync is running.")
			return 0, true
		}
		fmt.Print(outcome.Summary())
		if err != nil {
			return fail(err), true
		}
		return 0, true
	case len(args) == 2 && args[0] == "init":
		if err := statesync.Init(state.Dir(), args[1]); err != nil {
			return fail(err), true
		}
		fmt.Printf("%s is a git repo with %s as its origin.\n", state.Dir(), args[1])
		return syncCommand(nil)
	case len(args) == 1 && args[0] == "settings":
		if statesync.SettingsFile(state.Dir()) == filepath.Join(state.Dir(), "settings.json") {
			fmt.Println("on: this machine's panes share settings.json with the other machines.")
		} else {
			fmt.Println("off: this machine's panes keep settings.local.json to themselves.")
		}
		return 0, true
	case len(args) == 2 && args[0] == "settings" && (args[1] == "on" || args[1] == "off"):
		if err := statesync.SetSettingsSynced(state.Dir(), args[1] == "on"); err != nil {
			return fail(err), true
		}
		fmt.Printf("Panes started from now on read and write %s.\n", statesync.SettingsFile(state.Dir()))
		return 0, true
	case len(args) == 1 && args[0] == "timer":
		home, _ := os.UserHomeDir()
		if statesync.TimerInstalled(home) {
			fmt.Println("on: this machine syncs every two minutes.")
		} else {
			fmt.Println("off: this machine syncs only when pitwall sync is run.")
		}
		return 0, true
	case len(args) == 2 && args[0] == "timer" && args[1] == "on":
		home, _ := os.UserHomeDir()
		binary, err := os.Executable()
		if err == nil {
			binary, err = filepath.EvalSymlinks(binary)
		}
		if err != nil {
			return fail(err), true
		}
		paths, err := statesync.StartTimer(home, binary)
		for _, path := range paths {
			fmt.Println("Wrote", path)
		}
		if err != nil {
			return fail(err), true
		}
		fmt.Println("This machine syncs every two minutes.")
		return 0, true
	case len(args) == 2 && args[0] == "timer" && args[1] == "off":
		home, _ := os.UserHomeDir()
		if err := statesync.StopTimer(home); err != nil {
			return fail(err), true
		}
		fmt.Println("This machine syncs only when pitwall sync is run.")
		return 0, true
	}
	return 0, false
}

func agentName(args []string) string {
	if i := slices.Index(args, "--agent"); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return "claude"
}

package main

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"

	"pitwall/internal/install"
	"pitwall/internal/layout"
	"pitwall/internal/projects"
	"pitwall/internal/selfupdate"
	"pitwall/internal/state"
)

// version is the release this binary was built as, stamped in with -ldflags "-X main.version=…".
var version string

func init() {
	if version != "" {
		install.Version = version
	}
}

// exitNeedsConfirmation is the exit code of a command that would ask, run with no terminal to ask on.
const exitNeedsConfirmation = 3

const maintenanceHelp = `Maintaining pitwall, for an agent asked to update or repair it

Before anything, run these and tell the user what they found:

  pitwall version --json   the version, the install kind (clone, release, homebrew, aur, npm) and
                           its path, the state dir's layout, and the latest release
  pitwall doctor --json    what is wrong with the install, each problem with the command that fixes it

Updating and repairing may be run when the user asks for them, or when the pane says a release is
out and the user agrees:

  pitwall update --yes        updates the install its own kind's way, then sets it up again
  pitwall doctor --fix --yes  sets up again what setup owns, and touches nothing else

Afterwards, tell the user which open panes need /update to run the new version.

These change more than pitwall's own files, or can't be undone. Ask first under Waiting on you, with
the command's --dry-run output, and run them only once the user says so:

  pitwall uninstall [--keep-binary] [--purge]
  pitwall switch release|homebrew|aur|npm|source
  --purge, which removes the state dir: the plans, artifacts, Later lists and history
  pitwall migrate, which moves an old state dir's files into a folder per project

Never edit pitwall's hooks, its status line or the CLAUDE.md import by hand. Fix them with
pitwall doctor --fix, so that a later uninstall still finds what setup wrote.

Every one of these takes --json, for output a script can read. With no terminal, a command that
would ask prints what it would do and exits with code 3, meaning confirmation is needed; --yes
confirms.`

// isTerminal says whether file is a terminal; /dev/null, which agents give commands as stdin, is a
// character device too, but no terminal.
func isTerminal(file *os.File) bool { return term.IsTerminal(file.Fd()) }

// confirm asks the question on the terminal; with no terminal it says confirmation is needed, and
// the command exits with code 3.
func confirm(question string, defaultYes bool) (bool, error) {
	if !isTerminal(os.Stdin) {
		return false, errNeedsConfirmation
	}
	choices := "[y/N]"
	if defaultYes {
		choices = "[Y/n]"
	}
	fmt.Printf("%s %s ", question, choices)
	answer, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "":
		return defaultYes, nil
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

var errNeedsConfirmation = errors.New("confirmation is needed: run it again with --yes")

// flags splits args into the flags named and the rest, and says whether any other flag was given.
func flags(args []string, known ...string) (set map[string]bool, rest []string, ok bool) {
	set = map[string]bool{}
	for _, arg := range args {
		switch {
		case slices.Contains(known, arg):
			set[arg] = true
		case strings.HasPrefix(arg, "-"):
			return nil, nil, false
		default:
			rest = append(rest, arg)
		}
	}
	return set, rest, true
}

func printReport(report install.Report, dryRun bool) {
	if dryRun && len(report.Changes) > 0 {
		fmt.Println("It would:")
	}
	for _, change := range report.Changes {
		fmt.Println("  " + change)
	}
	for _, note := range report.Notes {
		fmt.Println(note)
	}
}

// fail ends a maintenance command, with code 3 when it needed a confirmation it couldn't ask for.
func fail(command string, err error, asJSON bool, report any) int {
	code := 1
	if errors.Is(err, errNeedsConfirmation) {
		code = exitNeedsConfirmation
	}
	if asJSON {
		printJSON(map[string]any{"error": err.Error(), "needs_confirmation": code == exitNeedsConfirmation, "report": report})
	} else {
		fmt.Fprintf(os.Stderr, "pitwall %s: %v\n", command, err)
	}
	return code
}

type versionInfo struct {
	Version string          `json:"version"`
	Install install.Install `json:"install"`
	Layout  string          `json:"layout"`
	// LayoutWritten is the layout this binary writes.
	LayoutWritten string `json:"layout_written"`
	Latest        string `json:"latest_release,omitempty"`
}

func versionCommand(args []string) int {
	set, rest, ok := flags(args, "--json")
	if !ok || len(rest) > 0 {
		return usageError()
	}
	info := versionInfo{
		Version:       install.VersionString(),
		Install:       install.Current(),
		Layout:        layout.Recorded(state.Dir()),
		LayoutWritten: layout.Current(layout.Known),
		Latest:        install.LatestVersion(time.Hour),
	}
	if set["--json"] {
		printJSON(info)
		return 0
	}
	fmt.Printf("pitwall %s, installed as %s\n", info.Version, info.Install)
	fmt.Printf("state dir layout %s\n", info.Layout)
	if info.Latest != "" {
		fmt.Printf("latest release %s\n", info.Latest)
	}
	return 0
}

func usageError() int {
	fmt.Fprintln(os.Stderr, usage)
	return 2
}

func setupCommand(args []string) int {
	set, rest, ok := flags(args, "--dry-run", "--json")
	if !ok || len(rest) > 0 {
		return usageError()
	}
	current := install.Current()
	if current.Kind == install.Unknown {
		return fail("setup", fmt.Errorf("this binary, %s, belongs to no install: build it in a clone, as build/pitwall", current.Binary), set["--json"], nil)
	}
	options := install.Options{DryRun: set["--dry-run"], Out: os.Stderr}
	report, err := install.Setup(current, options)
	if err == nil && !options.DryRun {
		_, err = layout.MigrateWhenSafe(state.Dir(), layout.Known, projects.RunningPanesAndSessions)
	}
	if err != nil {
		return fail("setup", err, set["--json"], report)
	}
	if set["--json"] {
		printJSON(report)
	} else {
		printReport(report, options.DryRun)
	}
	return 0
}

func uninstallCommand(args []string) int {
	set, rest, ok := flags(args, "--dry-run", "--json", "--keep-binary", "--purge", "--yes")
	if !ok || len(rest) > 0 {
		return usageError()
	}
	current := install.Current()
	options := install.UninstallOptions{Options: install.Options{DryRun: true}, KeepBinary: set["--keep-binary"], Purge: set["--purge"]}
	plan, err := install.Uninstall(current, options)
	if err != nil {
		return fail("uninstall", err, set["--json"], plan)
	}
	if set["--dry-run"] {
		if set["--json"] {
			printJSON(plan)
		} else {
			printReport(plan.Report, true)
		}
		return 0
	}
	if !set["--yes"] {
		if !set["--json"] {
			printReport(plan.Report, true)
		}
		if ok, err := confirm("Uninstall pitwall?", false); !ok {
			return declined("uninstall", err, set["--json"], plan)
		}
		if options.Purge {
			fmt.Printf("--purge also removes the state dir, %s, which holds:\n  %s\n", state.Dir(), strings.Join(install.StateDirContents(), "\n  "))
			if ok, err := confirm("Remove it, and everything in it?", false); !ok {
				return declined("uninstall", err, set["--json"], plan)
			}
		}
	}
	options.DryRun, options.Out = false, os.Stderr
	report, err := install.Uninstall(current, options)
	if err != nil {
		return fail("uninstall", err, set["--json"], report)
	}
	if set["--json"] {
		printJSON(report)
		return 0
	}
	printReport(report.Report, false)
	if report.Backups != "" {
		fmt.Printf("\nBefore editing them, it copied the config files into %s:\n", report.Backups)
		for _, copy := range report.BackedUp {
			fmt.Println("  " + copy)
		}
		fmt.Println("They are there in case an edit went wrong. Once everything works, you may delete the folder.")
	}
	return 0
}

// declined ends a command the user said no to, or that had no terminal to ask on.
func declined(command string, err error, asJSON bool, plan any) int {
	if err != nil {
		return fail(command, err, asJSON, plan)
	}
	fmt.Println("Nothing changed.")
	return 1
}

// updateCommand updates the install its own kind's way. A clone runs install.sh, which pulls it and builds
// it again, as before there were releases.
func updateCommand(args []string) int {
	set, rest, ok := flags(args, "--dry-run", "--json", "--yes")
	if !ok || len(rest) > 0 {
		return usageError()
	}
	current := install.Current()
	if current.Kind == install.Clone {
		if set["--dry-run"] {
			fmt.Printf("It would run install.sh in %s, which pulls the clone, builds it and sets it up.\n", current.Dir)
			return 0
		}
		if err := selfupdate.Install(current.Dir, os.Stdin, os.Stdout, os.Stderr); err != nil {
			var exitError *exec.ExitError
			if errors.As(err, &exitError) {
				return exitError.ExitCode()
			}
			fmt.Fprintln(os.Stderr, "pitwall update:", err)
			return 1
		}
		for _, aside := range install.MovedAsideDirs(install.DefaultDir()) {
			os.RemoveAll(aside)
		}
		fmt.Println("Panes already open run the new code after /update.")
		return 0
	}
	if current.Kind == install.Unknown {
		fmt.Fprintln(os.Stderr, "pitwall update: this binary was not built in a clone of pitwall, nor installed from a release")
		return 1
	}
	plan, err := install.Update(current, install.Options{DryRun: true})
	if err != nil {
		return fail("update", err, set["--json"], plan)
	}
	if set["--dry-run"] || len(plan.Changes) == 0 {
		if set["--json"] {
			printJSON(plan)
		} else {
			printReport(plan, len(plan.Changes) > 0)
		}
		return 0
	}
	if !set["--yes"] {
		if !set["--json"] {
			printReport(plan, true)
		}
		if ok, err := confirm("Update pitwall?", true); !ok {
			return declined("update", err, set["--json"], plan)
		}
	}
	report, err := install.Update(current, install.Options{Out: os.Stderr})
	if err != nil {
		return fail("update", err, set["--json"], report)
	}
	if set["--json"] {
		printJSON(report)
		return 0
	}
	printReport(report, false)
	if panes := selfupdate.OtherPanes(current.Dir); len(panes) > 0 {
		fmt.Printf("%d panes already open run the new version after /update.\n", len(panes))
	}
	return 0
}

var switchKinds = map[string]install.Kind{
	"release": install.Release, "homebrew": install.Homebrew, "aur": install.AUR, "npm": install.NPM, "source": install.Clone,
}

func switchCommand(args []string) int {
	set, rest, ok := flags(args, "--dry-run", "--json", "--yes")
	to, known := switchKinds[strings.Join(rest, " ")]
	if !ok || !known {
		return usageError()
	}
	current := install.Current()
	plan, err := install.Switch(current, to, install.Options{DryRun: true})
	if err != nil || set["--dry-run"] {
		if err != nil {
			return fail("switch", err, set["--json"], plan)
		}
		if set["--json"] {
			printJSON(plan)
		} else {
			printReport(plan, true)
		}
		return 0
	}
	if !set["--yes"] {
		if !set["--json"] {
			printReport(plan, true)
		}
		if ok, err := confirm(fmt.Sprintf("Switch pitwall to the %s install?", rest[0]), false); !ok {
			return declined("switch", err, set["--json"], plan)
		}
	}
	report, err := install.Switch(current, to, install.Options{Out: os.Stderr})
	if err != nil {
		return fail("switch", err, set["--json"], report)
	}
	if set["--json"] {
		printJSON(report)
	} else {
		printReport(report, false)
		fmt.Println("Panes already open run the new install after /update.")
	}
	return 0
}

type doctorReport struct {
	Install  install.Install   `json:"install"`
	Problems []install.Problem `json:"problems"`
	// Panes are the pids of the open panes running from this install, which need /update after an update.
	Panes  []int          `json:"panes"`
	Fixed  bool           `json:"fixed,omitempty"`
	Report install.Report `json:"setup,omitzero"`
}

func doctorCommand(args []string) int {
	set, rest, ok := flags(args, "--json", "--fix", "--yes")
	if !ok || len(rest) > 0 {
		return usageError()
	}
	current := install.Current()
	report := doctorReport{Install: current, Problems: install.Doctor(current), Panes: selfupdate.OtherPanes(current.Dir)}
	if needed := layout.RequiredVersion(state.Dir(), layout.Known); needed != "" {
		report.Problems = append(report.Problems, install.Problem{Check: "layout", Problem: fmt.Sprintf("the state dir is laid out for pitwall %s or newer", needed), Fix: "pitwall update"})
	}
	if set["--fix"] && len(report.Problems) > 0 && current.Kind != install.Unknown {
		if !set["--yes"] {
			if !set["--json"] {
				printProblems(report)
			}
			if ok, err := confirm("Set pitwall up again, to fix these?", true); !ok {
				return declined("doctor", err, set["--json"], report)
			}
		}
		setupReport, err := install.Setup(current, install.Options{Out: os.Stderr})
		if err != nil {
			return fail("doctor", err, set["--json"], report)
		}
		report.Fixed, report.Report = true, setupReport
		report.Problems = install.Doctor(current)
	}
	if set["--json"] {
		printJSON(report)
	} else {
		printProblems(report)
	}
	if len(report.Problems) > 0 {
		return 1
	}
	return 0
}

func printProblems(report doctorReport) {
	if report.Fixed {
		printReport(report.Report, false)
	}
	if len(report.Problems) == 0 {
		fmt.Printf("pitwall, installed as %s, is set up.\n", report.Install)
	}
	for _, problem := range report.Problems {
		fmt.Printf("%s: %s\n  fix: %s\n", problem.Check, problem.Problem, problem.Fix)
	}
	if len(report.Panes) > 0 {
		fmt.Printf("%d other panes run from this install; after an update, each needs /update.\n", len(report.Panes))
	}
}

// checkSetup is the check an interactive run of pitwall, one with a terminal, makes before the pane starts: it sets up an
// install setup never ran for once the user agrees, sets up again after an upgrade, and asks when
// the hooks were taken out. It never runs from a hook, and asks only on a terminal; stop says the
// pane shouldn't start.
func checkSetup() (code int, stop bool) {
	if !isTerminal(os.Stdin) || !isTerminal(os.Stdout) {
		return 0, false
	}
	current := install.Current()
	found, newParts := install.CheckSetupState(current)
	run := func() bool {
		report, err := install.Setup(current, install.Options{Out: os.Stderr})
		if err != nil {
			fmt.Fprintln(os.Stderr, "pitwall setup:", err)
			return false
		}
		printReport(report, false)
		return true
	}
	ask := func(question string) bool {
		for _, change := range install.SetupChanges(current) {
			fmt.Println("  " + change)
		}
		ok, _ := confirm(question, true)
		return ok
	}
	switch found {
	case install.NeverSetUp:
		fmt.Println("pitwall isn't set up for Claude Code yet. Setup would:")
		if !ask("Set it up now?") {
			fmt.Println("Nothing changed. Set it up later with: pitwall setup")
			return 1, true
		}
		if !run() {
			return 1, true
		}
	case install.Upgraded:
		fmt.Printf("pitwall %s sets itself up again after the upgrade.\n", install.VersionString())
		run()
	case install.NewParts:
		fmt.Printf("This pitwall's setup also sets up %s. It would:\n", strings.Join(newParts, ", "))
		if ask("Set it up now?") {
			run()
		}
	case install.HooksGone:
		fmt.Println("pitwall's hooks are gone from ~/.claude/settings.json, so agents won't report to the pane. Setup would:")
		if ask("Put them back?") {
			run()
		} else {
			install.DeclineHooks()
			fmt.Println("pitwall won't ask again; put them back with: pitwall doctor --fix")
		}
	}
	return 0, false
}

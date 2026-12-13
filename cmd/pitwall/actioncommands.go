package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pitwall/internal/changes"
	"pitwall/internal/later"
	"pitwall/internal/plans"
	"pitwall/internal/replies"
	"pitwall/internal/state"
	"pitwall/internal/ui"
)

// The action commands do what a request typed in the pane does, for a front end not written in Go.

// planCommand approves, rejects or stashes a plan under review of the session, as /build, /reject and
// /stash do in the pane, and tells its agent.
func planCommand(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	decision, ok := map[string]string{"approve": "approved", "reject": "rejected", "stash": "stashed"}[args[0]]
	flags := flag.NewFlagSet("plan", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	sessionID := flags.String("session", "", "")
	note := flags.String("note", "", "")
	if !ok || flags.Parse(args[1:]) != nil || flags.NArg() != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	return runAction("plan", func() error {
		statusFile, err := sessionStatusFile(*sessionID)
		if err != nil {
			return err
		}
		planFile := filepath.Join(plans.PlansDir(statusFile), flags.Arg(0)+".md")
		planState, _ := plans.StateOf(planFile)
		if !state.Exists(planFile) || planState != plans.States[".md"] {
			return fmt.Errorf("no plan %s under review in %s", flags.Arg(0), plans.PlansDir(statusFile))
		}
		var sent string
		if decision == "stashed" {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			ideasDir := later.IdeasDir(state.Dir(), cwd)
			if ideasDir == "" {
				return errors.New("the directory it runs in is in no repo, whose Later list would keep the plan")
			}
			if _, sent, err = ui.StashPlan(planFile, ideasDir, *note); err != nil {
				return err
			}
		} else {
			sent = ui.DecidePlan(statusFile, planFile, decision, time.Now())
			if *note != "" {
				_, _, numbered := statusLayout(statusFile, nil)
				sent += " " + ui.ExpandReferences(*note, numbered, nil)
			}
		}
		state.AppendRequest(state.SessionFile(statusFile, "inbox"), sent)
		return nil
	})
}

// laterCommand adds the idea on stdin to the Later list of the project of the directory it runs in.
func laterCommand(args []string, stdin io.Reader) (code int, ok bool) {
	if len(args) != 1 || args[0] != "add" {
		return 0, false
	}
	return runAction("later", func() error {
		cwd, err := os.Getwd()
		if err != nil {
			return err
		}
		ideasDir := later.IdeasDir(state.Dir(), cwd)
		text, _ := io.ReadAll(stdin)
		idea := strings.TrimSpace(string(text))
		switch {
		case ideasDir == "":
			return errors.New("the directory it runs in is in no repo, whose Later list it would go in")
		case idea == "":
			return errors.New("no idea on stdin")
		}
		_, err = later.AddIdea(ideasDir, idea+"\n")
		return err
	}), true
}

// repliesCommand dismisses the reply to the question given, as /dismiss does in the pane.
func repliesCommand(args []string) (code int, ok bool) {
	if len(args) == 0 || args[0] != "dismiss" {
		return 0, false
	}
	flags := flag.NewFlagSet("replies", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	sessionID := flags.String("session", "", "")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 1 {
		return 0, false
	}
	return runAction("replies", func() error {
		statusFile, err := sessionStatusFile(*sessionID)
		if err != nil {
			return err
		}
		return replies.SetDismissed(statusFile, flags.Arg(0), true)
	}), true
}

// rangeCommand changes the session's range of the Branch scope in the repo, as /base, /source,
// /scope branch exact|default and Ctrl+R in their menu do in the pane, which shows it too.
func rangeCommand(args []string) int {
	flags := flag.NewFlagSet("range", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	sessionID := flags.String("session", "", "")
	toDefaults := flags.Bool("default", false, "")
	base := flags.String("base", "", "")
	source := flags.String("source", "", "")
	exact := flags.Bool("exact", false, "")
	fork := flags.Bool("fork", false, "")
	swap := flags.Bool("swap", false, "")
	if flags.Parse(args) != nil || flags.NArg() != 1 || *exact && *fork {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	return runAction("range", func() error {
		statusFile, err := sessionStatusFile(*sessionID)
		if err != nil {
			return err
		}
		// Kept by the repo's root as git names it, as the pane keeps it.
		root := strings.TrimSpace(changes.Git(flags.Arg(0), "rev-parse", "--show-toplevel"))
		if root == "" {
			return fmt.Errorf("no repo at %s", flags.Arg(0))
		}
		return changes.ChangeChosenRange(statusFile, root, func(r *changes.ChosenRange) {
			if *toDefaults {
				*r = changes.ChosenRange{}
			}
			if *base != "" {
				r.Base = *base
			}
			if *source != "" {
				r.Source = *source
			}
			if *exact || *fork {
				r.Exact = *exact
			}
			if *swap {
				r.Swap(changes.BaseRefOf(root, *r))
			}
		})
	})
}

// runAction does what the command asks, and prints why it couldn't.
func runAction(command string, do func() error) int {
	if err := do(); err != nil {
		fmt.Fprintf(os.Stderr, "pitwall %s: %v\n", command, err)
		return 1
	}
	return 0
}

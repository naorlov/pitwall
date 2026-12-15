package main

import (
	"errors"
	"flag"
	"fmt"
	"strings"
)

func checkCommand(args []string) error {
	flags := flag.NewFlagSet("check", flag.ExitOnError)
	version := flags.String("version", "", "the version to release, such as 0.4.28")
	dist := flags.String("dist", "dist", "where the notes are")
	parseFlags(flags, args)
	v, err := ParseVersion(*version)
	if err != nil {
		return err
	}
	problems := CheckCheckout()
	last := lastTag()
	subjects, err := subjectsSince(last)
	if err != nil {
		problems = append(problems, err)
	} else if err := CheckVersion(v, last, subjects); err != nil {
		problems = append(problems, err)
	}
	if err := CheckNotes(*dist); err != nil {
		problems = append(problems, err)
	}
	if len(problems) > 0 {
		var lines []string
		for _, problem := range problems {
			lines = append(lines, "- "+problem.Error())
		}
		return fmt.Errorf("%s can't be released yet:\n%s", v, strings.Join(lines, "\n"))
	}
	fmt.Printf("%s can be released from this checkout.\n", v)
	return nil
}

// CheckCheckout says why this checkout can't be released: not on main, changes not committed, or
// not the same commit as origin's main.
func CheckCheckout() []error {
	var problems []error
	if branch, err := git("rev-parse", "--abbrev-ref", "HEAD"); err != nil {
		problems = append(problems, err)
	} else if branch != "main" {
		problems = append(problems, fmt.Errorf("the checkout is on %s, not main", branch))
	}
	if changes, err := git("status", "--porcelain", "--untracked-files=no"); err != nil {
		problems = append(problems, err)
	} else if changes != "" {
		problems = append(problems, errors.New("the checkout has changes not committed"))
	}
	if _, err := git("fetch", "-q", "origin", "main"); err != nil {
		problems = append(problems, err)
	} else if head, _ := git("rev-parse", "HEAD"); head != mustGit("rev-parse", "origin/main") {
		problems = append(problems, errors.New("main isn't the same commit as origin/main: push or pull first"))
	}
	return problems
}

func mustGit(args ...string) string {
	out, _ := git(args...)
	return out
}

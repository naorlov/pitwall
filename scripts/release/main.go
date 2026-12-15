// Command release builds, checks and publishes pitwall's releases. The Taskfile and CI both run it, so
// a release built by hand and one built in CI come out of the same code, byte for byte.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
)

const usage = `usage: go run ./scripts/release <command> [flags]

  build     cross-build every target into dist/, packed as tarballs, with checksums.txt
  notes     draft dist/notes.md from the commits since the last tag
  check     check that a version may be released from this checkout
  package   write the Homebrew formula, the AUR package and the npm packages for a release
  tag       check, test and build, then tag the release and push the tag for CI to publish
  manual    check, test, build, tag and publish from this machine, for when CI can't run
  publish   publish a built release: GitHub, the tap, the AUR and npm
  verify    rebuild a published release from its tag and compare it, byte for byte
  doctor    check the tools the tasks need are installed, and say how to install any that isn't
  fixture   lay a built release out as GitHub serves it, for install.sh to install from a folder
  install-check  install a published release as a user would, and check it`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	commands := map[string]func([]string) error{
		"build": buildCommand, "notes": notesCommand, "check": checkCommand, "package": packageCommand,
		"tag": tagCommand, "manual": manualCommand, "doctor": doctorCommand, "fixture": fixtureCommand,
		"publish": publishCommand, "verify": verifyCommand, "install-check": installCheckCommand,
	}
	run, ok := commands[os.Args[1]]
	if !ok {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}
	if err := run(os.Args[2:]); err != nil {
		fmt.Fprintln(os.Stderr, "release "+os.Args[1]+":", err)
		os.Exit(1)
	}
}

// parseFlags parses the flags, taking a first argument that isn't a flag as -version, so that
// `task release -- 0.4.28 --untested macos` reads as it's written.
func parseFlags(flags *flag.FlagSet, args []string) {
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") && flags.Lookup("version") != nil {
		args = append(args[1:], "-version", args[0])
	}
	flags.Parse(args)
	if flags.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "release: unexpected %q\n", flags.Args())
		os.Exit(2)
	}
}

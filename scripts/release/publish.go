package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// Channels are where a release is published, in the order they go out: the GitHub release first,
// since every other channel downloads its tarballs.
var Channels = []string{"github", "tap", "aur", "npm"}

const (
	tapRepo = "naorlov/homebrew-pitwall"
	aurRepo = "ssh://aur@aur.archlinux.org/pitwall-bin.git"
)

func publishCommand(args []string) error {
	flags := flag.NewFlagSet("publish", flag.ExitOnError)
	version := flags.String("version", "", "the release's version")
	dist := flags.String("dist", "dist", "where the release was built")
	notes := flags.String("notes", "", "the release notes (default: <dist>/notes.md)")
	to := flags.String("to", strings.Join(Channels, ","), "the channels to publish to")
	dryRun := flags.Bool("dry-run", false, "print what would run, and run nothing")
	parseFlags(flags, args)
	if *notes == "" {
		*notes = filepath.Join(*dist, NotesFile)
	}
	release, err := LoadRelease(*version, *dist)
	if err != nil {
		return err
	}
	return Publish(release, *notes, strings.Split(*to, ","), runner{dryRun: *dryRun})
}

// runner runs the commands that change something outside this checkout, or only prints them.
type runner struct{ dryRun bool }

func (r runner) run(dir string, name string, args ...string) error {
	fmt.Fprintf(os.Stderr, "+ %s%s %s\n", map[bool]string{true: "(dry run) ", false: ""}[r.dryRun], name, strings.Join(args, " "))
	if r.dryRun {
		return nil
	}
	command := exec.Command(name, args...)
	command.Dir = dir
	command.Stdout, command.Stderr = os.Stderr, os.Stderr
	return command.Run()
}

// Publish publishes a built release to each channel named, stopping at the first that fails, so a
// rerun with -to set to the rest finishes it.
func Publish(r Release, notes string, channels []string, run runner) error {
	if _, err := os.Stat(notes); err != nil {
		return err
	}
	packaging := filepath.Join(r.Dist, "packaging")
	if err := os.RemoveAll(packaging); err != nil {
		return err
	}
	if err := WritePackages(r, packaging); err != nil {
		return err
	}
	for _, channel := range channels {
		var err error
		switch strings.TrimSpace(channel) {
		case "github":
			err = publishGitHub(r, notes, run)
		case "tap":
			err = publishTap(r, packaging, run)
		case "aur":
			err = publishAUR(r, packaging, run)
		case "npm":
			err = publishNPM(packaging, run)
		default:
			err = fmt.Errorf("no channel %q; the channels are %s", channel, strings.Join(Channels, ", "))
		}
		if err != nil {
			return fmt.Errorf("publishing to %s: %w", channel, err)
		}
	}
	return nil
}

func publishGitHub(r Release, notes string, run runner) error {
	assets, err := filepath.Glob(filepath.Join(r.Dist, "pitwall_"+r.Version+"_*.tar.gz"))
	if err != nil {
		return err
	}
	args := append([]string{"release", "create", "v" + r.Version, "--verify-tag", "--title", "v" + r.Version, "--notes-file", notes},
		append(assets, filepath.Join(r.Dist, "checksums.txt"))...)
	return run.run("", "gh", args...)
}

// publishTap commits the formula to the tap with the git login gh gives, which in CI is the release
// token and by hand is the user's own.
func publishTap(r Release, packaging string, run runner) error {
	clone, err := os.MkdirTemp("", "pitwall-tap-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(clone)
	steps := [][]string{
		{"gh", "repo", "clone", tapRepo, clone, "--", "-q", "--depth=1"},
		{"mkdir", "-p", filepath.Join(clone, "Formula")},
		{"cp", filepath.Join(packaging, "homebrew", "pitwall.rb"), filepath.Join(clone, "Formula", "pitwall.rb")},
	}
	for _, step := range steps {
		if err := run.run("", step[0], step[1:]...); err != nil {
			return err
		}
	}
	return commitAndPush(clone, "pitwall "+r.Version, run, "Formula/pitwall.rb")
}

// publishAUR pushes the package to the AUR over ssh, with the key registered with the AUR account.
func publishAUR(r Release, packaging string, run runner) error {
	clone, err := os.MkdirTemp("", "pitwall-aur-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(clone)
	if err := run.run("", "git", "clone", "-q", aurRepo, clone); err != nil {
		return err
	}
	files := []string{"PKGBUILD", ".SRCINFO", "pitwall-bin.install"}
	for _, file := range files {
		if err := run.run("", "cp", filepath.Join(packaging, "aur", file), filepath.Join(clone, file)); err != nil {
			return err
		}
	}
	return commitAndPush(clone, "Update to "+r.Version, run, files...)
}

func commitAndPush(clone, message string, run runner, files ...string) error {
	if err := run.run(clone, "git", append([]string{"add", "--"}, files...)...); err != nil {
		return err
	}
	if !run.dryRun && exec.Command("git", "-C", clone, "diff", "--cached", "--quiet").Run() == nil {
		fmt.Fprintln(os.Stderr, "already up to date")
		return nil
	}
	if err := run.run(clone, "git", "commit", "-q", "-m", message); err != nil {
		return err
	}
	return run.run(clone, "git", "push", "-q", "origin", "HEAD")
}

// publishNPM publishes the platform packages first and the main one last, since it names them; a
// package already published at this version is skipped, so a rerun after a failure finishes.
func publishNPM(packaging string, run runner) error {
	for _, dir := range npmPackageDirs(packaging) {
		manifest, err := readJSON(filepath.Join(dir, "package.json"))
		if err != nil {
			return err
		}
		spec := fmt.Sprintf("%s@%s", manifest["name"], manifest["version"])
		if !run.dryRun && exec.Command("npm", "view", spec, "version").Run() == nil {
			fmt.Fprintf(os.Stderr, "%s is published already\n", spec)
			continue
		}
		if err := run.run(dir, "npm", "publish", "--access", "public"); err != nil {
			return err
		}
	}
	return nil
}

// tagCommand is `task release`: it tags the release and pushes the tag, for CI to build and publish,
// once every check passes.
func tagCommand(args []string) error {
	flags := flag.NewFlagSet("tag", flag.ExitOnError)
	version := flags.String("version", "", "the version to release")
	dist := flags.String("dist", "dist", "where the notes are")
	dryRun := flags.Bool("dry-run", false, "run the checks and print the tag and push, without running them")
	parseFlags(flags, args)
	if err := requireMacOSRunner(readRepoVariable); err != nil {
		return err
	}
	if err := checkCommand([]string{"-version", *version, "-dist", *dist}); err != nil {
		return err
	}
	if err := runTasks("test"); err != nil {
		return err
	}
	if _, err := Build(*version, *dist, Targets); err != nil {
		return err
	}
	return tagAndPush(*version, filepath.Join(*dist, NotesFile), runner{dryRun: *dryRun})
}

// requireMacOSRunner refuses a release from a tag while the repo has no macOS runner, since
// release.yml would then fail without publishing.
func requireMacOSRunner(read func(name string) (string, error)) error {
	value, err := read("MACOS_RUNNER_ENABLED")
	if err != nil {
		return err
	}
	if value != "true" {
		return errors.New("the repo has no macOS runner (MACOS_RUNNER_ENABLED isn't true), so CI can't test and publish a tag; release from here with: task release:manual -- <version>")
	}
	return nil
}

// readRepoVariable reads a GitHub Actions variable of the repo, "" when it isn't set.
func readRepoVariable(name string) (string, error) {
	output, err := exec.Command("gh", "variable", "get", name, "--repo", strings.TrimPrefix(repoURL, "https://github.com/")).CombinedOutput()
	if err != nil {
		if strings.Contains(string(output), "not found") {
			return "", nil
		}
		return "", fmt.Errorf("gh variable get %s: %w\n%s", name, err, output)
	}
	return strings.TrimSpace(string(output)), nil
}

func tagAndPush(version, notes string, run runner) error {
	if err := run.run("", "git", "tag", "-a", "v"+version, "--cleanup=verbatim", "-F", notes); err != nil {
		return err
	}
	return run.run("", "git", "push", "origin", "v"+version)
}

func runTasks(tasks ...string) error {
	for _, task := range tasks {
		fmt.Fprintf(os.Stderr, "+ task %s\n", task)
		command := exec.Command("task", task)
		command.Stdout, command.Stderr = os.Stderr, os.Stderr
		if err := command.Run(); err != nil {
			return fmt.Errorf("task %s failed: %w", task, err)
		}
	}
	return nil
}

// otherPlatform is the platform this machine can't test, and the ssh host that can.
func otherPlatform() (platform, host string) {
	if runtime.GOOS == "darwin" {
		return "linux", "basilisk"
	}
	return "macos", "mac"
}

// manualCommand is `task release:manual`: what CI does on a tag, from this machine, for when CI can't
// run. The release's notes say it was released by hand, and on which platform it went untested.
func manualCommand(args []string) error {
	flags := flag.NewFlagSet("manual", flag.ExitOnError)
	version := flags.String("version", "", "the version to release")
	dist := flags.String("dist", "dist", "where the notes are, and where the release is built")
	untested := flags.String("untested", "", "release although the other platform, linux or macos, couldn't be tested")
	host := flags.String("host", "", "the ssh host that tests the other platform (default: mac from Linux, basilisk from macOS)")
	to := flags.String("to", strings.Join(Channels, ","), "the channels to publish to")
	dryRun := flags.Bool("dry-run", false, "run the checks, tests and build, and print the tag and publishing, without running them")
	parseFlags(flags, args)
	selected := strings.Split(*to, ",")
	// Checked before anything is tagged, since Publish only finds an unknown channel after the tag is pushed.
	for _, channel := range selected {
		if !slices.Contains(Channels, channel) {
			return fmt.Errorf("no channel %q; the channels are %s", channel, strings.Join(Channels, ", "))
		}
	}
	platform, defaultHost := otherPlatform()
	if *host == "" {
		*host = defaultHost
	}
	if *untested != "" && *untested != platform {
		return fmt.Errorf("--untested names the platform this machine can't test, %s", platform)
	}
	if err := checkCommand([]string{"-version", *version, "-dist", *dist}); err != nil {
		return err
	}
	if err := runTasks("test"); err != nil {
		return err
	}
	if _, err := Build(*version, *dist, Targets); err != nil {
		return err
	}
	if *untested == "" {
		if err := testRemotely(*host); err != nil {
			return fmt.Errorf("testing on %s over ssh to %s: %w\nrelease with --untested %s to go ahead regardless", platform, *host, err, platform)
		}
	}
	notes, err := os.ReadFile(filepath.Join(*dist, NotesFile))
	if err != nil {
		return err
	}
	marked := strings.TrimRight(string(notes), "\n") + "\n\n" + ManualNote(runtime.GOOS, *untested) + "\n"
	markedFile := filepath.Join(*dist, "notes-manual.md")
	if err := os.WriteFile(markedFile, []byte(marked), 0o644); err != nil {
		return err
	}
	run := runner{dryRun: *dryRun}
	if err := tagAndPush(*version, markedFile, run); err != nil {
		return err
	}
	release, err := LoadRelease(*version, *dist)
	if err != nil {
		return err
	}
	return Publish(release, markedFile, selected, run)
}

// ManualNote is the line a manual release's notes end with, which CI's check of manual releases
// looks for.
func ManualNote(goos, untested string) string {
	names := map[string]string{"linux": "Linux", "darwin": "macOS", "macos": "macOS"}
	note := fmt.Sprintf("_Released by hand from %s, while CI couldn't run.", names[goos])
	if untested != "" {
		note += fmt.Sprintf(" Not tested on %s.", names[untested])
	}
	return note + "_"
}

// ManualMarker is how a release's notes say it was released by hand.
const ManualMarker = "_Released by hand from "

// testRemotely runs `task test` on the other machine, in a fresh clone of the pushed main, so
// nothing of the user's checkout there is touched.
func testRemotely(host string) error {
	head, err := git("rev-parse", "HEAD")
	if err != nil {
		return err
	}
	// A plain ssh session doesn't read the login profile that puts Homebrew, and so task and go, on PATH.
	script := fmt.Sprintf(`set -e
for brew in /opt/homebrew/bin/brew /usr/local/bin/brew; do
	if [ -x "$brew" ]; then eval "$("$brew" shellenv)"; break; fi
done
dir=$(mktemp -d)
trap 'rm -rf "$dir"' EXIT
git clone -q %s "$dir"
cd "$dir"
git checkout -q %s
task test`, repoURL, head)
	command := exec.Command("ssh", "-o", "ConnectTimeout=10", host, "sh", "-c", shellQuote(script))
	command.Stdout, command.Stderr = os.Stderr, os.Stderr
	if err := command.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 255 {
			return fmt.Errorf("%s didn't answer", host)
		}
		return err
	}
	return nil
}

func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

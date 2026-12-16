package install

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"pitwall/internal/selfupdate"
)

const (
	npmPackage  = "@naorlov/pitwall"
	brewTap     = "naorlov/pitwall"
	brewFormula = brewTap + "/pitwall"
	aurPackage  = "pitwall-bin"
	sourceRepo  = "https://github.com/naorlov/pitwall"
)

var npmPlatforms = map[string]string{"linux": "linux", "darwin": "darwin", "amd64": "x64", "arm64": "arm64"}

// npmPlatformPackage is the npm package holding this machine's build.
func npmPlatformPackage() string {
	return fmt.Sprintf("%s-%s-%s", npmPackage, npmPlatforms[runtime.GOOS], npmPlatforms[runtime.GOARCH])
}

// UnpushedWork says why the clone holds work of its own, which a switch or an uninstall never moves
// aside: changes not committed, commits its upstream lacks, or no upstream to tell; "" when none.
func UnpushedWork(clone string) string {
	status, ok := selfupdate.Check(clone)
	switch {
	case !ok:
		return "it has no upstream to tell its own commits by"
	case status.Dirty:
		return "it has changes not committed"
	case status.Ahead > 0:
		return fmt.Sprintf("it has %d commits its upstream lacks", status.Ahead)
	}
	return ""
}

// movedAsideKinds are the kinds an install moved aside is named by.
var movedAsideKinds = []Kind{Clone, Release, Homebrew, AUR, NPM}

// movedAsideDir is where an install at dir is moved aside to.
func movedAsideDir(dir string, kind Kind) string {
	aside := fmt.Sprintf("%s.%s-%s", dir, kind, time.Now().Format("20060102-150405"))
	for n := 2; exists(aside); n++ {
		aside = fmt.Sprintf("%s.%s-%s-%d", dir, kind, time.Now().Format("20060102-150405"), n)
	}
	return aside
}

// MovedAsideDirs are the installs moved aside from dir, which the next update or an uninstall removes.
func MovedAsideDirs(dir string) []string {
	matches, _ := filepath.Glob(dir + ".*-*")
	return slices.DeleteFunc(matches, func(path string) bool {
		kind, _, _ := strings.Cut(strings.TrimPrefix(path, dir+"."), "-")
		return !slices.Contains(movedAsideKinds, Kind(kind))
	})
}

// RunSetup runs the binary's own setup, so that each install sets itself up with its own code.
func RunSetup(binary string, options Options) error {
	command := exec.Command(binary, "setup")
	command.Stdout, command.Stderr = options.out(), options.out()
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s setup: %w", binary, err)
	}
	return nil
}

// verify checks that the new install answers: ~/.claude/bin/pitwall is its binary and runs.
func verify(install Install) error {
	link := filepath.Join(home(), ".claude", "bin", "pitwall")
	if !sameFile(link, install.Binary) {
		return fmt.Errorf("%s doesn't run %s", link, install.Binary)
	}
	if output, err := exec.Command(link, "--version").CombinedOutput(); err != nil {
		return fmt.Errorf("%s --version: %v: %s", link, err, strings.TrimSpace(string(output)))
	}
	return nil
}

// runCommand runs a package manager's command, with its output to the options' Out.
func (o Options) runCommand(report *Report, name string, args ...string) error {
	report.change("run %s %s", name, strings.Join(args, " "))
	if o.DryRun {
		return nil
	}
	command := exec.Command(name, args...)
	command.Stdout, command.Stderr = o.out(), o.out()
	if err := command.Run(); err != nil {
		return fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return nil
}

func commandOutput(name string, args ...string) (string, error) {
	output, err := exec.Command(name, args...).Output()
	return strings.TrimSpace(string(output)), err
}

// Update updates the install its own kind's way, except a clone's, which install.sh updates. A
// release or npm install takes the latest release; Homebrew's and the AUR's are their package
// managers' to update.
func Update(current Install, options Options) (Report, error) {
	var report Report
	switch current.Kind {
	case Release:
		release, err := FetchLatestRelease()
		if err != nil {
			return report, err
		}
		if CompareVersions(release.Version(), VersionString()) <= 0 {
			report.note("pitwall %s is the latest release.", VersionString())
			return report, nil
		}
		if options.DryRun {
			report.change("download pitwall %s into %s, set it up, and move %s aside", release.Version(), current.Dir, VersionString())
			return report, nil
		}
		return report, swapInPlace(current, options, &report, func(dir string) error { return DownloadRelease(release, dir) })
	case Homebrew:
		if err := options.runCommand(&report, "brew", "upgrade", "pitwall"); err != nil {
			return report, err
		}
	case NPM:
		prefix, err := commandOutput("npm", "prefix", "-g")
		if err != nil || !writable(prefix) {
			report.note("npm's global packages need root here; update pitwall with: sudo npm install -g %s@latest", npmPackage)
			return report, nil
		}
		if err := options.runCommand(&report, "npm", "install", "-g", npmPackage+"@latest"); err != nil {
			return report, err
		}
	case AUR:
		report.note("pacman installed pitwall; update it with your AUR helper, such as: yay -Syu %s", aurPackage)
		return report, nil
	default:
		return report, fmt.Errorf("this pitwall, %s, belongs to no install to update", current)
	}
	if options.DryRun {
		report.change("run %s setup", current.Binary)
		return report, nil
	}
	return report, RunSetup(current.Binary, options)
}

// swapInPlace makes a new install beside the current one, with make, swaps it in at the same path,
// sets it up and checks it answers; on failure the old install goes back and is set up again. The
// installs an earlier swap moved aside are removed once it succeeds.
func swapInPlace(current Install, options Options, report *Report, make func(dir string) error) error {
	newDir := fmt.Sprintf("%s.new-%d", current.Dir, os.Getpid())
	os.RemoveAll(newDir)
	if err := make(newDir); err != nil {
		os.RemoveAll(newDir)
		return err
	}
	earlier := MovedAsideDirs(current.Dir)
	aside := movedAsideDir(current.Dir, current.Kind)
	if err := os.Rename(current.Dir, aside); err != nil {
		os.RemoveAll(newDir)
		return err
	}
	if err := os.Rename(newDir, current.Dir); err != nil {
		os.Rename(aside, current.Dir)
		os.RemoveAll(newDir)
		return err
	}
	installed := Install{Kind: Release, Dir: current.Dir, Binary: filepath.Join(current.Dir, "build", "pitwall")}
	if exists(filepath.Join(current.Dir, ".git")) {
		installed.Kind = Clone
	}
	err := RunSetup(installed.Binary, options)
	if err == nil {
		err = verify(installed)
	}
	if err != nil {
		failed := current.Dir + ".failed"
		os.RemoveAll(failed)
		os.Rename(current.Dir, failed)
		os.Rename(aside, current.Dir)
		os.RemoveAll(failed)
		return errors.Join(err, RunSetup(current.Binary, options))
	}
	report.change("moved the old install aside to %s", aside)
	for _, dir := range earlier {
		os.RemoveAll(dir)
	}
	return nil
}

// UnpublishedKinds are the package kinds with no pitwall package yet. The AUR's pitwall-bin is
// another project's, so `yay -S pitwall-bin` would install that.
var UnpublishedKinds = map[Kind]bool{AUR: true, NPM: true}

// Switch moves the install to another kind: it installs the new kind beside the old, sets it up,
// checks that it answers, and only then moves the old one aside. On failure the old install is set
// up again and the new one removed.
func Switch(current Install, to Kind, options Options) (Report, error) {
	var report Report
	if UnpublishedKinds[to] {
		return report, fmt.Errorf("pitwall isn't published to %s yet", to)
	}
	if current.Kind == to {
		return report, fmt.Errorf("pitwall is installed as %s already", to)
	}
	if current.Kind == Clone {
		if why := UnpushedWork(current.Dir); why != "" {
			return report, fmt.Errorf("%s stays: %s, so it may be someone's work on pitwall", current.Dir, why)
		}
	}
	target := DefaultDir()
	switch to {
	case Release:
		release, err := FetchLatestRelease()
		if err != nil {
			return report, err
		}
		if options.DryRun {
			report.change("download pitwall %s into %s and set it up", release.Version(), target)
			break
		}
		return report, switchToFolder(current, target, options, &report, func(dir string) error { return DownloadRelease(release, dir) })
	case Clone:
		if options.DryRun {
			report.change("clone %s into %s, build it and set it up", sourceRepo, target)
			break
		}
		return report, switchToFolder(current, target, options, &report, buildClone)
	case Homebrew:
		if !onPath("brew") {
			return report, errors.New("Homebrew isn't installed: brew isn't on the PATH")
		}
		// Newer Homebrew refuses a formula from a tap nobody has trusted; older ones have no trust command.
		if exec.Command("brew", "help", "trust").Run() == nil {
			if err := options.runCommand(&report, "brew", "trust", "--tap", brewTap); err != nil {
				return report, err
			}
		}
		if err := options.runCommand(&report, "brew", "install", brewFormula); err != nil {
			return report, err
		}
		prefix, err := commandOutput("brew", "--prefix")
		if err != nil && !options.DryRun {
			return report, err
		}
		return report, switchToPackage(current, HomebrewInstall(prefix), options, &report, func() {
			options.runCommand(&report, "brew", "uninstall", "pitwall")
		})
	case AUR:
		if exec.Command("pacman", "-Qq", aurPackage).Run() != nil {
			return report, fmt.Errorf("install %s first, which needs root, with your AUR helper, such as: yay -S %s", aurPackage, aurPackage)
		}
		return report, switchToPackage(current, Install{Kind: AUR, Dir: AURDir, Binary: filepath.Join(AURDir, "build", "pitwall")}, options, &report, func() {})
	case NPM:
		if err := options.runCommand(&report, "npm", "install", "-g", npmPackage); err != nil {
			return report, err
		}
		root, err := commandOutput("npm", "root", "-g")
		if err != nil && !options.DryRun {
			return report, err
		}
		dir := filepath.Join(root, npmPlatformPackage())
		return report, switchToPackage(current, Install{Kind: NPM, Dir: dir, Binary: filepath.Join(dir, "build", "pitwall")}, options, &report, func() {
			options.runCommand(&report, "npm", "uninstall", "-g", npmPackage)
		})
	default:
		return report, fmt.Errorf("pitwall can't switch to %s", to)
	}
	report.change("set up the new install, check it answers, then move %s aside", current)
	return report, nil
}

// buildClone clones pitwall's main into dir and builds it there.
func buildClone(dir string) error {
	if output, err := exec.Command("git", "clone", "-q", sourceRepo, dir).CombinedOutput(); err != nil {
		return fmt.Errorf("git clone: %v: %s", err, output)
	}
	if !onPath("go") {
		return errors.New("pitwall needs Go 1.26 or newer to build; install it from https://go.dev/dl")
	}
	for _, name := range []string{"pitwall", "garage"} {
		build := exec.Command("go", "build", "-o", "build/"+name, "./cmd/"+name)
		build.Dir = dir
		if output, err := build.CombinedOutput(); err != nil {
			return fmt.Errorf("go build: %v: %s", err, output)
		}
	}
	return nil
}

// switchToFolder switches to an install pitwall keeps in target itself, a clone or a release.
func switchToFolder(current Install, target string, options Options, report *Report, make func(dir string) error) error {
	if current.Dir == target {
		return swapInPlace(current, options, report, make)
	}
	if exists(target) {
		return fmt.Errorf("%s is there already; move it away first", target)
	}
	if err := make(target); err != nil {
		os.RemoveAll(target)
		return err
	}
	installed := Install{Kind: Release, Dir: target, Binary: filepath.Join(target, "build", "pitwall")}
	if exists(filepath.Join(target, ".git")) {
		installed.Kind = Clone
	}
	return finishSwitch(current, installed, options, report, func() { os.RemoveAll(target) })
}

func switchToPackage(current, installed Install, options Options, report *Report, remove func()) error {
	if options.DryRun {
		report.change("set up %s, check it answers, then move %s aside", installed, current)
		return nil
	}
	return finishSwitch(current, installed, options, report, remove)
}

// finishSwitch sets up the new install and checks it, then moves the old one aside; on failure it
// sets the old one up again and removes the new one.
func finishSwitch(current, installed Install, options Options, report *Report, remove func()) error {
	err := RunSetup(installed.Binary, options)
	if err == nil {
		err = verify(installed)
	}
	if err != nil {
		remove()
		return errors.Join(err, RunSetup(current.Binary, options))
	}
	switch current.Kind {
	case Clone, Release:
		aside := movedAsideDir(current.Dir, current.Kind)
		if err := os.Rename(current.Dir, aside); err != nil {
			return err
		}
		report.change("moved the old install aside to %s", aside)
	case Homebrew:
		report.note("Remove Homebrew's pitwall with: brew uninstall pitwall")
	case AUR:
		report.note("Remove the AUR's pitwall with: sudo pacman -R %s", aurPackage)
	case NPM:
		report.note("Remove npm's pitwall with: npm uninstall -g %s", npmPackage)
	}
	return nil
}

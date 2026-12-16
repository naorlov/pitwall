package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// CheckedMarker ends the notes of a manual release that CI has rebuilt and tested since.
const CheckedMarker = "_Checked by CI since: rebuilt from its tag byte for byte, and tested._"

// verifyCommand is CI's check of manual releases: each rebuilt from its tag and compared with what was
// published, then tested. One that passes gets CheckedMarker in its notes; one that fails gets an
// issue. A published release is never replaced.
func verifyCommand(args []string) error {
	flags := flag.NewFlagSet("verify", flag.ExitOnError)
	version := flags.String("version", "", "the release to check (default: every manual release not checked yet)")
	mark := flags.Bool("mark", false, "mark a release that passes in its notes, and open an issue for one that fails")
	parseFlags(flags, args)
	versions := []string{*version}
	if *version == "" {
		pending, err := uncheckedManualReleases()
		if err != nil {
			return err
		}
		versions = pending
	}
	failed := 0
	for _, v := range versions {
		err := verifyRelease(v)
		if err != nil {
			failed++
			fmt.Fprintf(os.Stderr, "v%s: %v\n", v, err)
		} else {
			fmt.Printf("v%s: rebuilt byte for byte, and its tests pass\n", v)
		}
		if *mark {
			if err := recordManualReleaseCheck(v, err); err != nil {
				return err
			}
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d releases failed the check", failed, len(versions))
	}
	return nil
}

func uncheckedManualReleases() ([]string, error) {
	out, err := exec.Command("gh", "release", "list", "--limit", "100", "--json", "tagName").Output()
	if err != nil {
		return nil, fmt.Errorf("gh release list: %w", err)
	}
	var releases []struct{ TagName string }
	if err := json.Unmarshal(out, &releases); err != nil {
		return nil, err
	}
	var pending []string
	for _, release := range releases {
		notes, err := exec.Command("gh", "release", "view", release.TagName, "--json", "body", "--jq", ".body").Output()
		if err != nil {
			return nil, err
		}
		if strings.Contains(string(notes), ManualMarker) && !strings.Contains(string(notes), CheckedMarker) {
			pending = append(pending, strings.TrimPrefix(release.TagName, "v"))
		}
	}
	return pending, nil
}

// verifyRelease checks out the release's tag in a worktree of its own, builds it there with the
// build code of that tag, compares the tarballs with the published ones and runs its tests.
func verifyRelease(version string) error {
	temp, err := os.MkdirTemp("", "pitwall-verify-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	tree, published := filepath.Join(temp, "tree"), filepath.Join(temp, "published")
	if _, err := git("worktree", "add", "-q", "--detach", tree, "v"+version); err != nil {
		return err
	}
	defer git("worktree", "remove", "--force", tree)
	if err := runIn("", "gh", "release", "download", "v"+version, "--dir", published); err != nil {
		return err
	}
	if err := runIn(tree, "go", "run", "./scripts/release", "build", "-version", version, "-out", filepath.Join(temp, "rebuilt")); err != nil {
		return err
	}
	names, err := filepath.Glob(filepath.Join(published, "*"))
	if err != nil {
		return err
	}
	for _, file := range names {
		ours, err := os.ReadFile(filepath.Join(temp, "rebuilt", filepath.Base(file)))
		if err != nil {
			return fmt.Errorf("the rebuild has no %s", filepath.Base(file))
		}
		theirs, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		if !bytes.Equal(ours, theirs) {
			return fmt.Errorf("%s as published differs from its rebuild", filepath.Base(file))
		}
	}
	return runIn(tree, "task", "test")
}

func recordManualReleaseCheck(version string, failure error) error {
	if failure != nil {
		body := fmt.Sprintf("CI checked the manual release v%s and it failed:\n\n```\n%v\n```\n\nThe release is left as published.", version, failure)
		return runIn("", "gh", "issue", "create", "--title", fmt.Sprintf("Manual release v%s failed CI's check", version), "--body", body)
	}
	notes, err := exec.Command("gh", "release", "view", "v"+version, "--json", "body", "--jq", ".body").Output()
	if err != nil {
		return err
	}
	file, err := os.CreateTemp("", "pitwall-notes-")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	file.WriteString(strings.TrimRight(string(notes), "\n") + "\n\n" + CheckedMarker + "\n")
	file.Close()
	return runIn("", "gh", "release", "edit", "v"+version, "--notes-file", file.Name())
}

func runIn(dir, name string, args ...string) error {
	fmt.Fprintf(os.Stderr, "+ %s %s\n", name, strings.Join(args, " "))
	command := exec.Command(name, args...)
	command.Dir = dir
	command.Stdout, command.Stderr = os.Stderr, os.Stderr
	return command.Run()
}

// installCheckCommand is `task release:install-check`: it downloads a published release as a user would,
// checks it against checksums.txt, installs it with install.sh from a blank home, and checks the tap's
// formula points at it. It only reads what was published.
func installCheckCommand(args []string) error {
	flags := flag.NewFlagSet("install-check", flag.ExitOnError)
	version := flags.String("version", "", "the release to check")
	base := flags.String("base", repoURL+"/releases", "where releases are downloaded from")
	installer := flags.String("installer", "", "the install.sh to run (default: the release tag's, from GitHub)")
	noTap := flags.Bool("no-tap", false, "skip the check of the tap's formula")
	parseFlags(flags, args)
	if _, err := ParseVersion(*version); err != nil {
		return err
	}
	if err := checkDownloads(*base, *version); err != nil {
		return err
	}
	fmt.Println("The tarballs match checksums.txt.")
	if *installer == "" {
		*installer = fmt.Sprintf("https://raw.githubusercontent.com/naorlov/pitwall/v%s/install.sh", *version)
	}
	if err := installFromBlankHome(*installer, *base, *version); err != nil {
		return err
	}
	if *noTap {
		return nil
	}
	return checkTap(*base, *version)
}

func download(url string) ([]byte, error) {
	if path, ok := strings.CutPrefix(url, "file://"); ok {
		return os.ReadFile(path)
	}
	response, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, response.Status)
	}
	return io.ReadAll(response.Body)
}

func checkDownloads(base, version string) error {
	prefix := fmt.Sprintf("%s/download/v%s/", base, version)
	text, err := download(prefix + "checksums.txt")
	if err != nil {
		return err
	}
	sums := ParseChecksums(string(text))
	for _, target := range Targets {
		goos, goarch, _ := strings.Cut(target, "/")
		name := TarballName(version, goos, goarch)
		data, err := download(prefix + name)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != sums[name] {
			return fmt.Errorf("%s doesn't match checksums.txt", name)
		}
	}
	return nil
}

// installFromBlankHome runs install.sh as a new user would, in a container where podman runs, and
// otherwise with HOME set to an empty temp folder.
func installFromBlankHome(installer, base, version string) error {
	script := `set -e
command -v curl >/dev/null || { apt-get update -qq && apt-get install -qq -y curl ca-certificates >/dev/null; }
case "$PITWALL_INSTALLER" in
http*) curl -fsSL "$PITWALL_INSTALLER" | sh ;;
*) sh "$PITWALL_INSTALLER" ;;
esac
"$HOME/.local/share/pitwall/build/pitwall" --version
test -L "$HOME/.claude/bin/garage"`
	env := []string{"PITWALL_INSTALLER=" + installer, "PITWALL_RELEASES_URL=" + base, "PITWALL_VERSION=" + version}
	local := strings.HasPrefix(installer, "/") || strings.HasPrefix(base, "file://")
	if _, err := exec.LookPath("podman"); err == nil && !local {
		fmt.Println("Installing in a podman container, from a blank home.")
		args := []string{"run", "--rm"}
		for _, variable := range env {
			args = append(args, "-e", variable)
		}
		args = append(args, "docker.io/library/debian:stable-slim", "sh", "-c", script)
		return runIn("", "podman", args...)
	}
	home, err := os.MkdirTemp("", "pitwall-home-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	fmt.Printf("Installing with HOME set to a blank temp folder, %s, as podman can't run here.\n", home)
	command := exec.Command("sh", "-c", script)
	command.Env = append(os.Environ(), append(env, "HOME="+home, "XDG_STATE_HOME=", "XDG_DATA_HOME=", "PITWALL_CLONE_DIR=")...)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	return command.Run()
}

// checkTap checks that the tap's formula is the one this release writes.
func checkTap(base, version string) error {
	formula, err := exec.Command("gh", "api", "repos/"+tapRepo+"/contents/Formula/pitwall.rb", "-H", "Accept: application/vnd.github.raw").Output()
	if err != nil {
		return fmt.Errorf("reading the tap's formula: %w", err)
	}
	sums, err := download(fmt.Sprintf("%s/download/v%s/checksums.txt", base, version))
	if err != nil {
		return err
	}
	if !strings.Contains(string(formula), fmt.Sprintf("version %q", version)) {
		return fmt.Errorf("the tap's formula isn't at %s", version)
	}
	for name, sum := range ParseChecksums(string(sums)) {
		if strings.Contains(name, "darwin") || strings.Contains(name, "linux") {
			if !strings.Contains(string(formula), sum) {
				return fmt.Errorf("the tap's formula doesn't have the checksum of %s", name)
			}
		}
	}
	fmt.Println("The tap's formula points at the release.")
	return nil
}

// Package install knows how pitwall was installed, and sets it up for the agents, undoes that,
// updates it and moves it between install kinds.
package install

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strconv"
	"strings"
)

// Version is the release this binary was built as, stamped in at build time; "" for a source build.
var Version string

// VersionString is the release, or for a source build the commit it was built from.
func VersionString() string {
	if Version != "" {
		return Version
	}
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	var revision, modified string
	for _, setting := range info.Settings {
		switch setting.Key {
		case "vcs.revision":
			revision = setting.Value
		case "vcs.modified":
			if setting.Value == "true" {
				modified = "-dirty"
			}
		}
	}
	if revision == "" {
		return "dev"
	}
	return revision[:min(12, len(revision))] + modified
}

var semverPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)

// ParseVersion reads a release version, such as 0.4.27 or v0.4.27.
func ParseVersion(version string) (parts [3]int, ok bool) {
	found := semverPattern.FindStringSubmatch(strings.TrimSpace(version))
	if found == nil {
		return parts, false
	}
	for i := range parts {
		parts[i], _ = strconv.Atoi(found[i+1])
	}
	return parts, true
}

// CompareVersions orders two release versions; a version that isn't one sorts first.
func CompareVersions(a, b string) int {
	pa, okA := ParseVersion(a)
	pb, okB := ParseVersion(b)
	if !okA || !okB {
		switch {
		case okA == okB:
			return 0
		case okA:
			return 1
		}
		return -1
	}
	for i := range pa {
		if c := cmp.Compare(pa[i], pb[i]); c != 0 {
			return c
		}
	}
	return 0
}

type Kind string

const (
	Clone    Kind = "clone"
	Release  Kind = "release"
	Homebrew Kind = "homebrew"
	AUR      Kind = "aur"
	NPM      Kind = "npm"
	// Unknown is a binary built outside an install, as by go run or go test.
	Unknown Kind = "unknown"
)

// Install is an install of pitwall: a folder in the repo's layout, with the binary at build/pitwall.
type Install struct {
	Kind Kind `json:"kind"`
	// Dir holds instructions.md, bin/, the plugins and pi's package.
	Dir string `json:"path"`
	// Binary is the path the links and the agents' hooks point at.
	Binary string `json:"binary"`
}

// AURDir is where the AUR package puts pitwall's files.
var AURDir = "/usr/share/pitwall"

// pacmanOwns says whether pacman owns path; true when there is no pacman to ask.
var pacmanOwns = func(path string) bool {
	if _, err := exec.LookPath("pacman"); err != nil {
		return true
	}
	return exec.Command("pacman", "-Qqo", path).Run() == nil
}

// Current is the install this binary runs from.
func Current() Install {
	executable, err := os.Executable()
	if err != nil {
		return Install{Kind: Unknown}
	}
	return Detect(executable)
}

// Detect tells the install the binary at executable belongs to, by where it sits.
func Detect(executable string) Install {
	resolved, err := filepath.EvalSymlinks(executable)
	if err != nil {
		resolved = executable
	}
	resolved, _ = filepath.Abs(resolved)
	if filepath.Base(filepath.Dir(resolved)) != "build" {
		return Install{Kind: Unknown, Binary: resolved}
	}
	dir := filepath.Dir(filepath.Dir(resolved))
	install := Install{Dir: dir, Binary: resolved}
	switch {
	case exists(filepath.Join(dir, ".git")) && exists(filepath.Join(dir, "go.mod")):
		install.Kind = Clone
	case strings.Contains(dir, "/Cellar/pitwall/"):
		// The opt path stays the same across upgrades, where the Cellar's has the version in it.
		prefix := dir[:strings.Index(dir, "/Cellar/pitwall/")]
		install = HomebrewInstall(prefix)
	case strings.Contains(dir, "/node_modules/@naorlov/pitwall-"):
		install.Kind = NPM
	case dir == AURDir && pacmanOwns(resolved):
		install.Kind = AUR
	case exists(filepath.Join(dir, "instructions.md")):
		install.Kind = Release
	default:
		return Install{Kind: Unknown, Binary: resolved}
	}
	return install
}

// HomebrewInstall is the install Homebrew keeps under prefix, by its opt path.
func HomebrewInstall(prefix string) Install {
	dir := filepath.Join(prefix, "opt", "pitwall", "share", "pitwall")
	return Install{Kind: Homebrew, Dir: dir, Binary: filepath.Join(dir, "build", "pitwall")}
}

// Instructions is the install's instructions.md, which CLAUDE.md imports and AGENTS.md links to.
func (i Install) Instructions() string { return filepath.Join(i.Dir, "instructions.md") }

// Owns says whether path, once its links are followed, is inside the install.
func (i Install) Owns(path string) bool {
	if i.Dir == "" {
		return false
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		if resolved, err = os.Readlink(path); err != nil {
			return false
		}
	}
	for _, dir := range []string{i.Dir, resolvedPath(i.Dir)} {
		if resolved == dir || strings.HasPrefix(resolved, dir+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func resolvedPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// DataDir is where pitwall keeps what outlives an install: its setup record and the config
// backups an uninstall makes.
func DataDir() string {
	if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
		return dir
	}
	return filepath.Join(home(), ".local", "share")
}

// DefaultDir is where install.sh puts a clone or a release, unless PITWALL_CLONE_DIR says otherwise.
func DefaultDir() string {
	return cmp.Or(os.Getenv("PITWALL_CLONE_DIR"), filepath.Join(home(), ".local", "share", "pitwall"))
}

func home() string {
	home, _ := os.UserHomeDir()
	return home
}

// tilde writes path under the home folder as ~/…, as the agents' config names it.
func tilde(path string) string {
	if rest, ok := strings.CutPrefix(path, home()+"/"); ok {
		return "~/" + rest
	}
	return path
}

func (i Install) String() string {
	if i.Kind == Unknown {
		return fmt.Sprintf("%s (%s)", i.Kind, i.Binary)
	}
	return fmt.Sprintf("%s (%s)", i.Kind, i.Dir)
}

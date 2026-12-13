package state

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"pitwall/internal/memo"
)

const (
	// ProjectFile, in a project's directory, records what the project was named from and where its
	// checkouts are on each machine.
	ProjectFile = "project.json"
	// MovedToFile is all a project moved into another keeps: the other's name, which ProjectDir follows.
	MovedToFile = "moved-to"
	// UnsortedProject holds sessions whose start dir isn't known.
	UnsortedProject = "unsorted"
	// HomeProject names the user's home, and the start of the name of a directory under it.
	HomeProject = "home"
)

// Checkout is where a directory sits: the main worktree of its repo, so every worktree and jj
// workspace of a repo shares one, and the repo's origin; outside a repo, the directory itself.
type Checkout struct {
	Root   string
	Origin string
	InRepo bool
}

var checkoutByDir sync.Map

// FindCheckout is dir's checkout; ok is false while git can't say, as when it times out, and a
// later call asks again.
func FindCheckout(dir string) (Checkout, bool) {
	if found, ok := checkoutByDir.Load(dir); ok {
		return found.(Checkout), true
	}
	found, ok := findCheckout(filepath.Clean(dir))
	if ok {
		checkoutByDir.Store(dir, found)
	}
	return found, ok
}

// findCheckout goes by the nearest .jj or .git above dir: a jj workspace's .jj/repo is a file naming
// the main workspace's, whose git store holds the remotes.
func findCheckout(dir string) (Checkout, bool) {
	for d := dir; ; d = filepath.Dir(d) {
		if info, err := os.Stat(filepath.Join(d, ".jj")); err == nil && info.IsDir() {
			return jjCheckout(d)
		}
		if Exists(filepath.Join(d, ".git")) {
			return gitCheckout(dir)
		}
		if filepath.Dir(d) == d {
			return Checkout{Root: dir}, true
		}
	}
}

func jjCheckout(workspace string) (Checkout, bool) {
	repo := filepath.Join(workspace, ".jj", "repo")
	if target, err := os.ReadFile(repo); err == nil {
		repo = strings.TrimSpace(string(target))
		if !filepath.IsAbs(repo) {
			repo = filepath.Join(workspace, ".jj", repo)
		}
		repo = filepath.Clean(repo)
	}
	root := filepath.Dir(filepath.Dir(repo))
	gitDir := filepath.Join(repo, "store", "git")
	if target, err := os.ReadFile(filepath.Join(repo, "store", "git_target")); err == nil {
		gitDir = strings.TrimSpace(string(target))
		if !filepath.IsAbs(gitDir) {
			gitDir = filepath.Join(repo, "store", gitDir)
		}
	}
	origin, ok := Git("", "--git-dir="+filepath.Clean(gitDir), "config", "--get", "remote.origin.url")
	return Checkout{Root: root, Origin: strings.TrimSpace(origin), InRepo: true}, ok
}

func gitCheckout(dir string) (Checkout, bool) {
	common, ok := Git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if !ok {
		return Checkout{}, false
	}
	root := ""
	if common = strings.TrimSpace(common); strings.HasSuffix(common, "/.git") {
		root = filepath.Dir(common)
	} else if top, ok := Git(dir, "rev-parse", "--show-toplevel"); !ok {
		return Checkout{}, false
	} else {
		root = strings.TrimSpace(top)
	}
	if root == "" {
		return Checkout{Root: dir}, true
	}
	origin, ok := Git(root, "config", "--get", "remote.origin.url")
	return Checkout{Root: filepath.Clean(root), Origin: strings.TrimSpace(origin), InRepo: true}, ok
}

// Git is what git prints for args, in dir when it isn't "", empty when it fails; ok is false when
// it didn't run to its end: it couldn't start, or was stopped, as after 5 seconds.
func Git(dir string, args ...string) (output string, ok bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if dir != "" {
		args = append([]string{"-C", dir}, args...)
	}
	out, err := exec.CommandContext(ctx, "git", args...).Output()
	var exitError *exec.ExitError
	return string(out), err == nil || errors.As(err, &exitError) && exitError.Exited()
}

// ProjectName is the name of the project dir belongs to: its repo's origin, else its checkout's
// path under the user's home, else that path whole, each / as -. "" while git can't say.
func ProjectName(dir string) string {
	checkout, ok := FindCheckout(dir)
	if !ok {
		return ""
	}
	return checkout.ProjectName()
}

func (c Checkout) ProjectName() string {
	if c.Origin != "" {
		return ProjectNameOfRemote(c.Origin)
	}
	return ProjectNameOfPath(c.Root)
}

// NamedFrom is what the checkout's project is named from: the origin's URL, else its path.
func (c Checkout) NamedFrom() string { return cmp.Or(c.Origin, TildePath(c.Root)) }

var scpLikeRemote = regexp.MustCompile(`^([^/:]+):(.*)$`)

// ProjectNameOfRemote is a remote's URL as a project name: scheme, user, port and .git dropped, the
// : of an scp-like address read as /, so every way of writing one repo's address names one project.
func ProjectNameOfRemote(url string) string {
	host, path := remoteHostAndPath(url)
	if strings.HasPrefix(path, "/") {
		return dashed(path)
	}
	return dashed(strings.Trim(host+"/"+path, "/"))
}

// RemoteHostPath is a remote's URL as host:path, scheme, user, port and .git dropped, however the URL
// was written; a remote on this machine is its path.
func RemoteHostPath(url string) string {
	host, path := remoteHostAndPath(url)
	if strings.HasPrefix(path, "/") || host == "" {
		return path
	}
	return host + ":" + path
}

// remoteHostAndPath are a remote's host, in lower case, and its path there, without scheme, user,
// port, .git or the slashes around it; a remote on this machine is only its path, from its /.
func remoteHostAndPath(url string) (host, path string) {
	address := strings.TrimSpace(url)
	if scheme, rest, ok := strings.Cut(address, "://"); ok && !strings.Contains(scheme, "/") {
		address = rest
	} else if match := scpLikeRemote.FindStringSubmatch(address); match != nil && len(match[1]) > 1 {
		address = match[1] + "/" + match[2]
	}
	if strings.HasPrefix(address, "/") {
		return "", strings.TrimSuffix(strings.TrimRight(address, "/"), ".git")
	}
	host, path, _ = strings.Cut(address, "/")
	host = host[strings.LastIndex(host, "@")+1:]
	host, _, _ = strings.Cut(host, ":")
	return strings.ToLower(host), strings.TrimSuffix(strings.Trim(path, "/"), ".git")
}

// ProjectNameOfPath is a directory's project name when no remote names it: home, home-<path under
// it>, or the path whole.
func ProjectNameOfPath(path string) string {
	if relative, ok := UnderHome(path); ok {
		if relative == "" {
			return HomeProject
		}
		return HomeProject + "-" + dashed(relative)
	}
	return dashed(filepath.ToSlash(filepath.Clean(path)))
}

func dashed(path string) string { return strings.ReplaceAll(path, "/", "-") }

// UnderHome is path relative to the user's home, with /, and whether it is under it at all: the
// home is $HOME, or %USERPROFILE% on Windows, compared with links resolved on both sides.
func UnderHome(path string) (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", false
	}
	for _, candidate := range [][2]string{{home, path}, {resolved(home), resolved(path)}} {
		relative, err := filepath.Rel(candidate[0], candidate[1])
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			if relative == "." {
				relative = ""
			}
			return filepath.ToSlash(relative), true
		}
	}
	return "", false
}

// Kept because a transcript asks of nearly every line, about the same few directories.
var withinCache = memo.New[[2]string, bool](1000)

// Within is whether path is dir or inside it, compared with links resolved on both sides.
func Within(path, dir string) bool {
	return withinCache.Get([2]string{path, dir}, func(key [2]string) bool {
		path, dir := key[0], key[1]
		for _, candidate := range [][2]string{{dir, path}, {resolved(dir), resolved(path)}} {
			relative, err := filepath.Rel(candidate[0], candidate[1])
			if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
				return true
			}
		}
		return false
	})
}

func resolved(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// homeForms are the forms a user's home takes on each platform, to read a path written on another
// machine: macOS, Linux, Fedora Atomic's /var/home, root's, and Windows'. WSL's view of the Windows
// home, /mnt/c/Users/<user>, is another directory and not among them.
var homeForms = regexp.MustCompile(`^(?:/Users/[^/]+|/home/[^/]+|/var/home/[^/]+|/root|[A-Za-z]:[\\/]Users[\\/][^\\/]+)(?:[\\/](.*))?$`)

// HomeRelative is a path relative to its user's home, with /, whether the home is this machine's
// or in any platform's form; ok is false for a path under no home.
func HomeRelative(path string) (string, bool) {
	if relative, ok := UnderHome(path); ok {
		return relative, true
	}
	if match := homeForms.FindStringSubmatch(path); match != nil {
		return strings.TrimRight(strings.ReplaceAll(match[1], `\`, "/"), "/"), true
	}
	return "", false
}

// TildePath is a path under any user's home as ~/<path>, so machines agree on it; another path as it is.
func TildePath(path string) string {
	relative, ok := HomeRelative(path)
	switch {
	case !ok:
		return path
	case relative == "":
		return "~"
	}
	return "~/" + relative
}

// LocalPath is a path written by TildePath on any machine, as this machine has it.
func LocalPath(path string) string {
	relative, ok := strings.CutPrefix(path, "~")
	if !ok || relative != "" && !strings.HasPrefix(relative, "/") {
		return path
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, filepath.FromSlash(relative))
}

// ProjectDir is the directory of the project named name, under the state dir, after any moves.
func ProjectDir(name string) string { return ProjectDirIn(Dir(), name) }

// ProjectDirIn is ProjectDir under stateDir: a project moved into another leaves a moved-to file
// naming it, which this follows.
func ProjectDirIn(stateDir, name string) string {
	dir := filepath.Join(stateDir, name)
	for range 16 {
		target, err := os.ReadFile(filepath.Join(dir, MovedToFile))
		next := strings.TrimSpace(string(target))
		if err != nil || next == "" || strings.ContainsAny(next, `/\`) {
			break
		}
		dir = filepath.Join(stateDir, next)
	}
	return dir
}

// ProjectRecord is what project.json holds: the remote or path the project is named from, and the
// checkouts it has been seen at, by machine, each as TildePath has it.
type ProjectRecord struct {
	NamedFrom string              `json:"named_from"`
	Checkouts map[string][]string `json:"checkouts"`
}

func ReadProjectRecord(projectDir string) ProjectRecord {
	var record ProjectRecord
	if text, err := os.ReadFile(filepath.Join(projectDir, ProjectFile)); err == nil {
		json.Unmarshal(text, &record)
	}
	if record.Checkouts == nil {
		record.Checkouts = map[string][]string{}
	}
	return record
}

func WriteProjectRecord(projectDir string, record ProjectRecord) error {
	text, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(projectDir, 0o755); err != nil {
		return err
	}
	return writeAtomically(filepath.Join(projectDir, ProjectFile), append(text, '\n'))
}

// RecordCheckout notes in the project's record that this machine has a checkout of it at root.
func RecordCheckout(projectDir string, checkout Checkout) error {
	record := ReadProjectRecord(projectDir)
	host := Hostname()
	path := TildePath(checkout.Root)
	if record.NamedFrom != "" && slices.Contains(record.Checkouts[host], path) {
		return nil
	}
	record.NamedFrom = cmp.Or(record.NamedFrom, checkout.NamedFrom())
	if !slices.Contains(record.Checkouts[host], path) {
		record.Checkouts[host] = append(record.Checkouts[host], path)
	}
	return WriteProjectRecord(projectDir, record)
}

// ProjectWithCheckout is the project whose record lists this machine's checkout at root, other than
// except; "" when none does. A project moved into another isn't one.
func ProjectWithCheckout(root, except string) string {
	entries, _ := os.ReadDir(Dir())
	path := TildePath(root)
	for _, entry := range entries {
		dir := filepath.Join(Dir(), entry.Name())
		if !entry.IsDir() || entry.Name() == except || Exists(filepath.Join(dir, MovedToFile)) {
			continue
		}
		if slices.Contains(ReadProjectRecord(dir).Checkouts[Hostname()], path) {
			return entry.Name()
		}
	}
	return ""
}

// PreviousProjectFile, in a session's folder, names the project whose record lists the checkout the
// session started in although the checkout's origin now names another: the pane offers to move it.
const PreviousProjectFile = "previous-project"

// NoteOriginChange writes the session's PreviousProjectFile when its start dir's checkout is listed
// under another project than the one its origin now names.
func NoteOriginChange(statusFile string) {
	checkout, ok := FindCheckout(StartDir(statusFile))
	if !ok || !checkout.InRepo || !InSessionFolder(statusFile) {
		return
	}
	if listing := ProjectWithCheckout(checkout.Root, filepath.Base(ProjectDirOf(statusFile))); listing != "" {
		writeAtomically(SessionFile(statusFile, PreviousProjectFile), []byte(listing+"\n"))
	}
}

// ForgetCheckout drops this machine's checkout at root from the project's record, so that the
// project no longer counts it as its own.
func ForgetCheckout(projectDir, root string) error {
	record := ReadProjectRecord(projectDir)
	host := Hostname()
	path := TildePath(root)
	if !slices.Contains(record.Checkouts[host], path) {
		return nil
	}
	record.Checkouts[host] = slices.DeleteFunc(record.Checkouts[host], func(p string) bool { return p == path })
	if len(record.Checkouts[host]) == 0 {
		delete(record.Checkouts, host)
	}
	return WriteProjectRecord(projectDir, record)
}

// Hostname is this machine's name as project records key it, the first label of its host name.
func Hostname() string {
	name, _ := os.Hostname()
	name, _, _ = strings.Cut(name, ".")
	return cmp.Or(name, "localhost")
}

func writeAtomically(path string, data []byte) error {
	temporary := path + ".writing"
	if err := os.WriteFile(temporary, data, 0o644); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

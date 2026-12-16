package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeBinary is a pitwall whose setup links ~/.claude/bin/pitwall to itself, as the real one does,
// and logs that it ran; setup fails when failSetup.
func fakeBinary(label string, failSetup bool) string {
	exit := "0"
	if failSetup {
		exit = "1"
	}
	return `#!/bin/sh
case "$1" in
--version) echo ` + label + ` ;;
setup) echo "` + label + ` setup" >> "$HOME/setup.log"; mkdir -p "$HOME/.claude/bin"; ln -sf "$(cd "$(dirname "$0")" && pwd)/pitwall" "$HOME/.claude/bin/pitwall"; exit ` + exit + ` ;;
esac
`
}

func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var out bytes.Buffer
	zipped := gzip.NewWriter(&out)
	archive := tar.NewWriter(zipped)
	for name, text := range files {
		archive.WriteHeader(&tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o755, Size: int64(len(text))})
		archive.Write([]byte(text))
	}
	archive.Close()
	zipped.Close()
	return out.Bytes()
}

// releaseServer serves GitHub's API for a latest release of version, with its tarball for this
// machine and checksums.txt, which lies when badChecksum.
func releaseServer(t *testing.T, version string, data []byte, badChecksum bool) {
	t.Helper()
	sum := sha256.Sum256(data)
	checksum := hex.EncodeToString(sum[:])
	if badChecksum {
		checksum = strings.Repeat("0", 64)
	}
	name := TarballName(version)
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/latest":
			fmt.Fprintf(w, `{"tag_name": "v%s", "assets": [{"name": %q, "browser_download_url": "%s/%s"}, {"name": "checksums.txt", "browser_download_url": "%s/checksums.txt"}]}`,
				version, name, server.URL, name, server.URL)
		case "/" + name:
			w.Write(data)
		case "/checksums.txt":
			fmt.Fprintf(w, "%s  %s\n", checksum, name)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	t.Setenv("PITWALL_RELEASES_API", server.URL+"/latest")
}

func releaseFiles(label string, failSetup bool) map[string]string {
	return map[string]string{
		"build/pitwall":          fakeBinary(label, failSetup),
		"bin/pitwall-inbox-wait": "#!/bin/sh\n",
		"instructions.md":        label + "\n",
	}
}

// installedRelease is a release install of 0.4.27 where install.sh puts it, set up.
func installedRelease(t *testing.T) (Install, string) {
	t.Helper()
	root := t.TempDir()
	home := testHome(t, root)
	dir := filepath.Join(home, ".local", "share", "pitwall")
	if err := unpack(bytes.NewReader(tarball(t, releaseFiles("old", false))), dir); err != nil {
		t.Fatal(err)
	}
	install := Install{Kind: Release, Dir: dir, Binary: filepath.Join(dir, "build", "pitwall")}
	if err := RunSetup(install.Binary, Options{}); err != nil {
		t.Fatal(err)
	}
	Version = "0.4.27"
	t.Cleanup(func() { Version = "" })
	return install, home
}

func instructionsOf(t *testing.T, install Install) string {
	data, _ := os.ReadFile(install.Instructions())
	return strings.TrimSpace(string(data))
}

func TestUpdateSwapsInTheLatestReleaseAndMovesTheOldAside(t *testing.T) {
	install, home := installedRelease(t)
	releaseServer(t, "0.4.28", tarball(t, releaseFiles("new", false)), false)
	if _, err := Update(install, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := instructionsOf(t, install); got != "new" {
		t.Errorf("the install holds %q", got)
	}
	if aside := MovedAsideDirs(install.Dir); len(aside) != 1 || !strings.Contains(aside[0], ".release-") {
		t.Errorf("moved aside: %v", aside)
	}
	if log, _ := os.ReadFile(filepath.Join(home, "setup.log")); string(log) != "old setup\nnew setup\n" {
		t.Errorf("setups run: %q", log)
	}
	// The next update removes what the last one moved aside.
	releaseServer(t, "0.4.29", tarball(t, releaseFiles("newer", false)), false)
	if _, err := Update(install, Options{}); err != nil {
		t.Fatal(err)
	}
	if aside := MovedAsideDirs(install.Dir); len(aside) != 1 {
		t.Errorf("moved aside: %v", aside)
	}
}

func TestUpdateLeavesTheInstallWhenTheChecksumIsWrong(t *testing.T) {
	install, _ := installedRelease(t)
	releaseServer(t, "0.4.28", tarball(t, releaseFiles("new", false)), true)
	if _, err := Update(install, Options{}); err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("err %v", err)
	}
	if got := instructionsOf(t, install); got != "old" || len(MovedAsideDirs(install.Dir)) != 0 {
		t.Errorf("the install holds %q, aside %v", got, MovedAsideDirs(install.Dir))
	}
	if matches, _ := filepath.Glob(install.Dir + ".new-*"); len(matches) != 0 {
		t.Errorf("left %v", matches)
	}
}

func TestUpdatePointsEverythingBackWhenTheNewSetupFails(t *testing.T) {
	install, home := installedRelease(t)
	releaseServer(t, "0.4.28", tarball(t, releaseFiles("new", true)), false)
	if _, err := Update(install, Options{}); err == nil {
		t.Fatal("no error")
	}
	if got := instructionsOf(t, install); got != "old" || len(MovedAsideDirs(install.Dir)) != 0 {
		t.Errorf("the install holds %q, aside %v", got, MovedAsideDirs(install.Dir))
	}
	if log, _ := os.ReadFile(filepath.Join(home, "setup.log")); string(log) != "old setup\nnew setup\nold setup\n" {
		t.Errorf("setups run: %q", log)
	}
	if !sameFile(filepath.Join(home, ".claude", "bin", "pitwall"), install.Binary) {
		t.Error("~/.claude/bin/pitwall doesn't run the old install")
	}
}

func TestUpdateSaysWhenTheReleaseIsTheLatest(t *testing.T) {
	install, _ := installedRelease(t)
	releaseServer(t, "0.4.27", tarball(t, releaseFiles("same", false)), false)
	report, err := Update(install, Options{})
	if err != nil || len(report.Changes) != 0 || !strings.Contains(strings.Join(report.Notes, ""), "latest") {
		t.Fatalf("report %+v, err %v", report, err)
	}
}

func TestSwitchFromACloneToARelease(t *testing.T) {
	root := t.TempDir()
	home := testHome(t, root)
	clone := fakeInstall(t, filepath.Join(home, ".local", "share", "pitwall"), Clone)
	os.WriteFile(clone.Binary, []byte(fakeBinary("clone", false)), 0o755)
	gitInit(t, clone.Dir)
	releaseServer(t, "0.4.28", tarball(t, releaseFiles("new", false)), false)
	if _, err := Switch(clone, Release, Options{}); err != nil {
		t.Fatal(err)
	}
	if got := instructionsOf(t, clone); got != "new" || exists(filepath.Join(clone.Dir, ".git")) {
		t.Errorf("the install holds %q", got)
	}
	if aside := MovedAsideDirs(clone.Dir); len(aside) != 1 || !strings.Contains(aside[0], ".clone-") || !exists(filepath.Join(aside[0], ".git")) {
		t.Errorf("moved aside: %v", aside)
	}
}

func TestSwitchRefusesToMoveACloneWithWorkOfItsOwn(t *testing.T) {
	root := t.TempDir()
	home := testHome(t, root)
	clone := fakeInstall(t, filepath.Join(home, ".local", "share", "pitwall"), Clone)
	gitInit(t, clone.Dir)
	os.WriteFile(clone.Instructions(), []byte("mine\n"), 0o644)
	if _, err := Switch(clone, Release, Options{}); err == nil || !strings.Contains(err.Error(), "changes not committed") {
		t.Fatalf("err %v", err)
	}
	if got := instructionsOf(t, clone); got != "mine" || len(MovedAsideDirs(clone.Dir)) != 0 {
		t.Errorf("the clone holds %q", got)
	}
}

func TestSwitchToHomebrewTrustsTheTapFirst(t *testing.T) {
	root := t.TempDir()
	testHome(t, root)
	calls := filepath.Join(root, "brew-calls")
	brew := "#!/bin/sh\necho \"$*\" >> " + calls + "\n[ \"$1\" = install ] && exit 1\nexit 0\n"
	os.WriteFile(filepath.Join(root, "fake-bin", "brew"), []byte(brew), 0o755)
	release := fakeInstall(t, filepath.Join(root, "share", "pitwall"), Release)
	Switch(release, Homebrew, Options{})
	got, _ := os.ReadFile(calls)
	if want := "help trust\ntrust --tap naorlov/pitwall\ninstall naorlov/pitwall/pitwall\n"; string(got) != want {
		t.Fatalf("brew ran %q, want %q", got, want)
	}
}

func TestSwitchRefusesKindsNotPublishedYet(t *testing.T) {
	root := t.TempDir()
	testHome(t, root)
	release := fakeInstall(t, filepath.Join(root, "share", "pitwall"), Release)
	for kind := range UnpublishedKinds {
		if _, err := Switch(release, kind, Options{}); err == nil || !strings.Contains(err.Error(), "isn't published") {
			t.Errorf("%s: err %v", kind, err)
		}
	}
}

func TestSwitchToTheAURNeedsThePackageInstalledFirst(t *testing.T) {
	defer func(unpublished map[Kind]bool) { UnpublishedKinds = unpublished }(UnpublishedKinds)
	UnpublishedKinds = nil
	root := t.TempDir()
	testHome(t, root)
	os.WriteFile(filepath.Join(root, "fake-bin", "pacman"), []byte("#!/bin/sh\nexit 1\n"), 0o755)
	release := fakeInstall(t, filepath.Join(root, "share", "pitwall"), Release)
	if _, err := Switch(release, AUR, Options{}); err == nil || !strings.Contains(err.Error(), "yay -S pitwall-bin") {
		t.Fatalf("err %v", err)
	}
}

func TestDetectTellsEachInstallKind(t *testing.T) {
	// Detect resolves links, and on macOS the temporary folder is under /var, a link to /private/var.
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	testHome(t, root)
	clone := fakeInstall(t, filepath.Join(root, "clone"), Clone)
	os.WriteFile(filepath.Join(clone.Dir, "go.mod"), nil, 0o644)
	os.Mkdir(filepath.Join(clone.Dir, ".git"), 0o755)
	release := fakeInstall(t, filepath.Join(root, "release"), Release)
	cellar := fakeInstall(t, filepath.Join(root, "brew", "Cellar", "pitwall", "0.4.27", "share", "pitwall"), Homebrew)
	npm := fakeInstall(t, filepath.Join(root, "npm", "lib", "node_modules", "@naorlov", "pitwall-linux-x64"), NPM)
	aur := fakeInstall(t, filepath.Join(root, "usr", "share", "pitwall"), AUR)
	defer func(dir string) { AURDir = dir }(AURDir)
	AURDir = aur.Dir
	os.MkdirAll(filepath.Join(root, "brew", "bin"), 0o755)
	os.Symlink(cellar.Binary, filepath.Join(root, "brew", "bin", "pitwall"))
	for binary, want := range map[string]Install{
		clone.Binary:                            {Clone, clone.Dir, clone.Binary},
		release.Binary:                          {Release, release.Dir, release.Binary},
		filepath.Join(root, "brew/bin/pitwall"): HomebrewInstall(filepath.Join(root, "brew")),
		npm.Binary:                              {NPM, npm.Dir, npm.Binary},
		aur.Binary:                              {AUR, aur.Dir, aur.Binary},
		filepath.Join(root, "elsewhere"):        {Unknown, "", filepath.Join(root, "elsewhere")},
	} {
		if got := Detect(binary); got != want {
			t.Errorf("%s: got %+v, want %+v", binary, got, want)
		}
	}
}

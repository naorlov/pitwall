package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNextVersionCountsUpFromTheFirstRelease(t *testing.T) {
	cases := []struct {
		last  Version
		minor bool
		want  string
	}{
		{Version{}, false, "0.4.27"},
		{Version{}, true, "0.4.27"},
		{Version{0, 4, 27}, false, "0.4.28"},
		{Version{0, 4, 27}, true, "0.5.0"},
	}
	for _, c := range cases {
		if got := c.last.Next(c.minor).String(); got != c.want {
			t.Errorf("%v.Next(%v) = %s, want %s", c.last, c.minor, got, c.want)
		}
	}
}

func TestParseVersionTakesAnOptionalV(t *testing.T) {
	for _, text := range []string{"0.4.28", "v0.4.28"} {
		if v, err := ParseVersion(text); err != nil || v != (Version{0, 4, 28}) {
			t.Errorf("ParseVersion(%q) = %v, %v", text, v, err)
		}
	}
	for _, text := range []string{"0.4", "0.4.28-rc1", "latest", ""} {
		if _, err := ParseVersion(text); err == nil {
			t.Errorf("ParseVersion(%q) took it", text)
		}
	}
}

func TestCheckVersionWantsAHigherVersion(t *testing.T) {
	last := Version{0, 4, 28}
	if err := CheckVersion(Version{0, 4, 28}, last, nil); err == nil {
		t.Error("the same version passed")
	}
	if err := CheckVersion(Version{0, 4, 27}, last, nil); err == nil {
		t.Error("a lower version passed")
	}
	if err := CheckVersion(Version{0, 4, 29}, last, []string{"Pane: a fix"}); err != nil {
		t.Error(err)
	}
}

func TestCheckVersionWantsTheFirstReleaseToBe0_4_27(t *testing.T) {
	if err := CheckVersion(Version{0, 4, 27}, Version{}, nil); err != nil {
		t.Error(err)
	}
	if err := CheckVersion(Version{1, 0, 0}, Version{}, nil); err == nil {
		t.Error("a first release other than 0.4.27 passed")
	}
}

func TestCheckVersionWantsAMinorBumpForALayoutOrSetupChange(t *testing.T) {
	last := Version{0, 4, 28}
	subjects := []string{"Pane: a fix", "Layout: sessions move into folders", "setup: adds Kimi's hooks"}
	err := CheckVersion(Version{0, 4, 29}, last, subjects)
	if err == nil || !strings.Contains(err.Error(), "0.5.0") || !strings.Contains(err.Error(), "Layout: sessions") || !strings.Contains(err.Error(), "setup: adds") {
		t.Errorf("a patch over a layout change gave %v", err)
	}
	if err := CheckVersion(Version{0, 5, 0}, last, subjects); err != nil {
		t.Error(err)
	}
	if got := NeedsMinor([]string{"Pane: layout of the footer", "Gate: no colon here"}); len(got) != 0 {
		t.Errorf("NeedsMinor took %v", got)
	}
}

func TestDraftNotesGroupsCommitsByArea(t *testing.T) {
	notes := DraftNotes(Version{0, 4, 27}, []string{
		"Pane: one", "Keys: two", "Pane: three", "Fix a typo in the README", "Keys: four", "Pane: five",
	})
	want := `<!-- Draft from the commits since v0.4.27. Rewrite it for users: what changed for them, and anything they must do. -->

## Pane

- one
- three
- five

## Keys

- two
- four

## Other

- Fix a typo in the README
`
	if notes != want {
		t.Errorf("got:\n%s\nwant:\n%s", notes, want)
	}
}

func TestCheckNotesWantsTheDraftEdited(t *testing.T) {
	dist := t.TempDir()
	if err := CheckNotes(dist); err == nil || !strings.Contains(err.Error(), "release:notes") {
		t.Errorf("no notes gave %v", err)
	}
	draft := DraftNotes(Version{}, []string{"Pane: one"})
	os.WriteFile(filepath.Join(dist, NotesFile), []byte(draft), 0o644)
	os.WriteFile(filepath.Join(dist, draftHashFile), []byte(hashOf(draft)), 0o644)
	if err := CheckNotes(dist); err == nil || !strings.Contains(err.Error(), "still the draft") {
		t.Errorf("the draft gave %v", err)
	}
	os.WriteFile(filepath.Join(dist, NotesFile), []byte("<!-- only a comment -->\n"), 0o644)
	if err := CheckNotes(dist); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Errorf("notes with only a comment gave %v", err)
	}
	os.WriteFile(filepath.Join(dist, NotesFile), []byte("The pane follows pi sessions.\n"), 0o644)
	if err := CheckNotes(dist); err != nil {
		t.Error(err)
	}
}

func chdirToRepo(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
}

func TestPackIsTheSameEveryTimeAndKeepsTheRepoLayout(t *testing.T) {
	chdirToRepo(t)
	files, err := releaseFiles()
	if err != nil {
		t.Fatal(err)
	}
	when := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	first, err := Pack(files, map[string][]byte{"build/pitwall": []byte("pitwall"), "build/garage": []byte("garage")}, when)
	if err != nil {
		t.Fatal(err)
	}
	second, _ := Pack(files, map[string][]byte{"build/pitwall": []byte("pitwall"), "build/garage": []byte("garage")}, when)
	if !bytes.Equal(first, second) {
		t.Fatal("packing the same files twice gave different bytes")
	}
	entries := readTarball(t, first)
	for _, want := range []string{"build/pitwall", "build/garage", "instructions.md", "bin/pitwall-inbox-wait", ".claude-plugin/marketplace.json", "pi/pitwall.ts", "package.json", "install.sh", "plugin/", "request-view-plugin/"} {
		if _, ok := entries[want]; !ok {
			t.Errorf("the tarball has no %s", want)
		}
	}
	var previous string
	for _, name := range orderOf(t, first) {
		header := entries[name]
		if header.Uid != 0 || header.Gid != 0 || header.Uname != "root" || !header.ModTime.Equal(when) {
			t.Errorf("%s: owner %d/%s, time %v", name, header.Uid, header.Uname, header.ModTime)
		}
		if name < previous {
			t.Errorf("%s comes after %s", name, previous)
		}
		previous = name
		if strings.Contains(name, "__pycache__") || strings.HasPrefix(name, "tests/") || strings.HasPrefix(name, "internal/") {
			t.Errorf("the tarball holds %s", name)
		}
	}
	if entries["build/pitwall"].Mode != 0o755 || entries["bin/pitwall-inbox-wait"].Mode != 0o755 || entries["instructions.md"].Mode != 0o644 {
		t.Error("the modes aren't kept")
	}
}

func readTarball(t *testing.T, data []byte) map[string]*tar.Header {
	entries := map[string]*tar.Header{}
	for _, name := range orderOf(t, data) {
		entries[name] = nil
	}
	zipped, _ := gzip.NewReader(bytes.NewReader(data))
	archive := tar.NewReader(zipped)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			return entries
		}
		if err != nil {
			t.Fatal(err)
		}
		entries[header.Name] = header
	}
}

func orderOf(t *testing.T, data []byte) []string {
	zipped, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	archive := tar.NewReader(zipped)
	var names []string
	for {
		header, err := archive.Next()
		if err == io.EOF {
			return names
		}
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, header.Name)
	}
}

func TestChecksumsReadBackAsWritten(t *testing.T) {
	dir := t.TempDir()
	b, a := filepath.Join(dir, "b.tar.gz"), filepath.Join(dir, "a.tar.gz")
	os.WriteFile(b, []byte("b"), 0o644)
	os.WriteFile(a, []byte("a"), 0o644)
	text, err := Checksums([]string{b, a})
	if err != nil {
		t.Fatal(err)
	}
	want := "ca978112ca1bbdcafac231b39a23dc4da786eff8147c4e72b9807785afee48bb  a.tar.gz\n" +
		"3e23e8160039594a33894f6564e1b1348bbd7a0088d42c4acb73eeaed59c009d  b.tar.gz\n"
	if text != want {
		t.Errorf("got\n%swant\n%s", text, want)
	}
	if sums := ParseChecksums(text); sums["b.tar.gz"] != "3e23e8160039594a33894f6564e1b1348bbd7a0088d42c4acb73eeaed59c009d" {
		t.Errorf("ParseChecksums gave %v", sums)
	}
}

// fakeRelease is a release of the given version whose tarballs hold this repo's files and a fake
// binary, in a temp dist.
func fakeRelease(t *testing.T, version string) Release {
	files, err := releaseFiles()
	if err != nil {
		t.Fatal(err)
	}
	dist := t.TempDir()
	var tarballs []string
	for _, target := range Targets {
		goos, goarch, _ := strings.Cut(target, "/")
		packed, err := Pack(files, map[string][]byte{"build/pitwall": []byte("pitwall for " + target), "build/garage": []byte("garage for " + target)}, time.Unix(0, 0))
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(dist, TarballName(version, goos, goarch))
		os.WriteFile(name, packed, 0o644)
		tarballs = append(tarballs, name)
	}
	sums, _ := Checksums(tarballs)
	os.WriteFile(filepath.Join(dist, "checksums.txt"), []byte(sums), 0o644)
	release, err := LoadRelease(version, dist)
	if err != nil {
		t.Fatal(err)
	}
	return release
}

func TestPackagesPointAtTheRelease(t *testing.T) {
	chdirToRepo(t)
	release := fakeRelease(t, "0.4.27")
	out := t.TempDir()
	if err := WritePackages(release, out); err != nil {
		t.Fatal(err)
	}
	formula, _ := os.ReadFile(filepath.Join(out, "homebrew", "pitwall.rb"))
	pkgbuild, _ := os.ReadFile(filepath.Join(out, "aur", "PKGBUILD"))
	srcinfo, _ := os.ReadFile(filepath.Join(out, "aur", ".SRCINFO"))
	for _, target := range Targets {
		goos, goarch, _ := strings.Cut(target, "/")
		sum, url := release.Sum(goos, goarch), release.URL(goos, goarch)
		if !strings.Contains(string(formula), sum) || !strings.Contains(string(formula), url) {
			t.Errorf("the formula has no %s", target)
		}
		if goos == "linux" && (!strings.Contains(string(pkgbuild), sum) || !strings.Contains(string(srcinfo), sum) || !strings.Contains(string(srcinfo), url)) {
			t.Errorf("the AUR package has no %s", target)
		}
	}
	if !strings.Contains(string(formula), `version "0.4.27"`) || !strings.Contains(string(pkgbuild), "pkgver=0.4.27") {
		t.Error("the version isn't in the formula or the PKGBUILD")
	}
	if !strings.Contains(string(pkgbuild), "pitwall_${pkgver}_linux_amd64.tar.gz") || !strings.Contains(string(pkgbuild), "/releases/download/v${pkgver}/") {
		t.Error("the PKGBUILD's sources aren't the release's tarballs")
	}

	main, err := readJSON(filepath.Join(out, "npm", "pitwall", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	optional := main["optionalDependencies"].(map[string]any)
	if main["name"] != "@naorlov/pitwall" || main["version"] != "0.4.27" || optional["@naorlov/pitwall-linux-x64"] != "0.4.27" || len(optional) != 4 {
		t.Errorf("the main npm package is %v", main)
	}
	if _, private := main["private"]; private {
		t.Error("the main npm package is private, so it can't be published")
	}
	if main["pi"] == nil {
		t.Error("the main npm package doesn't name pi's extension, so pi install npm:@naorlov/pitwall finds nothing")
	}
	platform, err := readJSON(filepath.Join(out, "npm", "pitwall-darwin-arm64", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	if platform["os"].([]any)[0] != "darwin" || platform["cpu"].([]any)[0] != "arm64" {
		t.Errorf("the darwin arm64 package is for %v %v", platform["os"], platform["cpu"])
	}
	binary, err := os.ReadFile(filepath.Join(out, "npm", "pitwall-darwin-arm64", "build", "pitwall"))
	if err != nil || string(binary) != "pitwall for darwin/arm64" {
		t.Errorf("the darwin arm64 package holds %q, %v", binary, err)
	}
	info, _ := os.Stat(filepath.Join(out, "npm", "pitwall-darwin-arm64", "build", "pitwall"))
	if info.Mode().Perm() != 0o755 {
		t.Errorf("the binary's mode is %v", info.Mode())
	}
	if _, err := os.Stat(filepath.Join(out, "npm", "pitwall-darwin-arm64", "instructions.md")); err != nil {
		t.Error("the platform package lacks the release's files")
	}
	dirs := npmPackageDirs(out)
	if filepath.Base(dirs[len(dirs)-1]) != "pitwall" || len(dirs) != 5 {
		t.Errorf("the npm packages publish in the order %v", dirs)
	}
}

func TestPackagingTheSameReleaseTwiceWritesTheSameFiles(t *testing.T) {
	chdirToRepo(t)
	release := fakeRelease(t, "0.4.27")
	first, second := t.TempDir(), t.TempDir()
	WritePackages(release, first)
	WritePackages(release, second)
	filepath.Walk(first, func(path string, info os.FileInfo, err error) error {
		if info.IsDir() {
			return nil
		}
		relative, _ := filepath.Rel(first, path)
		a, _ := os.ReadFile(path)
		b, _ := os.ReadFile(filepath.Join(second, relative))
		if !bytes.Equal(a, b) {
			t.Errorf("%s differs", relative)
		}
		return nil
	})
}

func TestUnpackRefusesAnEntryOutsideItsFolder(t *testing.T) {
	var packed bytes.Buffer
	zipped := gzip.NewWriter(&packed)
	archive := tar.NewWriter(zipped)
	archive.WriteHeader(&tar.Header{Name: "../escape", Typeflag: tar.TypeReg, Mode: 0o644, Size: 1})
	archive.Write([]byte("x"))
	archive.Close()
	zipped.Close()
	tarball := filepath.Join(t.TempDir(), "bad.tar.gz")
	os.WriteFile(tarball, packed.Bytes(), 0o644)
	if err := Unpack(tarball, filepath.Join(t.TempDir(), "out")); err == nil {
		t.Error("an entry outside the folder was unpacked")
	}
}

func TestManualNoteSaysWhereItWentUntested(t *testing.T) {
	note := ManualNote("linux", "macos")
	if note != "_Released by hand from Linux, while CI couldn't run. Not tested on macOS._" || !strings.HasPrefix(note, ManualMarker) {
		t.Errorf("got %q", note)
	}
	if note := ManualNote("darwin", ""); note != "_Released by hand from macOS, while CI couldn't run._" {
		t.Errorf("got %q", note)
	}
}

func TestTagRefusedWithoutMacOSRunner(t *testing.T) {
	for value, wantRefused := range map[string]bool{"": true, "false": true, "true": false} {
		err := requireMacOSRunner(func(name string) (string, error) {
			if name != "MACOS_RUNNER_ENABLED" {
				t.Errorf("read %s", name)
			}
			return value, nil
		})
		if refused := err != nil; refused != wantRefused {
			t.Errorf("MACOS_RUNNER_ENABLED=%q: err %v", value, err)
		}
		if err != nil && !strings.Contains(err.Error(), "task release:manual") {
			t.Errorf("the refusal doesn't point to task release:manual: %v", err)
		}
	}
}

func TestReleaseWorkflowSkipsTagsReleasedByHand(t *testing.T) {
	workflow, err := os.ReadFile("../../.github/workflows/release.yml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(workflow), "grep -q '^"+ManualMarker+"'") {
		t.Errorf("release.yml doesn't look for %q in the tag's message", ManualMarker)
	}
}

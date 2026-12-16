package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Targets are the platforms a release is built for.
var Targets = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64"}

// GoToolchain is the Go every release is built with, whichever Go runs this, so that the same tag
// builds the same bytes on basilisk and on the MacBook. Go downloads it once where it's missing.
const GoToolchain = "go1.26.6"

// ReleasePaths are what a tarball holds besides the binary, at the same paths as in the repo, so a
// release unpacked where a clone was leaves every path an install points at where it was.
var ReleasePaths = []string{
	"instructions.md", "bin", "hooks", "plugin", "request-view-plugin", ".claude-plugin", "pi",
	"package.json", "install.sh", "LICENSE", "README.md",
}

// ReleaseBinaries are the commands a tarball holds, each at build/<name>, as in a clone, where `go build`
// puts them.
var ReleaseBinaries = []string{"pitwall", "garage"}

func buildCommand(args []string) error {
	flags := flag.NewFlagSet("build", flag.ExitOnError)
	version := flags.String("version", "", "the version to stamp, such as 0.4.28 (default: a dev version from git)")
	out := flags.String("out", "dist", "the directory to write the tarballs and checksums.txt to")
	targets := flags.String("targets", strings.Join(Targets, ","), "the os/arch pairs to build")
	parseFlags(flags, args)
	if *version == "" {
		*version = devVersion()
	}
	built, err := Build(*version, *out, strings.Split(*targets, ","))
	for _, file := range built {
		fmt.Println(file)
	}
	return err
}

// devVersion is the version of a build that isn't a release: the next patch after the last tag,
// marked as a dev build of this commit.
func devVersion() string {
	last := lastTag()
	commit, _ := git("rev-parse", "--short=12", "HEAD")
	return fmt.Sprintf("%s-dev+%s", last.Next(false), commit)
}

// Build cross-builds every target and packs each into dist as pitwall_<version>_<os>_<arch>.tar.gz,
// then writes checksums.txt for them; it returns the files written.
func Build(version, dist string, targets []string) ([]string, error) {
	if err := os.MkdirAll(dist, 0o755); err != nil {
		return nil, err
	}
	old, _ := filepath.Glob(filepath.Join(dist, "pitwall_*.tar.gz"))
	for _, file := range old {
		os.Remove(file)
	}
	files, err := releaseFiles()
	if err != nil {
		return nil, err
	}
	modTime, err := commitTime()
	if err != nil {
		return nil, err
	}
	var tarballs []string
	for _, target := range targets {
		goos, goarch, ok := strings.Cut(strings.TrimSpace(target), "/")
		if !ok {
			return tarballs, fmt.Errorf("target %q isn't os/arch", target)
		}
		binaries := map[string][]byte{}
		for _, name := range ReleaseBinaries {
			binary, err := buildBinary(version, goos, goarch, name)
			if err != nil {
				return tarballs, err
			}
			binaries["build/"+name] = binary
		}
		packed, err := Pack(files, binaries, modTime)
		if err != nil {
			return tarballs, err
		}
		name := TarballName(version, goos, goarch)
		if err := os.WriteFile(filepath.Join(dist, name), packed, 0o644); err != nil {
			return tarballs, err
		}
		tarballs = append(tarballs, filepath.Join(dist, name))
	}
	checksums, err := Checksums(tarballs)
	if err != nil {
		return tarballs, err
	}
	sums := filepath.Join(dist, "checksums.txt")
	return append(tarballs, sums), os.WriteFile(sums, []byte(checksums), 0o644)
}

func TarballName(version, goos, goarch string) string {
	return fmt.Sprintf("pitwall_%s_%s_%s.tar.gz", version, goos, goarch)
}

func buildBinary(version, goos, goarch, name string) ([]byte, error) {
	temp, err := os.MkdirTemp("", "pitwall-build-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(temp)
	output := filepath.Join(temp, name)
	build := exec.Command("go", "build", "-trimpath", "-buildvcs=false",
		"-ldflags", "-s -w -X main.version="+version, "-o", output, "./cmd/"+name)
	build.Env = append(cleanGoEnv(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch, "GOTOOLCHAIN="+GoToolchain)
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		return nil, fmt.Errorf("building %s for %s/%s: %w", name, goos, goarch, err)
	}
	return os.ReadFile(output)
}

// cleanGoEnv is the environment without the settings that change what Go builds, such as a
// GOEXPERIMENT or GOFLAGS of the user's own, which would make the bytes differ between machines.
func cleanGoEnv() []string {
	var env []string
	for _, variable := range os.Environ() {
		name, _, _ := strings.Cut(variable, "=")
		switch name {
		case "GOEXPERIMENT", "GOFLAGS", "GOAMD64", "GOARM64", "GOARM", "GO386", "CGO_ENABLED", "GOOS", "GOARCH", "GOTOOLCHAIN", "GOWORK":
			continue
		}
		env = append(env, variable)
	}
	return append(env, "GOWORK=off")
}

// releaseFile is a file of the repo a tarball holds.
type releaseFile struct {
	name       string
	executable bool
}

// releaseFiles are the files git tracks under ReleasePaths, so nothing untracked in the checkout,
// such as a __pycache__, gets into a release.
func releaseFiles() ([]releaseFile, error) {
	listed, err := git(append([]string{"ls-files", "-s", "--"}, ReleasePaths...)...)
	if err != nil {
		return nil, err
	}
	var files []releaseFile
	for _, line := range strings.Split(listed, "\n") {
		meta, name, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		mode, _, _ := strings.Cut(meta, " ")
		if mode == "120000" || mode == "160000" {
			return nil, fmt.Errorf("%s is a link or a submodule, which a release can't hold", name)
		}
		files = append(files, releaseFile{name, mode == "100755"})
	}
	return files, nil
}

// commitTime is when HEAD was committed, the time every file in a tarball gets, so that a rebuild
// of the same tag packs the same bytes.
func commitTime() (time.Time, error) {
	seconds, err := git("log", "-1", "--format=%ct", "HEAD")
	if err != nil {
		return time.Time{}, err
	}
	epoch, err := strconv.ParseInt(seconds, 10, 64)
	return time.Unix(epoch, 0).UTC(), err
}

// Pack packs the files, read from the working directory, and the binaries, by their paths in the
// tarball, into a gzipped tarball with no top folder, every entry sorted, owned by root and dated
// modTime.
func Pack(files []releaseFile, binaries map[string][]byte, modTime time.Time) ([]byte, error) {
	contents := map[string][]byte{}
	modes := map[string]int64{}
	for path, binary := range binaries {
		contents[path], modes[path] = binary, 0o755
	}
	for _, file := range files {
		data, err := os.ReadFile(filepath.FromSlash(file.name))
		if err != nil {
			return nil, err
		}
		contents[file.name] = data
		modes[file.name] = 0o644
		if file.executable {
			modes[file.name] = 0o755
		}
	}
	dirs := map[string]bool{}
	for name := range contents {
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			dirs[dir+"/"] = true
		}
	}
	var names []string
	for name := range contents {
		names = append(names, name)
	}
	for dir := range dirs {
		names = append(names, dir)
	}
	sort.Strings(names)

	var packed bytes.Buffer
	zipped, err := gzip.NewWriterLevel(&packed, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	archive := tar.NewWriter(zipped)
	for _, name := range names {
		header := &tar.Header{Name: name, ModTime: modTime, Format: tar.FormatPAX, Uname: "root", Gname: "root"}
		if strings.HasSuffix(name, "/") {
			header.Typeflag, header.Mode = tar.TypeDir, 0o755
		} else {
			header.Typeflag, header.Mode, header.Size = tar.TypeReg, modes[name], int64(len(contents[name]))
		}
		if err := archive.WriteHeader(header); err != nil {
			return nil, err
		}
		if _, err := archive.Write(contents[name]); err != nil {
			return nil, err
		}
	}
	if err := archive.Close(); err != nil {
		return nil, err
	}
	if err := zipped.Close(); err != nil {
		return nil, err
	}
	return packed.Bytes(), nil
}

// Checksums is checksums.txt for the files, in the format `sha256sum -c` and `shasum -a 256 -c` read.
func Checksums(files []string) (string, error) {
	var lines []string
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(data)
		lines = append(lines, hex.EncodeToString(sum[:])+"  "+filepath.Base(file))
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i][66:] < lines[j][66:] })
	return strings.Join(lines, "\n") + "\n", nil
}

// ParseChecksums reads checksums.txt into each file's sha256.
func ParseChecksums(text string) map[string]string {
	sums := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		if sum, name, ok := strings.Cut(line, "  "); ok {
			sums[strings.TrimPrefix(name, "*")] = sum
		}
	}
	return sums
}

func git(args ...string) (string, error) {
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(exit.Stderr)))
		}
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

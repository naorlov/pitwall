package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"text/template"
)

const (
	repoURL     = "https://github.com/naorlov/pitwall"
	npmScope    = "@naorlov"
	description = "Live plan pane beside a Claude Code, Kimi Code or pi session"
)

// npmNames are npm's names for each target's os and cpu.
var npmNames = map[string]string{"linux": "linux", "darwin": "darwin", "amd64": "x64", "arm64": "arm64"}

func packageCommand(args []string) error {
	flags := flag.NewFlagSet("package", flag.ExitOnError)
	version := flags.String("version", "", "the release's version")
	dist := flags.String("dist", "dist", "where the release's tarballs and checksums.txt are")
	out := flags.String("out", "", "where to write the packages (default: <dist>/packaging)")
	parseFlags(flags, args)
	if *out == "" {
		*out = filepath.Join(*dist, "packaging")
	}
	release, err := LoadRelease(*version, *dist)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(*out); err != nil {
		return err
	}
	return WritePackages(release, *out)
}

// Release is a built release: its version, and where its tarballs are with their checksums.
type Release struct {
	Version string
	Dist    string
	sums    map[string]string
}

func LoadRelease(version, dist string) (Release, error) {
	if _, err := ParseVersion(version); err != nil && !strings.Contains(version, "-dev+") {
		return Release{}, err
	}
	text, err := os.ReadFile(filepath.Join(dist, "checksums.txt"))
	if err != nil {
		return Release{}, err
	}
	r := Release{Version: version, Dist: dist, sums: ParseChecksums(string(text))}
	for _, target := range Targets {
		goos, goarch, _ := strings.Cut(target, "/")
		if r.sums[TarballName(version, goos, goarch)] == "" {
			return Release{}, fmt.Errorf("checksums.txt has no %s", TarballName(version, goos, goarch))
		}
	}
	return r, nil
}

func (r Release) URL(goos, goarch string) string {
	return fmt.Sprintf("%s/releases/download/v%s/%s", repoURL, r.Version, TarballName(r.Version, goos, goarch))
}

func (r Release) Sum(goos, goarch string) string { return r.sums[TarballName(r.Version, goos, goarch)] }

// WritePackages writes the Homebrew formula, the AUR package and the npm packages for the release
// under out: homebrew/pitwall.rb, aur/ and npm/<package>/.
func WritePackages(r Release, out string) error {
	if err := renderTemplate("packaging/homebrew/pitwall.rb.tmpl", filepath.Join(out, "homebrew", "pitwall.rb"), r); err != nil {
		return err
	}
	aur := filepath.Join(out, "aur")
	if err := renderTemplate("packaging/aur/PKGBUILD.tmpl", filepath.Join(aur, "PKGBUILD"), r); err != nil {
		return err
	}
	if err := copyFile("packaging/aur/pitwall-bin.install", filepath.Join(aur, "pitwall-bin.install"), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(aur, ".SRCINFO"), []byte(SrcInfo(r)), 0o644); err != nil {
		return err
	}
	return writeNPMPackages(r, filepath.Join(out, "npm"))
}

func renderTemplate(from, to string, data any) error {
	text, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	parsed, err := template.New(filepath.Base(from)).Option("missingkey=error").Parse(string(text))
	if err != nil {
		return err
	}
	var rendered bytes.Buffer
	if err := parsed.Execute(&rendered, data); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.WriteFile(to, rendered.Bytes(), 0o644)
}

// SrcInfo is the AUR's .SRCINFO for the PKGBUILD, as `makepkg --printsrcinfo` writes it, so that a
// release cut on a Mac, with no makepkg, can update the AUR too. CI's Arch job checks the two agree.
func SrcInfo(r Release) string {
	v := r.Version
	lines := []string{
		"pkgbase = pitwall-bin",
		"\tpkgdesc = " + description,
		"\tpkgver = " + v,
		"\tpkgrel = 1",
		"\turl = " + repoURL,
		"\tinstall = pitwall-bin.install",
		"\tarch = x86_64",
		"\tarch = aarch64",
		"\tlicense = MIT",
		"\tdepends = sh",
		"\tprovides = pitwall",
		"\tconflicts = pitwall",
		"\tnoextract = pitwall-" + v + "-x86_64.tar.gz",
		"\tnoextract = pitwall-" + v + "-aarch64.tar.gz",
		"\toptions = !strip",
		"\toptions = !debug",
		"\tsource_x86_64 = pitwall-" + v + "-x86_64.tar.gz::" + r.URL("linux", "amd64"),
		"\tsha256sums_x86_64 = " + r.Sum("linux", "amd64"),
		"\tsource_aarch64 = pitwall-" + v + "-aarch64.tar.gz::" + r.URL("linux", "arm64"),
		"\tsha256sums_aarch64 = " + r.Sum("linux", "arm64"),
		"",
		"pkgname = pitwall-bin",
	}
	return strings.Join(lines, "\n") + "\n"
}

// NPMPackageName is the npm package holding a target's build.
func NPMPackageName(goos, goarch string) string {
	return fmt.Sprintf("%s/pitwall-%s-%s", npmScope, npmNames[goos], npmNames[goarch])
}

// writeNPMPackages writes the main package, which runs the binary of the platform package npm picks
// from its optional dependencies, and a platform package per target holding that target's whole
// release, in the tarball's layout, so pitwall's setup finds the files beside the binary as anywhere.
func writeNPMPackages(r Release, out string) error {
	repoManifest, err := readJSON("package.json")
	if err != nil {
		return err
	}
	optional := map[string]string{}
	for _, target := range Targets {
		goos, goarch, _ := strings.Cut(target, "/")
		name := NPMPackageName(goos, goarch)
		optional[name] = r.Version
		dir := filepath.Join(out, strings.TrimPrefix(name, npmScope+"/"))
		if err := Unpack(filepath.Join(r.Dist, TarballName(r.Version, goos, goarch)), dir); err != nil {
			return err
		}
		manifest := npmManifest(repoManifest, name, r.Version)
		manifest["os"] = []string{npmNames[goos]}
		manifest["cpu"] = []string{npmNames[goarch]}
		manifest["files"] = append([]string{"build"}, ReleasePaths...)
		if err := writeJSON(filepath.Join(dir, "package.json"), manifest); err != nil {
			return err
		}
	}
	main := filepath.Join(out, "pitwall")
	manifest := npmManifest(repoManifest, npmScope+"/pitwall", r.Version)
	manifest["bin"] = map[string]string{"pitwall": "bin/pitwall.cjs", "garage": "bin/garage.cjs"}
	manifest["optionalDependencies"] = optional
	manifest["files"] = []string{"bin", "pi/pitwall.ts", "README.md", "LICENSE"}
	if err := writeJSON(filepath.Join(main, "package.json"), manifest); err != nil {
		return err
	}
	for _, copied := range [][2]string{
		{"packaging/npm/pitwall.cjs", "bin/pitwall.cjs"}, {"packaging/npm/pitwall.cjs", "bin/garage.cjs"},
		{"pi/pitwall.ts", "pi/pitwall.ts"}, {"README.md", "README.md"}, {"LICENSE", "LICENSE"},
	} {
		from, to := copied[0], copied[1]
		mode := os.FileMode(0o644)
		if strings.HasPrefix(to, "bin/") {
			mode = 0o755
		}
		if err := copyFile(from, filepath.Join(main, to), mode); err != nil {
			return err
		}
	}
	return nil
}

// npmManifest is the repo's package.json, pi's manifest for pitwall's extension, made an npm
// package's: pi's `pi install npm:@naorlov/pitwall` reads the same fields. pi is an optional peer,
// so that installing pitwall never installs pi.
func npmManifest(repo map[string]any, name, version string) map[string]any {
	manifest := map[string]any{}
	for key, value := range repo {
		manifest[key] = value
	}
	delete(manifest, "private")
	manifest["name"] = name
	manifest["version"] = version
	manifest["description"] = description
	manifest["license"] = "MIT"
	manifest["homepage"] = repoURL
	manifest["repository"] = map[string]string{"type": "git", "url": "git+" + repoURL + ".git"}
	if peers, ok := repo["peerDependencies"].(map[string]any); ok {
		optional := map[string]any{}
		for peer := range peers {
			optional[peer] = map[string]bool{"optional": true}
		}
		manifest["peerDependenciesMeta"] = optional
	}
	return manifest
}

// Unpack unpacks a release tarball into dir, keeping each file's mode.
func Unpack(tarball, dir string) error {
	file, err := os.Open(tarball)
	if err != nil {
		return err
	}
	defer file.Close()
	zipped, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	archive := tar.NewReader(zipped)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return err
		}
		target := filepath.Join(dir, filepath.FromSlash(header.Name))
		if !strings.HasPrefix(target, filepath.Clean(dir)+string(filepath.Separator)) {
			return fmt.Errorf("%s: %s is outside the tarball's folder", tarball, header.Name)
		}
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			data, err := io.ReadAll(archive)
			if err != nil {
				return err
			}
			if err := os.WriteFile(target, data, os.FileMode(header.Mode)&0o777); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s: %s isn't a file or a folder", tarball, header.Name)
		}
	}
}

func copyFile(from, to string, mode os.FileMode) error {
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	return os.WriteFile(to, data, mode)
}

func readJSON(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var value map[string]any
	return value, json.Unmarshal(data, &value)
}

// writeJSON writes value with its keys sorted, as encoding/json does for maps, so the same release
// writes the same files.
func writeJSON(path string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// npmPackageDirs are the npm packages written under out, the platform ones first and the main one
// last, the order they must be published in, since the main one names the others.
func npmPackageDirs(out string) []string {
	var dirs []string
	for _, target := range Targets {
		goos, goarch, _ := strings.Cut(target, "/")
		dirs = append(dirs, filepath.Join(out, "npm", strings.TrimPrefix(NPMPackageName(goos, goarch), npmScope+"/")))
	}
	sort.Strings(dirs)
	return append(dirs, filepath.Join(out, "npm", "pitwall"))
}

// fixtureCommand lays a built release out as GitHub serves releases, under out, so install.sh can
// install it with PITWALL_RELEASES_URL=file://<out> where no release is published, as in CI.
func fixtureCommand(args []string) error {
	flags := flag.NewFlagSet("fixture", flag.ExitOnError)
	version := flags.String("version", "", "the release's version")
	dist := flags.String("dist", "dist", "where the release was built")
	out := flags.String("out", "", "the folder to lay it out in")
	parseFlags(flags, args)
	release, err := LoadRelease(*version, *dist)
	if err != nil {
		return err
	}
	if *out == "" {
		return errors.New("-out is needed")
	}
	tagged := filepath.Join(*out, "download", "v"+release.Version)
	files, err := filepath.Glob(filepath.Join(*dist, "pitwall_"+release.Version+"_*.tar.gz"))
	if err != nil {
		return err
	}
	for _, file := range append(files, filepath.Join(*dist, "checksums.txt")) {
		if err := copyFile(file, filepath.Join(tagged, filepath.Base(file)), 0o644); err != nil {
			return err
		}
	}
	return copyFile(filepath.Join(*dist, "checksums.txt"), filepath.Join(*out, "latest", "download", "checksums.txt"), 0o644)
}

package install

import (
	"archive/tar"
	"bufio"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// ReleasesAPI is GitHub's API for pitwall's latest release; PITWALL_RELEASES_API points it elsewhere,
// as at a test's server.
func ReleasesAPI() string {
	if url := os.Getenv("PITWALL_RELEASES_API"); url != "" {
		return url
	}
	return "https://api.github.com/repos/naorlov/pitwall/releases/latest"
}

// LatestRelease is a release as GitHub's API describes it.
type LatestRelease struct {
	Tag    string `json:"tag_name"`
	Assets []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// Version is the release's version, without the tag's v.
func (r LatestRelease) Version() string { return strings.TrimPrefix(r.Tag, "v") }

func (r LatestRelease) asset(name string) (string, bool) {
	for _, asset := range r.Assets {
		if asset.Name == name {
			return asset.URL, true
		}
	}
	return "", false
}

var httpClient = &http.Client{Timeout: 5 * time.Minute}

func get(url string) (io.ReadCloser, error) {
	request, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("User-Agent", "pitwall")
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		return nil, fmt.Errorf("%s: %s", url, response.Status)
	}
	return response.Body, nil
}

// FetchLatestRelease asks GitHub for the latest release.
func FetchLatestRelease() (LatestRelease, error) {
	body, err := get(ReleasesAPI())
	if err != nil {
		return LatestRelease{}, err
	}
	defer body.Close()
	var release LatestRelease
	if err := json.NewDecoder(io.LimitReader(body, 1<<20)).Decode(&release); err != nil {
		return LatestRelease{}, err
	}
	if _, ok := ParseVersion(release.Tag); !ok {
		return LatestRelease{}, fmt.Errorf("the latest release's tag %q is no version", release.Tag)
	}
	return release, nil
}

type latestCache struct {
	Checked time.Time `json:"checked"`
	Version string    `json:"version"`
}

func latestCachePath() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = filepath.Join(home(), ".cache")
	}
	return filepath.Join(dir, "pitwall", "latest-release.json")
}

// LatestVersion is the latest release's version, asked of GitHub at most once in maxAge; "" when it
// can't be found out.
func LatestVersion(maxAge time.Duration) string {
	var cache latestCache
	if data, err := os.ReadFile(latestCachePath()); err == nil && json.Unmarshal(data, &cache) == nil && time.Since(cache.Checked) < maxAge {
		return cache.Version
	}
	release, err := FetchLatestRelease()
	if err != nil {
		return cache.Version
	}
	cache = latestCache{Checked: time.Now(), Version: release.Version()}
	if data, err := json.Marshal(cache); err == nil && os.MkdirAll(filepath.Dir(latestCachePath()), 0o755) == nil {
		os.WriteFile(latestCachePath(), data, 0o644)
	}
	return cache.Version
}

// TarballName is the release asset for this machine.
func TarballName(version string) string {
	return fmt.Sprintf("pitwall_%s_%s_%s.tar.gz", version, runtime.GOOS, runtime.GOARCH)
}

// DownloadRelease downloads the release's tarball for this machine, checks it against the release's
// checksums.txt, and unpacks it into dir, which must not exist yet.
func DownloadRelease(release LatestRelease, dir string) error {
	name := TarballName(release.Version())
	tarballURL, ok := release.asset(name)
	if !ok {
		return fmt.Errorf("release %s has no build for %s/%s", release.Tag, runtime.GOOS, runtime.GOARCH)
	}
	checksumsURL, ok := release.asset("checksums.txt")
	if !ok {
		return fmt.Errorf("release %s has no checksums.txt", release.Tag)
	}
	want, err := checksumOf(checksumsURL, name)
	if err != nil {
		return err
	}
	tarball, err := os.CreateTemp("", "pitwall-*.tar.gz")
	if err != nil {
		return err
	}
	defer os.Remove(tarball.Name())
	defer tarball.Close()
	body, err := get(tarballURL)
	if err != nil {
		return err
	}
	hash := sha256.New()
	_, err = io.Copy(io.MultiWriter(tarball, hash), body)
	body.Close()
	if err != nil {
		return err
	}
	if got := hex.EncodeToString(hash.Sum(nil)); got != want {
		return fmt.Errorf("%s: checksum %s, but checksums.txt says %s", name, got, want)
	}
	if _, err := tarball.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if err := unpack(tarball, dir); err != nil {
		os.RemoveAll(dir)
		return err
	}
	if !exists(filepath.Join(dir, "build", "pitwall")) || !exists(filepath.Join(dir, "instructions.md")) {
		os.RemoveAll(dir)
		return fmt.Errorf("%s holds no build/pitwall and instructions.md", name)
	}
	return nil
}

func checksumOf(url, name string) (string, error) {
	body, err := get(url)
	if err != nil {
		return "", err
	}
	defer body.Close()
	scanner := bufio.NewScanner(io.LimitReader(body, 1<<20))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) == 2 && strings.TrimPrefix(fields[1], "*") == name {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("checksums.txt has no line for %s", name)
}

// unpack unpacks the gzipped tarball into dir, taking only folders and files that stay inside it.
func unpack(tarball io.Reader, dir string) error {
	os.MkdirAll(filepath.Dir(dir), 0o755)
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	unzipped, err := gzip.NewReader(tarball)
	if err != nil {
		return err
	}
	archive := tar.NewReader(unzipped)
	for {
		header, err := archive.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name := filepath.Clean(header.Name)
		if !filepath.IsLocal(name) {
			return fmt.Errorf("the tarball's %s is outside it", header.Name)
		}
		path := filepath.Join(dir, name)
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(path, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, header.FileInfo().Mode().Perm())
			if err != nil {
				return err
			}
			_, err = io.Copy(file, archive)
			if err := errors.Join(err, file.Close()); err != nil {
				return err
			}
		default:
			return fmt.Errorf("the tarball's %s is neither a file nor a folder", header.Name)
		}
	}
}

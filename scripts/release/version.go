package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Version is a release's major.minor.patch.
type Version struct{ Major, Minor, Patch int }

// FirstVersion is what the first release is numbered, the version a checkout with no tag yet counts
// up to.
var FirstVersion = Version{0, 4, 27}

var versionPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)

func ParseVersion(text string) (Version, error) {
	m := versionPattern.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return Version{}, fmt.Errorf("%q isn't a version such as 0.4.28", text)
	}
	major, _ := strconv.Atoi(m[1])
	minor, _ := strconv.Atoi(m[2])
	patch, _ := strconv.Atoi(m[3])
	return Version{major, minor, patch}, nil
}

func (v Version) String() string { return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch) }

func (v Version) Less(other Version) bool {
	if v.Major != other.Major {
		return v.Major < other.Major
	}
	if v.Minor != other.Minor {
		return v.Minor < other.Minor
	}
	return v.Patch < other.Patch
}

// Next is the version after v: the next patch, or the next minor when minor is true. With no release
// yet, v is the zero Version and the next is FirstVersion.
func (v Version) Next(minor bool) Version {
	switch {
	case v == Version{}:
		return FirstVersion
	case minor:
		return Version{v.Major, v.Minor + 1, 0}
	}
	return Version{v.Major, v.Minor, v.Patch + 1}
}

// lastTag is the highest vX.Y.Z tag, or the zero Version when there is none.
func lastTag() Version {
	tags, _ := git("tag", "--list", "v*")
	var last Version
	for _, tag := range strings.Fields(tags) {
		if v, err := ParseVersion(tag); err == nil && last.Less(v) {
			last = v
		}
	}
	return last
}

// minorChangeAreas are the commit areas whose changes need the user to act or stop old versions
// reading new files, which a patch release must not carry: a commit subject starting `Layout:` or
// `Setup:` makes the next release a minor one.
var minorChangeAreas = []string{"Layout", "Setup"}

// NeedsMinor names the commits among subjects that make the next release a minor one.
func NeedsMinor(subjects []string) []string {
	var found []string
	for _, subject := range subjects {
		area, _, ok := strings.Cut(subject, ":")
		if !ok {
			continue
		}
		for _, minorArea := range minorChangeAreas {
			if strings.EqualFold(strings.TrimSpace(area), minorArea) {
				found = append(found, subject)
			}
		}
	}
	return found
}

// CheckVersion says why version can't follow last, given the subjects of the commits since last.
func CheckVersion(version, last Version, subjects []string) error {
	if !last.Less(version) {
		return fmt.Errorf("%s isn't higher than the last release, %s", version, last)
	}
	if last == (Version{}) {
		if version != FirstVersion {
			return fmt.Errorf("the first release is %s, not %s", FirstVersion, version)
		}
		return nil
	}
	if minor := NeedsMinor(subjects); len(minor) > 0 && version.Major == last.Major && version.Minor == last.Minor {
		return fmt.Errorf("these commits change the layout or the setup, so the release needs a minor bump, to %s:\n  %s",
			last.Next(true), strings.Join(minor, "\n  "))
	}
	return nil
}

// subjectsSince are the subjects of the commits after the tag of last, or of every commit when there
// is no release yet.
func subjectsSince(last Version) ([]string, error) {
	rangeArg := "HEAD"
	if last != (Version{}) {
		rangeArg = "v" + last.String() + "..HEAD"
	}
	out, err := git("log", "--no-merges", "--format=%s", rangeArg)
	if err != nil || out == "" {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

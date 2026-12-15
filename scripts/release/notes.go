package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// NotesFile is where the release notes are drafted and edited; draftHashFile keeps the draft's hash,
// to tell whether they were edited since.
const (
	NotesFile     = "notes.md"
	draftHashFile = ".notes-draft.sha256"
)

func notesCommand(args []string) error {
	flags := flag.NewFlagSet("notes", flag.ExitOnError)
	out := flags.String("out", "dist", "the directory to write notes.md to")
	parseFlags(flags, args)
	last := lastTag()
	subjects, err := subjectsSince(last)
	if err != nil {
		return err
	}
	notes := DraftNotes(last, subjects)
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	path := filepath.Join(*out, NotesFile)
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("%s exists already; delete it to draft it again", path)
	}
	if err := os.WriteFile(path, []byte(notes), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(*out, draftHashFile), []byte(hashOf(notes)), 0o644); err != nil {
		return err
	}
	fmt.Printf("Drafted %s from %d commits; edit it before releasing.\n", path, len(subjects))
	return nil
}

// DraftNotes groups the commit subjects by their `Area:` prefix, in the order areas first appear
// most, under a heading each; subjects with no area go last.
func DraftNotes(last Version, subjects []string) string {
	groups := map[string][]string{}
	var areas []string
	for _, subject := range subjects {
		area, text, ok := strings.Cut(subject, ": ")
		if !ok || strings.ContainsAny(area, " ") {
			area, text = "Other", subject
		}
		if groups[area] == nil {
			areas = append(areas, area)
		}
		groups[area] = append(groups[area], text)
	}
	sort.SliceStable(areas, func(i, j int) bool {
		if (areas[i] == "Other") != (areas[j] == "Other") {
			return areas[j] == "Other"
		}
		return len(groups[areas[i]]) > len(groups[areas[j]])
	})
	var notes strings.Builder
	since := "every commit so far, as there is no release yet"
	if last != (Version{}) {
		since = "the commits since v" + last.String()
	}
	fmt.Fprintf(&notes, "<!-- Draft from %s. Rewrite it for users: what changed for them, and anything they must do. -->\n", since)
	for _, area := range areas {
		fmt.Fprintf(&notes, "\n## %s\n\n", area)
		for _, text := range groups[area] {
			fmt.Fprintf(&notes, "- %s\n", text)
		}
	}
	return notes.String()
}

// CheckNotes says why the notes in dist aren't ready: missing, or not edited since drafted.
func CheckNotes(dist string) error {
	notes, err := os.ReadFile(filepath.Join(dist, NotesFile))
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("no %s: draft it with `task release:notes`, then edit it", filepath.Join(dist, NotesFile))
	} else if err != nil {
		return err
	}
	draft, _ := os.ReadFile(filepath.Join(dist, draftHashFile))
	if strings.TrimSpace(string(draft)) == hashOf(string(notes)) {
		return fmt.Errorf("%s is still the draft: edit it for users first", filepath.Join(dist, NotesFile))
	}
	if strings.TrimSpace(stripComments(string(notes))) == "" {
		return fmt.Errorf("%s is empty", filepath.Join(dist, NotesFile))
	}
	return nil
}

// stripComments is the notes without their HTML comments, as GitHub shows them.
func stripComments(text string) string {
	for {
		start := strings.Index(text, "<!--")
		if start < 0 {
			return text
		}
		end := strings.Index(text[start:], "-->")
		if end < 0 {
			return text[:start]
		}
		text = text[:start] + text[start+end+3:]
	}
}

func hashOf(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

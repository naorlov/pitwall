package garage

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// comment is a line of comments.jsonl: an entry commented on, which the screen marks with •.
type comment struct {
	Path    string    `json:"path"`
	Session string    `json:"session"`
	Text    string    `json:"comment"`
	At      time.Time `json:"at"`
}

func commentsFile() string { return filepath.Join(Dir(), "comments.jsonl") }

// CommentedPaths are the paths of the entries commented on.
func CommentedPaths() map[string]bool {
	paths := map[string]bool{}
	file, err := os.Open(commentsFile())
	if err != nil {
		return paths
	}
	defer file.Close()
	lines := bufio.NewScanner(file)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var c comment
		if json.Unmarshal(lines.Bytes(), &c) == nil {
			paths[c.Path] = true
		}
	}
	return paths
}

func recordComments(paths []string, sessionID, text string, at time.Time) error {
	var lines strings.Builder
	for _, path := range paths {
		line, _ := json.Marshal(comment{path, sessionID, text, at})
		lines.Write(append(line, '\n'))
	}
	return appendTo(commentsFile(), lines.String())
}

// DeletionLogPath is the file each deletion is recorded in: when, the size in bytes and as shown, and
// the path.
func DeletionLogPath() string { return filepath.Join(Dir(), "deleted.log") }

func recordDeletion(path string, size int64, at time.Time) error {
	return appendTo(DeletionLogPath(), fmt.Sprintf("%s\t%d\t%s\t%s\n", at.Format(time.RFC3339), size, FormatSize(size), path))
}

func appendTo(path, text string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	_, err = file.WriteString(text)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}

package gdoc

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

// How often the watcher reads a Doc's revision: often while the pane shows it, else now and then.
const (
	ShownInterval  = 5 * time.Second
	HiddenInterval = time.Minute
)

// Watcher keeps the Docs in an artifacts directory synced with Google, looking every second for a
// Doc due: one the agent edited, one asked to be checked, or one not checked for its interval.
type Watcher struct {
	NewClient func() (*Client, error)
	// Tell hands the agent that owns the artifact file a request.
	Tell func(file, request string)
	Now  func() time.Time

	mu         sync.Mutex
	dir, shown string
	client     *Client
}

// SetWatched sets the artifacts directory to watch and the artifact the pane shows.
func (w *Watcher) SetWatched(dir, shown string) {
	w.mu.Lock()
	w.dir, w.shown = dir, shown
	w.mu.Unlock()
}

func (w *Watcher) Run(stop <-chan struct{}) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			w.SyncDue()
		}
	}
}

// SyncDue syncs each Doc due.
func (w *Watcher) SyncDue() {
	w.mu.Lock()
	dir, shown := w.dir, w.shown
	w.mu.Unlock()
	if dir == "" {
		return
	}
	linkFiles, _ := filepath.Glob(filepath.Join(dir, "gdoc-*.gdoc"))
	for _, linkFile := range linkFiles {
		file := strings.TrimSuffix(linkFile, ".gdoc") + ".md"
		if w.due(file, file == shown) {
			w.sync(file)
		}
	}
}

func (w *Watcher) now() time.Time {
	if w.Now != nil {
		return w.Now()
	}
	return time.Now()
}

func (w *Watcher) due(file string, shown bool) bool {
	docState, err := ReadState(file)
	if err != nil {
		return false
	}
	ours, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	base, _ := os.ReadFile(BaseFile(file))
	edited := string(ours) != string(base) && (docState.Mode != ModePropose || string(ours) != docState.SyncedText)
	interval := HiddenInterval
	if shown {
		interval = ShownInterval
	}
	if docState.Error != "" && !edited && !docState.CheckNow {
		interval = HiddenInterval
	}
	return docState.CheckNow || edited && docState.Error == "" || w.now().Sub(docState.CheckedAt) >= interval
}

// sync syncs the Doc file holds a tab of under a lock, so that of several panes on the project one writes
// the Doc at a time.
func (w *Watcher) sync(file string) {
	docState, err := ReadState(file)
	if err != nil {
		return
	}
	// In the temporary dir, not beside the artifact, where pitwall sync would carry it to other machines.
	sum := sha256.Sum256([]byte(docState.ID))
	lock, err := os.OpenFile(filepath.Join(os.TempDir(), "pitwall-gdoc-"+hex.EncodeToString(sum[:8])+".lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return
	}
	defer lock.Close()
	if unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
		return
	}
	defer unix.Flock(int(lock.Fd()), unix.LOCK_UN)
	w.mu.Lock()
	client := w.client
	if client == nil {
		var err error
		if client, err = w.NewClient(); err != nil {
			w.mu.Unlock()
			if docState, readErr := ReadState(file); readErr == nil {
				docState.Error, docState.CheckedAt, docState.CheckNow = err.Error(), w.now(), false
				WriteState(file, docState)
			}
			return
		}
		w.client = client
	}
	w.mu.Unlock()
	Sync(client, file, w.now(), func(file, request string) {
		if w.Tell != nil {
			w.Tell(file, request)
		}
	})
}

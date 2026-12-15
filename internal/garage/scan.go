// Package garage is the disk browser: a scan of a folder's tree, the screen that browses it, and the
// comments on its entries it sends a session.
package garage

import (
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
)

// Entry is a file or folder in a scan. Entries hold names, not paths, and only what the screen shows,
// so a scan of a whole home folder stays small.
type Entry struct {
	Name string
	// Size is the bytes the entry takes on disk, a folder's contents included, as ncdu counts them:
	// blocks in use, and a file with several hard links only once.
	Size int64
	// ChangedAt is when the entry last changed, in Unix seconds: for a folder, the newest change in it.
	ChangedAt int64
	Folder    bool
	// OtherDisk is a folder on another disk than the one scanned, such as a mount, which isn't entered.
	OtherDisk  bool
	Unreadable bool
	Entries    []Entry
}

// Progress counts what a scan has found so far, for the screen to show while it runs.
type Progress struct {
	Entries atomic.Int64
	Bytes   atomic.Int64
}

type fileID struct{ device, inode uint64 }

type scanner struct {
	device   uint64
	progress *Progress
	// slots bounds the folders read at once; a folder read when none is free is read inline.
	slots    chan struct{}
	seenLock sync.Mutex
	seen     map[fileID]bool
}

// Scan reads the tree at path, staying on its disk, counting into progress as it goes.
func Scan(path string, progress *Progress) (Entry, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return Entry{}, err
	}
	s := &scanner{device: uint64(info.Sys().(*syscall.Stat_t).Dev), progress: progress,
		slots: make(chan struct{}, 4*runtime.NumCPU()), seen: map[fileID]bool{}}
	root := s.entryOf(filepath.Base(path), info)
	if root.Folder && !root.OtherDisk {
		s.fill(path, &root)
	}
	return root, nil
}

func (s *scanner) entryOf(name string, info os.FileInfo) Entry {
	stat := info.Sys().(*syscall.Stat_t)
	entry := Entry{Name: name, ChangedAt: info.ModTime().Unix(), Folder: info.IsDir()}
	if entry.Folder && uint64(stat.Dev) != s.device {
		entry.OtherDisk = true
		return entry
	}
	if !entry.Folder && stat.Nlink > 1 {
		id := fileID{uint64(stat.Dev), uint64(stat.Ino)}
		s.seenLock.Lock()
		counted := s.seen[id]
		s.seen[id] = true
		s.seenLock.Unlock()
		if counted {
			return entry
		}
	}
	entry.Size = int64(stat.Blocks) * 512
	s.progress.Entries.Add(1)
	s.progress.Bytes.Add(entry.Size)
	return entry
}

// fill reads the folder at path into folder, its subfolders in parallel while slots are free, and
// adds up their sizes and latest changes.
func (s *scanner) fill(path string, folder *Entry) {
	listed, err := os.ReadDir(path)
	if err != nil {
		folder.Unreadable = true
		return
	}
	folder.Entries = make([]Entry, 0, len(listed))
	for _, item := range listed {
		if info, err := item.Info(); err == nil {
			folder.Entries = append(folder.Entries, s.entryOf(item.Name(), info))
		}
	}
	var subfolders sync.WaitGroup
	for i := range folder.Entries {
		entry := &folder.Entries[i]
		if !entry.Folder || entry.OtherDisk {
			continue
		}
		entryPath := filepath.Join(path, entry.Name)
		select {
		case s.slots <- struct{}{}:
			subfolders.Go(func() {
				s.fill(entryPath, entry)
				<-s.slots
			})
		default:
			s.fill(entryPath, entry)
		}
	}
	subfolders.Wait()
	for _, entry := range folder.Entries {
		folder.Size += entry.Size
		folder.ChangedAt = max(folder.ChangedAt, entry.ChangedAt)
	}
}

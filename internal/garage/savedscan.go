package garage

import (
	"bufio"
	"cmp"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"pitwall/internal/state"
)

// Dir is garage's folder in the state root: its scans, the entries commented on and the log of
// deletions.
func Dir() string { return filepath.Join(state.StateHome(), "garage") }

// SavedScan is a scan kept on disk, so reopening the folder needs no new scan.
type SavedScan struct {
	Root      string
	ScannedAt time.Time
	Tree      Entry
}

func scanFile(root string) string {
	return filepath.Join(Dir(), "scans", cmp.Or(strings.ReplaceAll(strings.Trim(root, "/"), "/", "-"), "root"))
}

// scanHeader starts a saved scan. The entries follow depth first, each as its name, size, change
// time, flags and, for a folder, its count of entries, in varints, written as the tree is walked so
// no second copy of a large scan is held in memory.
const scanHeader = "garage scan 1\n"

const (
	folderFlag = 1 << iota
	otherDiskFlag
	unreadableFlag
)

func LoadScan(root string) (SavedScan, bool) {
	file, err := os.Open(scanFile(root))
	if err != nil {
		return SavedScan{}, false
	}
	defer file.Close()
	r := scanReader{Reader: bufio.NewReader(file)}
	saved := SavedScan{Root: r.readText(), ScannedAt: time.Unix(0, r.readVarint())}
	if r.err != nil || saved.Root != root {
		return SavedScan{}, false
	}
	saved.Tree = r.readEntry()
	return saved, r.err == nil
}

// Save writes the scan through a temporary file, so a reader never sees half of it.
func (s SavedScan) Save() error {
	path := scanFile(s.Root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".scan-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	w := &scanWriter{Writer: bufio.NewWriter(file)}
	w.WriteString(scanHeader)
	w.writeText(s.Root)
	w.writeVarint(s.ScannedAt.UnixNano())
	w.writeEntry(s.Tree)
	if err := w.Flush(); err != nil {
		file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

type scanWriter struct {
	*bufio.Writer
	varint [binary.MaxVarintLen64]byte
}

func (w *scanWriter) writeVarint(n int64)   { w.Write(binary.AppendVarint(w.varint[:0], n)) }
func (w *scanWriter) writeUvarint(n int)    { w.Write(binary.AppendUvarint(w.varint[:0], uint64(n))) }
func (w *scanWriter) writeText(text string) { w.writeUvarint(len(text)); w.WriteString(text) }

func (w *scanWriter) writeEntry(e Entry) {
	w.writeText(e.Name)
	w.writeVarint(e.Size)
	w.writeVarint(e.ChangedAt)
	var flags byte
	if e.Folder {
		flags |= folderFlag
	}
	if e.OtherDisk {
		flags |= otherDiskFlag
	}
	if e.Unreadable {
		flags |= unreadableFlag
	}
	w.WriteByte(flags)
	if e.Folder {
		w.writeUvarint(len(e.Entries))
		for _, entry := range e.Entries {
			w.writeEntry(entry)
		}
	}
}

// scanReader reads a saved scan, keeping the first error, after which it reads only zeros.
type scanReader struct {
	*bufio.Reader
	err     error
	started bool
}

func (r *scanReader) readVarint() int64 {
	r.checkHeader()
	n, err := binary.ReadVarint(r.Reader)
	r.recordErr(err)
	return n
}

func (r *scanReader) readUvarint() uint64 {
	n, err := binary.ReadUvarint(r.Reader)
	r.recordErr(err)
	return n
}

func (r *scanReader) readText() string {
	r.checkHeader()
	n := r.readUvarint()
	if r.err != nil || n > 1<<16 {
		r.recordErr(errors.New("garage: a name too long for a scan"))
		return ""
	}
	buffer := make([]byte, n)
	_, err := io.ReadFull(r.Reader, buffer)
	r.recordErr(err)
	return string(buffer)
}

func (r *scanReader) readEntry() Entry {
	e := Entry{Name: r.readText(), Size: r.readVarint(), ChangedAt: r.readVarint()}
	flags, err := r.ReadByte()
	r.recordErr(err)
	e.Folder, e.OtherDisk, e.Unreadable = flags&folderFlag != 0, flags&otherDiskFlag != 0, flags&unreadableFlag != 0
	if e.Folder && r.err == nil {
		n := r.readUvarint()
		e.Entries = make([]Entry, 0, min(n, 1<<16))
		for range n {
			if r.err != nil {
				break
			}
			e.Entries = append(e.Entries, r.readEntry())
		}
	}
	return e
}

// checkHeader checks, before the first read, that the file is a saved scan of this format.
func (r *scanReader) checkHeader() {
	if r.started {
		return
	}
	r.started = true
	header := make([]byte, len(scanHeader))
	if _, err := io.ReadFull(r.Reader, header); err != nil || string(header) != scanHeader {
		r.recordErr(cmp.Or(err, errors.New("garage: not a saved scan")))
	}
}

// recordErr keeps err if it's the first.
func (r *scanReader) recordErr(err error) {
	if r.err == nil {
		r.err = err
	}
}

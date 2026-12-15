package garage

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func writeFileOf(t *testing.T, path string, size int, changed time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, size), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, changed, changed); err != nil {
		t.Fatal(err)
	}
}

func onDisk(t *testing.T, path string) int64 {
	t.Helper()
	var stat syscall.Stat_t
	if err := syscall.Lstat(path, &stat); err != nil {
		t.Fatal(err)
	}
	return int64(stat.Blocks) * 512
}

func entryNamed(t *testing.T, folder Entry, name string) Entry {
	t.Helper()
	for _, entry := range folder.Entries {
		if entry.Name == name {
			return entry
		}
	}
	t.Fatalf("no %q in %q", name, folder.Name)
	return Entry{}
}

func TestAScanCountsTheBlocksInUseAndAFoldersNewestChange(t *testing.T) {
	root := t.TempDir()
	old, recent := time.Unix(1_700_000_000, 0), time.Unix(1_760_000_000, 0)
	writeFileOf(t, filepath.Join(root, "big"), 300_000, old)
	writeFileOf(t, filepath.Join(root, "photos", "a.jpg"), 50_000, old)
	writeFileOf(t, filepath.Join(root, "photos", "2025", "b.jpg"), 70_000, recent)
	os.Chtimes(filepath.Join(root, "photos", "2025"), old, old)
	os.Chtimes(filepath.Join(root, "photos"), old, old)

	var progress Progress
	tree, err := Scan(root, &progress)
	if err != nil {
		t.Fatal(err)
	}
	photos := entryNamed(t, tree, "photos")
	want := onDisk(t, filepath.Join(root, "photos")) + onDisk(t, filepath.Join(root, "photos", "a.jpg")) +
		onDisk(t, filepath.Join(root, "photos", "2025")) + onDisk(t, filepath.Join(root, "photos", "2025", "b.jpg"))
	if !photos.Folder || photos.Size != want {
		t.Fatalf("photos is %d bytes, folder %v; want %d", photos.Size, photos.Folder, want)
	}
	if photos.ChangedAt != recent.Unix() {
		t.Fatalf("photos changed %v, want its newest file's %v", time.Unix(photos.ChangedAt, 0), recent)
	}
	if big := entryNamed(t, tree, "big"); big.Size != onDisk(t, filepath.Join(root, "big")) || big.Folder {
		t.Fatalf("big is %+v", big)
	}
	if tree.Size != onDisk(t, root)+photos.Size+onDisk(t, filepath.Join(root, "big")) {
		t.Fatalf("the root's %d bytes aren't the sum of what's in it", tree.Size)
	}
	if progress.Entries.Load() != 6 || progress.Bytes.Load() != tree.Size {
		t.Fatalf("progress counted %d entries, %d bytes", progress.Entries.Load(), progress.Bytes.Load())
	}
}

func TestAFileWithSeveralHardLinksIsCountedOnce(t *testing.T) {
	root := t.TempDir()
	writeFileOf(t, filepath.Join(root, "a", "data"), 200_000, time.Now())
	os.MkdirAll(filepath.Join(root, "b"), 0o755)
	if err := os.Link(filepath.Join(root, "a", "data"), filepath.Join(root, "b", "data")); err != nil {
		t.Fatal(err)
	}
	tree, err := Scan(root, &Progress{})
	if err != nil {
		t.Fatal(err)
	}
	a, b := entryNamed(t, entryNamed(t, tree, "a"), "data"), entryNamed(t, entryNamed(t, tree, "b"), "data")
	if a.Size+b.Size != onDisk(t, filepath.Join(root, "a", "data")) || a.Size*b.Size != 0 {
		t.Fatalf("the two links count %d and %d bytes", a.Size, b.Size)
	}
}

func TestAnUnreadableFolderIsMarkedAndTheScanGoesOn(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every folder")
	}
	root := t.TempDir()
	writeFileOf(t, filepath.Join(root, "locked", "secret"), 1000, time.Now())
	writeFileOf(t, filepath.Join(root, "open", "file"), 1000, time.Now())
	os.Chmod(filepath.Join(root, "locked"), 0)
	t.Cleanup(func() { os.Chmod(filepath.Join(root, "locked"), 0o755) })
	tree, err := Scan(root, &Progress{})
	if err != nil {
		t.Fatal(err)
	}
	if locked := entryNamed(t, tree, "locked"); !locked.Unreadable || len(locked.Entries) != 0 {
		t.Fatalf("locked is %+v", locked)
	}
	if len(entryNamed(t, tree, "open").Entries) != 1 {
		t.Fatal("the folder beside the unreadable one wasn't read")
	}
}

func TestASavedScanReadsBackAsItWasAndOnlyForItsRoot(t *testing.T) {
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	root := t.TempDir()
	writeFileOf(t, filepath.Join(root, "x", "y", "z.txt"), 5000, time.Unix(1_750_000_000, 0))
	writeFileOf(t, filepath.Join(root, "имя файла.bin"), 9000, time.Unix(1_740_000_000, 0))
	tree, err := Scan(root, &Progress{})
	if err != nil {
		t.Fatal(err)
	}
	tree.Entries = append(tree.Entries, Entry{Name: "mnt", Folder: true, OtherDisk: true}, Entry{Name: "no", Folder: true, Unreadable: true})
	scannedAt := time.Unix(1_765_000_000, 123)
	if err := (SavedScan{Root: root, ScannedAt: scannedAt, Tree: tree}).Save(); err != nil {
		t.Fatal(err)
	}
	saved, ok := LoadScan(root)
	if !ok || !saved.ScannedAt.Equal(scannedAt) || !sameTree(saved.Tree, tree) {
		t.Fatalf("read back %v at %v, ok %v", saved.Tree, saved.ScannedAt, ok)
	}
	if _, ok := LoadScan(filepath.Join(root, "x")); ok {
		t.Fatal("a folder with no saved scan of its own read one")
	}
}

func sameTree(a, b Entry) bool {
	if a.Name != b.Name || a.Size != b.Size || a.ChangedAt != b.ChangedAt || a.Folder != b.Folder ||
		a.OtherDisk != b.OtherDisk || a.Unreadable != b.Unreadable || len(a.Entries) != len(b.Entries) {
		return false
	}
	for i := range a.Entries {
		if !sameTree(a.Entries[i], b.Entries[i]) {
			return false
		}
	}
	return true
}

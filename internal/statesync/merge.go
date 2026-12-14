package statesync

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"pitwall/internal/state"
)

// Entry is a file in a commit: its mode and its blob's hash.
type Entry struct{ Mode, Hash string }

// Tree is a commit's files, by their path in the state dir, with /.
type Tree map[string]Entry

// Blobs reads and writes the contents of files in the repo.
type Blobs interface {
	Read(hash string) ([]byte, error)
	Write(data []byte) (string, error)
}

// MergeResult is what merging this machine's files with the remote's gave: the files, and this machine's
// plans and artifacts it moved to a new path, by the path each had, which their owners are told.
type MergeResult struct {
	Tree Tree
	// Renamed are those whose name the other machine had used for another document.
	Renamed map[string]string
	// Renumbered are decided plans whose number the other machine had given another.
	Renumbered map[string]string
}

// kind is what a document is, which says how it is named and what else may not share its name.
type kind int

const (
	otherFile kind = iota
	plan
	artifact
	idea
)

// document is the files kept under one name: a plan or an artifact with what is kept beside it, or
// an idea with the plan stashed as it, in dir; for any other file, dir is the file's path.
type document struct {
	dir, stem string
	kind      kind
}

// member is one of a document's files: dir/<sub><stem><rest>.
type member struct {
	path, sub, rest string
}

var (
	// documentSuffixes are those of a plan's or artifact's files: itself and what is kept beside it.
	documentSuffixes = []string{".md", ".rounds.json", ".answered", ".thoughts", ".reviewed", ".owner", ".seen"}
	decidedStem      = regexp.MustCompile(`^(\d+)-(.+)\.(approved|rejected)$`)
)

// documentOf is the document path is a file of, and the parts of its path around the document's name.
func documentOf(p string) (document, member) {
	parts := strings.Split(p, "/")
	if len(parts) >= 3 {
		dir, rest := parts[0]+"/"+parts[1], parts[2:]
		switch parts[1] {
		case "plans", "artifacts":
			k := plan
			if parts[1] == "artifacts" {
				k = artifact
			}
			switch {
			case len(rest) == 2 && rest[0] == "archive" && strings.HasSuffix(rest[1], ".md") && rest[1] != ".md":
				return document{dir, strings.TrimSuffix(rest[1], ".md"), k}, member{p, "archive/", ".md"}
			case len(rest) == 1:
				for _, suffix := range documentSuffixes {
					if stem, ok := strings.CutSuffix(rest[0], suffix); ok && stem != "" {
						return document{dir, stem, k}, member{p, "", suffix}
					}
				}
			default:
				if stem, ok := strings.CutSuffix(rest[0], ".versions"); ok && stem != "" {
					return document{dir, stem, k}, member{p, "", ".versions/" + strings.Join(rest[1:], "/")}
				}
			}
		case "later":
			if rest[0] == "dropped" && len(rest) >= 2 {
				dir, rest = dir+"/dropped", rest[1:]
			}
			if stem, ok := strings.CutSuffix(rest[0], ".md"); ok && stem != "" && len(rest) == 1 {
				return document{dir, stem, idea}, member{p, "", ".md"}
			}
			if stem, ok := strings.CutSuffix(rest[0], ".plan"); ok && stem != "" && len(rest) >= 2 {
				return document{dir, stem, idea}, member{p, "", ".plan/" + strings.Join(rest[1:], "/")}
			}
		}
	}
	return document{dir: p}, member{path: p}
}

// path is the member's path with the document named stem: for any other file, which has none, stem is
// a new path for it, or "" for its own.
func (d document) path(m member, stem string) string {
	if d.kind == otherFile {
		return cmp.Or(stem, d.dir)
	}
	return d.dir + "/" + m.sub + stem + m.rest
}

// project is the project folder the document is in, "" for a file at the state dir's top.
func (d document) project() string {
	project, _, ok := strings.Cut(d.dir, "/")
	if !ok {
		return ""
	}
	return project
}

// isMain is whether the member is the document itself rather than something kept beside it.
func (m member) isMain() bool { return m.rest == ".md" }

// neverSplits is whether a change to the member on both machines is merged, or one side's kept,
// rather than splitting the document in two: what is kept beside a document only to mark it, and
// files every project or the whole state dir has one of.
func (d document) neverSplits(m member) bool {
	switch {
	case d.kind == otherFile:
		name, inProject := path.Base(d.dir), strings.Count(d.dir, "/") == 1
		return d.dir == ".gitignore" || d.dir == "settings.json" || name == "unfolded" ||
			inProject && (name == state.ProjectFile || name == state.MovedToFile)
	case m.rest == ".owner", m.rest == ".reviewed", m.rest == ".seen", m.rest == ".answered", strings.HasPrefix(m.rest, ".versions/"):
		return true
	}
	return false
}

type merger struct {
	base, ours, theirs, result Tree
	blobs                      Blobs
	// onDisk is whether a file is in the working tree, as one git doesn't track may be.
	onDisk func(path string) bool
	added  map[string]bool
	merged MergeResult
}

// Merge merges the files ours and theirs changed since base, a document at a time. A document
// changed on one side only takes that side's files; changed on both, it is merged file by file where
// the two changed different files. Where both changed one of its files differently, this machine's
// version stays and the other's is filed beside it under a new name, unless one side deleted it,
// which the other's keeps, or both added it, which the other's keeps and this machine's moves to a
// new name. Marks kept beside a document, project records, settings and the like are merged.
// Decided plans numbered alike on both take new numbers on this side.
func Merge(base, ours, theirs Tree, blobs Blobs, onDisk func(path string) bool) (MergeResult, error) {
	m := &merger{base: base, ours: ours, theirs: theirs, result: Tree{}, blobs: blobs, onDisk: onDisk, added: map[string]bool{},
		merged: MergeResult{Renamed: map[string]string{}, Renumbered: map[string]string{}}}
	documents := map[document][]member{}
	for _, tree := range []Tree{base, ours, theirs} {
		for p := range tree {
			d, mem := documentOf(p)
			if !slices.Contains(documents[d], mem) {
				documents[d] = append(documents[d], mem)
			}
		}
	}
	for _, d := range slices.SortedFunc(maps.Keys(documents), compareDocuments) {
		if err := m.mergeDocument(d, documents[d]); err != nil {
			return MergeResult{}, err
		}
	}
	m.renumberDecidedPlans()
	m.merged.Tree = m.result
	return m.merged, nil
}

func compareDocuments(a, b document) int {
	return cmp.Or(strings.Compare(a.dir, b.dir), strings.Compare(a.stem, b.stem))
}

func (m *merger) mergeDocument(d document, members []member) error {
	var conflicts []member
	split := false
	for _, mem := range members {
		b, inBase := m.base[mem.path]
		o, inOurs := m.ours[mem.path]
		t, inTheirs := m.theirs[mem.path]
		switch {
		case inOurs == inBase && o == b:
			m.set(mem.path, m.theirs)
		case inTheirs == inBase && t == b, inOurs == inTheirs && o == t:
			m.set(mem.path, m.ours)
		default:
			conflicts = append(conflicts, mem)
			split = split || !d.neverSplits(mem)
		}
	}
	if !split {
		for _, mem := range conflicts {
			if err := m.mergeFile(mem.path); err != nil {
				return err
			}
		}
		return nil
	}
	switch {
	case !m.has(m.ours, d, members):
		m.take(d, members, m.theirs)
	case !m.has(m.theirs, d, members):
		m.take(d, members, m.ours)
	case !m.has(m.base, d, members):
		m.take(d, members, m.theirs)
		newStem := m.freeStem(d)
		for old, moved := range m.addUnder(d, members, m.ours, newStem) {
			m.merged.Renamed[old] = moved
		}
	default:
		m.take(d, members, m.ours)
		m.addUnder(d, members, m.theirs, m.freeStem(d))
	}
	return nil
}

// set makes the result's file at p side's, or no file when side has none.
func (m *merger) set(p string, side Tree) {
	if entry, ok := side[p]; ok {
		m.result[p] = entry
	} else {
		delete(m.result, p)
	}
}

func (m *merger) take(d document, members []member, side Tree) {
	for _, mem := range members {
		m.set(mem.path, side)
	}
}

// addUnder adds side's files of the document to the result under newStem, and gives where its .md went.
func (m *merger) addUnder(d document, members []member, side Tree, newStem string) map[string]string {
	moved := map[string]string{}
	for _, mem := range members {
		if entry, ok := side[mem.path]; ok {
			to := d.path(mem, newStem)
			m.result[to], m.added[to] = entry, true
			if mem.isMain() || d.kind == otherFile {
				moved[mem.path] = to
			}
		}
	}
	return moved
}

// has is whether side has the document: its .md, or for one with none, any of its files.
func (m *merger) has(side Tree, d document, members []member) bool {
	hasMain := slices.ContainsFunc(members, member.isMain)
	return slices.ContainsFunc(members, func(mem member) bool {
		_, ok := side[mem.path]
		return ok && (mem.isMain() || !hasMain)
	})
}

// mergeFile settles a file both sides changed differently that one document's two versions needn't
// be kept for: merged where its kind can be, else this machine's, or whichever side still has it.
func (m *merger) mergeFile(p string) error {
	o, inOurs := m.ours[p]
	t, inTheirs := m.theirs[p]
	if !inOurs {
		m.set(p, m.theirs)
		return nil
	}
	if !inTheirs {
		m.set(p, m.ours)
		return nil
	}
	var merge func(base, ours, theirs []byte) []byte
	switch {
	case p == "settings.json":
		merge = mergeJSON
	case strings.Count(p, "/") == 1 && path.Base(p) == state.ProjectFile:
		merge = mergeProjectRecords
	case strings.HasSuffix(p, ".answered"):
		merge = func(_, ours, theirs []byte) []byte { return mergeLines(ours, theirs) }
	default:
		m.result[p] = o
		return nil
	}
	var base []byte
	if b, ok := m.base[p]; ok {
		var err error
		if base, err = m.blobs.Read(b.Hash); err != nil {
			return err
		}
	}
	ours, err := m.blobs.Read(o.Hash)
	if err != nil {
		return err
	}
	theirs, err := m.blobs.Read(t.Hash)
	if err != nil {
		return err
	}
	hash, err := m.blobs.Write(merge(base, ours, theirs))
	if err != nil {
		return err
	}
	m.result[p] = Entry{o.Mode, hash}
	return nil
}

// taken is whether p is a file on either side, one this merge added, or one on disk.
func (m *merger) taken(p string) bool {
	_, inOurs := m.ours[p]
	_, inTheirs := m.theirs[p]
	return inOurs || inTheirs || m.added[p] || m.onDisk(p)
}

// takenUnder is whether any file on either side, or added by this merge, is under the folder prefix.
func (m *merger) takenUnder(prefix string) bool {
	for _, files := range []map[string]bool{treePaths(m.ours), treePaths(m.theirs), m.added} {
		for p := range files {
			if strings.HasPrefix(p, prefix+"/") {
				return true
			}
		}
	}
	return m.onDisk(prefix)
}

func treePaths(tree Tree) map[string]bool {
	paths := make(map[string]bool, len(tree))
	for p := range tree {
		paths[p] = true
	}
	return paths
}

// freeStem is a name for a second document named as d is: a decided plan takes its project's next
// number; a plan or artifact <name>-2, -3 and so on, whichever no plan or artifact of its project
// has; an idea, or any other file, the same within its folder.
func (m *merger) freeStem(d document) string {
	if parts := decidedStem.FindStringSubmatch(d.stem); d.kind == plan && parts != nil {
		return fmt.Sprintf("%d-%s.%s", m.lastDecidedNumber(d.dir)+1, parts[2], parts[3])
	}
	if d.kind == otherFile {
		dir, name := path.Split(d.dir)
		extension := path.Ext(name)
		if extension == name {
			extension = ""
		}
		stem := strings.TrimSuffix(name, extension)
		for n := 2; ; n++ {
			if candidate := fmt.Sprintf("%s%s-%d%s", dir, stem, n, extension); !m.taken(candidate) {
				return candidate
			}
		}
	}
	for n := 2; ; n++ {
		candidate := d.stem + "-" + strconv.Itoa(n)
		if !m.stemTaken(d, candidate) {
			return candidate
		}
	}
}

func (m *merger) stemTaken(d document, stem string) bool {
	if d.kind == idea {
		return m.taken(d.dir+"/"+stem+".md") || m.takenUnder(d.dir+"/"+stem+".plan")
	}
	project := d.project()
	for _, dir := range []string{project + "/plans", project + "/artifacts"} {
		for _, suffix := range documentSuffixes {
			if m.taken(dir + "/" + stem + suffix) {
				return true
			}
		}
		if m.takenUnder(dir + "/" + stem + ".versions") {
			return true
		}
	}
	if m.taken(project+"/artifacts/archive/"+stem+".md") || m.taken(project+"/plans/archive/"+stem+".md") {
		return true
	}
	for _, files := range []map[string]bool{treePaths(m.ours), treePaths(m.theirs), m.added} {
		for p := range files {
			if d, mem := documentOf(p); d.dir == project+"/plans" && mem.isMain() {
				if parts := decidedStem.FindStringSubmatch(d.stem); parts != nil && parts[2] == stem {
					return true
				}
			}
		}
	}
	return false
}

// lastDecidedNumber is the highest number a decided plan in plansDir has on either side, or that
// this merge gave one.
func (m *merger) lastDecidedNumber(plansDir string) int {
	last := 0
	for _, files := range []map[string]bool{treePaths(m.ours), treePaths(m.theirs), m.added, treePaths(m.result)} {
		for p := range files {
			if d, mem := documentOf(p); d.dir == plansDir && mem.isMain() {
				if parts := decidedStem.FindStringSubmatch(d.stem); parts != nil {
					n, _ := strconv.Atoi(parts[1])
					last = max(last, n)
				}
			}
		}
	}
	return last
}

// renumberDecidedPlans gives each decided plan of this machine's that shares its number with one of
// the other's, in the same project, the project's next number.
func (m *merger) renumberDecidedPlans() {
	byNumber := map[string]map[int][]document{}
	for p := range m.result {
		d, mem := documentOf(p)
		parts := decidedStem.FindStringSubmatch(d.stem)
		if d.kind != plan || !mem.isMain() || parts == nil {
			continue
		}
		n, _ := strconv.Atoi(parts[1])
		if byNumber[d.dir] == nil {
			byNumber[d.dir] = map[int][]document{}
		}
		byNumber[d.dir][n] = append(byNumber[d.dir][n], d)
	}
	for _, dir := range slices.Sorted(maps.Keys(byNumber)) {
		for _, n := range slices.Sorted(maps.Keys(byNumber[dir])) {
			clashing := byNumber[dir][n]
			if len(clashing) < 2 {
				continue
			}
			slices.SortFunc(clashing, compareDocuments)
			// The other machine's keep their number; with none among them, the first does.
			keeps := slices.IndexFunc(clashing, func(d document) bool {
				_, ok := m.theirs[d.dir+"/"+d.stem+".md"]
				_, archived := m.theirs[d.dir+"/archive/"+d.stem+".md"]
				return ok || archived
			})
			keeps = max(keeps, 0)
			for i, d := range clashing {
				if i != keeps {
					m.move(d, m.freeStem(d))
				}
			}
		}
	}
}

// move gives the result's files of the document d a new stem.
func (m *merger) move(d document, newStem string) {
	for p, entry := range m.result {
		if other, mem := documentOf(p); other == d {
			to := d.path(mem, newStem)
			delete(m.result, p)
			m.result[to], m.added[to] = entry, true
			if mem.isMain() {
				m.merged.Renumbered[p] = to
			}
		}
	}
}

// mergeLines is ours' lines, then those of theirs ours hasn't, as for the numbers of the comments
// answered.
func mergeLines(ours, theirs []byte) []byte {
	var lines []string
	for _, line := range strings.Split(string(ours)+"\n"+string(theirs), "\n") {
		if strings.TrimSpace(line) != "" && !slices.Contains(lines, line) {
			lines = append(lines, line)
		}
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

// mergeProjectRecords keeps each machine's checkouts as the side that changed them has them, and
// both sides' where both did.
func mergeProjectRecords(base, ours, theirs []byte) []byte {
	var b, o, t state.ProjectRecord
	for _, parsed := range []struct {
		text   []byte
		record *state.ProjectRecord
	}{{base, &b}, {ours, &o}, {theirs, &t}} {
		json.Unmarshal(parsed.text, parsed.record)
	}
	merged := state.ProjectRecord{NamedFrom: o.NamedFrom, Checkouts: map[string][]string{}}
	if o.NamedFrom == b.NamedFrom || o.NamedFrom == "" {
		merged.NamedFrom = cmp.Or(t.NamedFrom, o.NamedFrom)
	}
	hosts := slices.Sorted(maps.Keys(o.Checkouts))
	for host := range t.Checkouts {
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	for _, host := range hosts {
		checkouts := o.Checkouts[host]
		switch {
		case slices.Equal(o.Checkouts[host], b.Checkouts[host]):
			checkouts = t.Checkouts[host]
		case !slices.Equal(t.Checkouts[host], b.Checkouts[host]):
			for _, checkout := range t.Checkouts[host] {
				if !slices.Contains(checkouts, checkout) {
					checkouts = append(checkouts, checkout)
				}
			}
		}
		if len(checkouts) > 0 {
			merged.Checkouts[host] = checkouts
		}
	}
	text, _ := json.MarshalIndent(merged, "", "  ")
	return append(text, '\n')
}

// mergeJSON merges two changes to a JSON object key by key, ours where both changed one; ours whole
// when either isn't an object.
func mergeJSON(base, ours, theirs []byte) []byte {
	var b, o, t map[string]any
	json.Unmarshal(base, &b)
	if json.Unmarshal(ours, &o) != nil || json.Unmarshal(theirs, &t) != nil {
		return ours
	}
	text, err := json.Marshal(mergeObjects(b, o, t))
	if err != nil {
		return ours
	}
	return text
}

func mergeObjects(base, ours, theirs map[string]any) map[string]any {
	merged := map[string]any{}
	for _, key := range slices.Sorted(maps.Keys(ours)) {
		merged[key] = ours[key]
	}
	keys := slices.Collect(maps.Keys(ours))
	for key := range theirs {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	for key := range base {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	for _, key := range keys {
		b, inBase := base[key]
		o, inOurs := ours[key]
		t, inTheirs := theirs[key]
		switch {
		case inOurs == inBase && jsonEqual(o, b):
			if inTheirs {
				merged[key] = t
			} else {
				delete(merged, key)
			}
		case inTheirs == inBase && jsonEqual(t, b):
		default:
			bObject, _ := b.(map[string]any)
			oObject, oIsObject := o.(map[string]any)
			tObject, tIsObject := t.(map[string]any)
			if oIsObject && tIsObject {
				merged[key] = mergeObjects(bObject, oObject, tObject)
			} else if !inOurs {
				merged[key] = t
			}
		}
	}
	return merged
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

package local

import (
	"context"
	"errors"
	"io/fs"
	"iter"
	"slices"
	"strings"
	"syscall"

	"go.g3deon.com/pkgs/objectstore"
)

// List implements objectstore.Store. It walks the directory tree in key order, reading one directory
// at a time and no object's header, and descends only where the prefix allows.
func (s *Store) List(ctx context.Context, prefix string) iter.Seq2[objectstore.Info, error] {
	return func(yield func(objectstore.Info, error) bool) {
		if err := objectstore.ValidatePrefix(prefix); err != nil {
			yield(objectstore.Info{}, err)
			return
		}
		if err := ctxFault(ctx, "List", "prefix", prefix); err != nil {
			yield(objectstore.Info{}, err)
			return
		}
		// The prefix's complete segments name the directory to start in; what is left of its last
		// segment filters the names there, and only there.
		dirPart, namePrefix := "", prefix
		if i := strings.LastIndexByte(prefix, '/'); i >= 0 {
			dirPart, namePrefix = prefix[:i], prefix[i+1:]
		}
		start, ok := dirPath(dirPart)
		if !ok {
			return // a segment no file name can hold: nothing is stored there
		}
		// A listing by prefix is the part of the full listing that has the prefix, which never
		// goes through a link: so a link among the prefix's directories hides what is behind it.
		real, err := s.realDirectories(start)
		if err != nil {
			yield(objectstore.Info{}, storageFault(err, "List", "prefix", prefix))
			return
		}
		if !real {
			return
		}
		w := &walker{s: s, ctx: ctx, prefix: prefix, yield: yield}
		keyPrefix := ""
		if dirPart != "" {
			keyPrefix = dirPart + "/"
		}
		w.walk(start, keyPrefix, namePrefix)
	}
}

// dirPath is the path under the root of the directory a prefix's complete segments name, "." for the
// root itself. A segment is escaped as in a key, so ".." can never climb out; false when one is too
// long for a file name, which no object can sit under.
func dirPath(dirPart string) (string, bool) {
	if dirPart == "" {
		return ".", true
	}
	segments := strings.Split(dirPart, "/")
	for i, segment := range segments {
		escaped := encodeSegment(segment)
		if len(escaped) > objectstore.MaxSegmentBytes {
			return "", false
		}
		segments[i] = escaped
	}
	return strings.Join(segments, "/"), true
}

// realDirectories reports whether dir, and each directory above it, is a real directory: not
// missing, not a file and not a link, which os.Root would follow while it stays in the root.
func (s *Store) realDirectories(dir string) (bool, error) {
	if dir == "." {
		return true, nil
	}
	parts := strings.Split(dir, "/")
	for i := range parts {
		info, err := s.root.Lstat(strings.Join(parts[:i+1], "/"))
		switch {
		case err != nil && isAbsent(err):
			return false, nil
		case err != nil:
			return false, err
		case !info.IsDir():
			return false, nil
		}
	}
	return true, nil
}

// walker is one listing's state: after it yields an error or the loop breaks, it yields nothing more.
type walker struct {
	s      *Store
	ctx    context.Context
	prefix string
	yield  func(objectstore.Info, error) bool
	done   bool
}

// fail yields err as the listing's last item.
func (w *walker) fail(err error) {
	w.done = true
	w.yield(objectstore.Info{}, err)
}

// entry is one name in a directory: the segment it stands for, and where it sorts among the keys.
type entry struct {
	segment string
	sortKey string // the segment, and a slash for a directory: byte order of the full keys
	de      fs.DirEntry
}

// walk lists the directory at rel, whose keys start with keyPrefix, keeping the names that start
// with namePrefix. A directory or file that vanishes is skipped: the listing may or may not show
// what changes while it runs, and shows what stays once.
func (w *walker) walk(rel, keyPrefix, namePrefix string) {
	if err := ctxFault(w.ctx, "List", "prefix", w.prefix); err != nil {
		w.fail(err)
		return
	}
	// openDir opens the last name with O_DIRECTORY|O_NOFOLLOW: a FIFO, a file or a link swapped in
	// since the ReadDir that named it is ELOOP or ENOTDIR, so it is skipped, never followed or waited
	// on.
	dir, err := w.s.openDir(rel)
	if err != nil {
		if !isAbsent(err) && !errors.Is(err, syscall.ELOOP) {
			w.fail(storageFault(err, "List", "prefix", w.prefix))
		}
		return
	}
	des, err := dir.ReadDir(-1)
	_ = dir.Close() // read only: nothing to lose
	if err != nil {
		if !isAbsent(err) {
			w.fail(storageFault(err, "List", "prefix", w.prefix))
		}
		return
	}

	entries := make([]entry, 0, len(des))
	for _, de := range des {
		// Type is the entry's own, never its target's: a link is skipped, so is a FIFO or a device.
		typ := de.Type()
		if !typ.IsDir() && !typ.IsRegular() {
			continue
		}
		segment, ok := decodeName(de.Name())
		if !ok || !strings.HasPrefix(segment, namePrefix) {
			continue
		}
		sortKey := segment
		if typ.IsDir() {
			sortKey += "/"
		}
		entries = append(entries, entry{segment: segment, sortKey: sortKey, de: de})
	}
	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.sortKey, b.sortKey) })

	for _, e := range entries {
		if w.done {
			return
		}
		if e.de.IsDir() {
			w.walk(joinPath(rel, e.de.Name()), keyPrefix+e.segment+"/", "")
			continue
		}
		w.object(joinPath(rel, e.de.Name()), e.segment, keyPrefix)
	}
}

// object yields the file at rel as an object, unless it has gone or is not one. It asks the root
// for the file's Info rather than the directory entry, which looks the file up by its whole path
// and fails ("file name too long") on a deep key that the root reaches one directory at a time.
func (w *walker) object(rel, segment, keyPrefix string) {
	if err := ctxFault(w.ctx, "List", "prefix", w.prefix); err != nil {
		w.fail(err)
		return
	}
	info, err := w.s.root.Lstat(rel)
	if err != nil {
		if !isAbsent(err) {
			w.fail(storageFault(err, "List", "prefix", w.prefix))
		}
		return
	}
	// A file under the header is no object this store made (Stat calls it corrupt); it has no size
	// to report, so the listing leaves it out.
	if !info.Mode().IsRegular() || info.Size() < headerSize {
		return
	}
	if !w.yield(objectstore.Info{
		Key:      keyPrefix + segment,
		Size:     info.Size() - headerSize,
		Modified: info.ModTime().UTC(),
	}, nil) {
		w.done = true
	}
}

// joinPath is a name under the directory rel, where "." is the root.
func joinPath(rel, name string) string {
	if rel == "." {
		return name
	}
	return rel + "/" + name
}

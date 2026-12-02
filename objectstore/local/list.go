package local

import (
	"context"
	"errors"
	"iter"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"go.g3deon.com/pkgs/objectstore"
)

// List implements objectstore.Store. It walks the directory tree in key order, reading one directory
// at a time and no object's header, and descends only where the prefix allows. It opens the start
// directory once and then every subdirectory on its parent's descriptor, and takes each entry's kind,
// size and time with one fstatat on that descriptor, so an object costs the same at any depth and a
// file system that does not report entry types (DT_UNKNOWN) lists as well as any other.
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
		// openDir opens the last name with O_DIRECTORY|O_NOFOLLOW: a FIFO, a file or a link swapped in
		// since the check above is ELOOP or ENOTDIR, so it is skipped, never followed or waited on.
		dir, err := s.openDir(start)
		if err != nil {
			if !isAbsent(err) && !errors.Is(err, syscall.ELOOP) {
				yield(objectstore.Info{}, storageFault(err, "List", "prefix", prefix))
			}
			return
		}
		w := &walker{ctx: ctx, prefix: prefix, yield: yield}
		keyPrefix := ""
		if dirPart != "" {
			keyPrefix = dirPart + "/"
		}
		w.walk(dir, start, keyPrefix, namePrefix)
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

// entry is one name of a directory that is an object or a subdirectory: the segment it stands for,
// where it sorts among the keys, and what its fstatat said.
type entry struct {
	name     string
	segment  string
	sortKey  string // the segment, and a slash for a directory: byte order of the full keys
	isDir    bool
	size     int64
	modified time.Time
}

// walk lists the directory dir, which is at rel and whose keys start with keyPrefix, keeping the names
// that start with namePrefix, and closes dir. A directory or file that vanishes is skipped: the
// listing may or may not show what changes while it runs, and shows what stays once.
//
// Every entry is looked at before the first is yielded (the order of the keys needs to know which
// are directories), so a loop that breaks early has still paid for its directory. dir is closed as
// soon as its last subdirectory is open, so a chain of directories with one child each, however
// deep, holds one descriptor, not one per level.
func (w *walker) walk(dir *os.File, rel, keyPrefix, namePrefix string) {
	open := true
	release := func() {
		if open {
			open = false
			_ = dir.Close() // read only: nothing to lose
		}
	}
	defer release()

	entries, err := entriesOf(dir, rel, namePrefix)
	if err != nil {
		if !isAbsent(err) {
			w.fail(storageFault(err, "List", "prefix", w.prefix))
		}
		return
	}
	slices.SortFunc(entries, func(a, b entry) int { return strings.Compare(a.sortKey, b.sortKey) })
	lastDir := -1
	for i, e := range entries {
		if e.isDir {
			lastDir = i
		}
	}

	for i, e := range entries {
		if w.done {
			return
		}
		if err := ctxFault(w.ctx, "List", "prefix", w.prefix); err != nil {
			w.fail(err)
			return
		}
		if !e.isDir {
			w.object(e, keyPrefix)
			continue
		}
		child, err := openChild(dir, e.name, rel)
		if i == lastDir {
			release()
		}
		if err != nil {
			if !isAbsent(err) && !errors.Is(err, syscall.ELOOP) {
				w.fail(storageFault(err, "List", "prefix", w.prefix))
			}
			continue
		}
		w.walk(child, joinPath(rel, e.name), keyPrefix+e.segment+"/", "")
	}
}

// entriesOf reads the names of dir and keeps those that are a key segment's escape starting with
// namePrefix and are a directory or a regular file that could be an object, by fstatat on dir's
// descriptor without following a link. Type is the entry's own, never its target's: a link is
// skipped, so is a FIFO or a device, and so is a file under the header, which no object this store
// made can be (Stat calls it corrupt) and has no size to report.
func entriesOf(dir *os.File, rel, namePrefix string) ([]entry, error) {
	names, err := dir.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	entries := make([]entry, 0, len(names))
	err = withFD(dir, func(fd int) error {
		for _, name := range names {
			segment, ok := decodeName(name)
			if !ok || !strings.HasPrefix(segment, namePrefix) {
				continue
			}
			var st unix.Stat_t
			if err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil {
				if errors.Is(err, unix.ENOENT) { // gone since the read
					continue
				}
				return &os.PathError{Op: "fstatat", Path: joinPath(rel, name), Err: err}
			}
			e := entry{name: name, segment: segment, sortKey: segment}
			switch st.Mode & unix.S_IFMT {
			case unix.S_IFDIR:
				e.isDir = true
				e.sortKey += "/"
			case unix.S_IFREG:
				if st.Size < headerSize {
					continue
				}
				e.size = st.Size - headerSize
				e.modified = time.Unix(st.Mtim.Unix()).UTC()
			default:
				continue
			}
			entries = append(entries, e)
		}
		return nil
	})
	return entries, err
}

// openChild opens the subdirectory name of dir, never following a link.
func openChild(dir *os.File, name, rel string) (child *os.File, err error) {
	err = withFD(dir, func(fd int) (err error) {
		child, err = openDirAt(fd, name, joinPath(rel, name))
		return err
	})
	return child, err
}

// object yields e, a regular file entriesOf found, as an object.
func (w *walker) object(e entry, keyPrefix string) {
	if !w.yield(objectstore.Info{Key: keyPrefix + e.segment, Size: e.size, Modified: e.modified}, nil) {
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

package local

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"strings"

	"golang.org/x/sys/unix"
)

// The functions here are the calls os.Root cannot make: ones that act on the last component of a
// path without ever following a link or touching anything but what the call names. They open the
// parent directory through the root, so every directory on the way is checked by os.Root as for any
// other call, and then act on the last name through the parent's descriptor.

// withFD runs fn with the descriptor of the open directory d, which stays open meanwhile.
func withFD(d *os.File, fn func(fd int) error) error {
	rc, err := d.SyscallConn()
	if err != nil {
		return err
	}
	var fnErr error
	if err := rc.Control(func(fd uintptr) { fnErr = fn(int(fd)) }); err != nil {
		return err
	}
	return fnErr
}

// openDir opens the directory at rel (the root itself for "."). The directory that holds it is
// opened through the root, so os.Root checks every directory on the way; the last name is then opened
// on the holder's descriptor with O_DIRECTORY|O_NOFOLLOW, so a link there is never followed (it is
// ELOOP, on Linux and macOS alike) and a FIFO or a file is ENOTDIR at once rather than waited on.
func (s *Store) openDir(rel string) (*os.File, error) {
	if rel == "." {
		return s.root.OpenFile(".", os.O_RDONLY|unix.O_DIRECTORY, 0)
	}
	holder, err := s.root.OpenFile(path.Dir(rel), os.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		return nil, err
	}
	defer holder.Close() // read only: nothing to lose
	var f *os.File
	err = withFD(holder, func(fd int) (err error) {
		f, err = openDirAt(fd, path.Base(rel), rel)
		return err
	})
	return f, err
}

// openDirAt opens the directory name of the directory with descriptor fd, never following a link;
// rel is the path an error reports.
func openDirAt(fd int, name, rel string) (*os.File, error) {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	nfd, err := unix.Openat(fd, name, flags, 0)
	if errors.Is(err, unix.ENOTDIR) || errors.Is(err, unix.EMLINK) {
		// Linux says ENOTDIR for a link and macOS ELOOP: tell a link (ELOOP, refused) from a
		// file or a FIFO (ENOTDIR, nothing to descend into) on both.
		var st unix.Stat_t
		if unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK {
			err = unix.ELOOP
		}
	}
	if err != nil {
		return nil, &os.PathError{Op: "openat", Path: rel, Err: err}
	}
	return os.NewFile(uintptr(nfd), rel), nil
}

// makeDirs opens the directory at dir (the root for "."), making each missing one with mode 0700,
// one name at a time from the root's descriptor: every name is opened with O_NOFOLLOW and every
// mkdir acts on a descriptor, so no step resolves a link, wherever in dir it is (ELOOP; ENOTDIR for
// a file). os.Root.MkdirAll follows a link that stays inside the root, so it cannot be used.
func (s *Store) makeDirs(dir string) (*os.File, error) {
	cur, err := s.root.OpenFile(".", os.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil || dir == "." {
		return cur, err
	}
	for name := range strings.SplitSeq(dir, "/") {
		var next *os.File
		err = withFD(cur, func(fd int) error {
			var err error
			next, err = openDirAt(fd, name, dir)
			if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			if err := unix.Mkdirat(fd, name, 0o700); err != nil && !errors.Is(err, unix.EEXIST) {
				return &os.PathError{Op: "mkdirat", Path: dir, Err: err}
			}
			next, err = openDirAt(fd, name, dir)
			return err
		})
		_ = cur.Close() // read only: nothing to lose
		if err != nil {
			return nil, err
		}
		cur = next
	}
	return cur, nil
}

// inParent runs fn with the descriptor of the directory that holds rel, and rel's last name.
func (s *Store) inParent(rel string, fn func(fd int, name string) error) error {
	dir, err := s.openDir(path.Dir(rel))
	if err != nil {
		return err
	}
	defer dir.Close() // read only: nothing to lose
	return withFD(dir, func(fd int) error { return fn(fd, path.Base(rel)) })
}

// rmdir removes the directory at rel, and nothing else: unlike os.Root.Remove, which tries to unlink
// a file first, it can never remove a file that a concurrent Put has put where the directory was,
// and it fails with ENOTDIR on a link instead of following it.
func (s *Store) rmdir(rel string) error {
	return s.inParent(rel, func(fd int, name string) error {
		err := unix.Unlinkat(fd, name, unix.AT_REMOVEDIR)
		if err != nil {
			return &os.PathError{Op: "unlinkat", Path: rel, Err: err}
		}
		return nil
	})
}

// openObjectFile opens the file at rel for reading, never following a link at its end and never
// waiting on a FIFO, and decides by the status of the file it opened, not of the path. It returns the
// file only when it is a regular one; isDir says the entry is a directory, and a file nil with isDir
// false is some other kind (a link, a FIFO, a socket, a device).
//
// The entry is looked at first, without following a link, and opened only when it is a regular file,
// so a socket (which cannot be opened) or a device (whose open may have effects) is never opened.
// The open then carries O_NOFOLLOW and O_NONBLOCK against a swap after the look, and fstat on the
// opened file has the last word.
func (s *Store) openObjectFile(rel string) (f *os.File, isDir bool, err error) {
	err = s.inParent(rel, func(fd int, name string) error {
		var look unix.Stat_t
		if err := unix.Fstatat(fd, name, &look, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return &os.PathError{Op: "fstatat", Path: rel, Err: err}
		}
		if look.Mode&unix.S_IFMT != unix.S_IFREG {
			isDir = look.Mode&unix.S_IFMT == unix.S_IFDIR
			return nil
		}
		nfd, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if errors.Is(err, unix.ENXIO) || errors.Is(err, unix.EOPNOTSUPP) { // a socket swapped in since the look
			return nil
		}
		if err != nil {
			return &os.PathError{Op: "openat", Path: rel, Err: err}
		}
		var st unix.Stat_t
		if err := unix.Fstat(nfd, &st); err != nil {
			_ = unix.Close(nfd) // the Fstat's error is the one to report
			return &os.PathError{Op: "fstat", Path: rel, Err: err}
		}
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			isDir = st.Mode&unix.S_IFMT == unix.S_IFDIR
			_ = unix.Close(nfd)
			return nil
		}
		// A regular file ignores O_NONBLOCK; clearing it keeps os.File on its plain blocking path.
		if err := unix.SetNonblock(nfd, false); err != nil {
			_ = unix.Close(nfd)
			return &os.PathError{Op: "fcntl", Path: rel, Err: err}
		}
		f = os.NewFile(uintptr(nfd), rel)
		return nil
	})
	return f, isDir, err
}

// unlinkFile removes the file at rel and nothing else: a directory (EISDIR on Linux, EPERM on macOS)
// or a link's target is never touched, and a link is removed itself.
func (s *Store) unlinkFile(rel string) error {
	return s.inParent(rel, func(fd int, name string) error {
		if err := unix.Unlinkat(fd, name, 0); err != nil {
			return &os.PathError{Op: "unlinkat", Path: rel, Err: err}
		}
		return nil
	})
}

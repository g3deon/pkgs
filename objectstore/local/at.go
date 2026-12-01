package local

import (
	"os"
	"path"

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

// openDir opens the directory at rel (the root itself for "."). A FIFO, a file or a link at its end
// is ENOTDIR at once rather than a wait for a writer.
func (s *Store) openDir(rel string) (*os.File, error) {
	return s.root.OpenFile(rel, os.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW, 0)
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

// openObjectFile opens the file at rel for reading, never following a link at its end (ELOOP) and
// never waiting on a FIFO, and decides by the status of the file it opened, not of the path. It
// returns the file only when it is a regular one; isDir says the entry is a directory, and a file
// nil with isDir false is some other kind (a FIFO, a device).
func (s *Store) openObjectFile(rel string) (f *os.File, isDir bool, err error) {
	err = s.inParent(rel, func(fd int, name string) error {
		nfd, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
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

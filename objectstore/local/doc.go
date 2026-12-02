// Package local is an objectstore.Store that keeps objects in a directory: one file per object, for
// a developer's machine or a single server. It runs on Linux and macOS (it relies on os.Root, whose
// guarantees hold there, and on golang.org/x/sys/unix for the calls os.Root lacks); Windows is not
// supported.
//
// # Usage
//
// The example in tests/units/objectstore/local/example_test.go is the whole cycle:
//
//	ctx := context.Background()
//
//	dir, err := os.MkdirTemp("", "objectstore-local-example")
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	defer os.RemoveAll(dir)
//
//	store, err := local.Open(local.Config{Root: dir}, slog.New(slog.DiscardHandler))
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	defer store.Close()
//
//	_, err = store.Put(ctx, "reports/2026-12.csv", strings.NewReader("id,total\n1,10\n"), objectstore.PutOptions{ContentType: "text/csv"})
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//
//	info, err := store.Stat(ctx, "reports/2026-12.csv")
//	if err != nil {
//		fmt.Println(err)
//		return
//	}
//	fmt.Println(info.Size, info.ContentType)
//
//	for info, err := range store.List(ctx, "reports/") {
//		if err != nil {
//			fmt.Println(err)
//			return
//		}
//		fmt.Println(info.Key)
//	}
//	// Output:
//	// 14 text/csv
//	// reports/2026-12.csv
//
// # Listing
//
// List walks the directories in the order of the keys (not of the escaped names: "A" is the file
// "%41" and still sorts before "a") and reads no header, so it reports Size and Modified and no
// content type or ETag, as every driver does. It skips what the store did not make: symlinks, FIFOs
// and other special files, names that are not an escape of a valid key segment, ".tmp", and a file
// shorter than the header (a driver skips what its rules refuse, so every key List yields is one Get,
// Stat and Delete accept). A directory or file that vanishes while it walks is skipped. A listing by
// prefix never goes through a link either: List("lnk/") yields nothing, as List("") skips lnk, and
// a FIFO is never opened, so a listing never waits on one. It opens the starting directory once and
// each subdirectory on its parent's descriptor, and asks each entry's kind and size of that
// descriptor (never the directory read's own, which a file system may leave unknown), so an object
// costs the same at any depth and the listing works on any file system.
//
// # Opening
//
// Open takes a Config (the one setting, Root, carries the config tags) and a logger; a nil logger
// panics. The directory must exist and be writable: an empty Root is objectstore.ErrInvalidConfig
// (setting "Root", reason "Empty"), and a directory that is missing, is a file or cannot be written
// is objectstore.ErrOpen (pairs "root" and "reason": "Does not exist", "Not a directory", "Not
// writable"; "Not writable" only when the system says permission denied or read-only file system).
// Open proves the directory is writable by making a file in .tmp, renaming it into the directory
// and removing it, so a read-only directory is refused even when it already holds .tmp. A .tmp that
// is a file or a link is refused with the reason "Temporary directory is not a directory": it is
// never followed, and nothing in it is cleaned. Any other failure is ErrOpen wrapping the os error,
// with no reason. Open logs "objectstore.opened" at info level (driver "local", root: the given root made
// absolute and cleaned by filepath.Abs; no symlink in it is resolved). Close releases the directory; calls after it fail with objectstore.ErrStorage and the
// reason "Closed". Several processes may share a root.
//
// # Containment
//
// Every access goes through one os.Root opened at Open, so no key, and no symlink planted inside
// the directory later, can lead a call outside it. The root itself may be a symlink: it is resolved
// once, at Open. A symlink is never an object: Get, Stat and Delete of a key whose file is a link
// fail with objectstore.ErrStorage (reason "Not an object file"), and List skips links. A link in
// the middle of a path is followed only when it is relative and stays inside the root (os.Root's
// rule); one that leads out, and any absolute one, even to a directory inside the root, fails with
// ErrStorage wrapping the os error. A link is never followed at the end of a path, nor as the
// directory that holds the last name: the store opens both on their holder's descriptor with
// O_NOFOLLOW, so even a link swapped in while a call runs is refused there (a key's file that is a
// link is "Not an object file", and so is a link as the directory that holds it for Get and Stat,
// ErrStorage for Delete; List skips it and Open's cleanup never enters it). Only the directories further up are checked by os.Root, which
// follows a link there only while it is relative and stays inside the root. The kind of the entry is taken from the file
// that was opened, so a FIFO is never waited on, and a socket or a device is never opened: all are
// "Not an object file". Put follows no link at all: it makes and opens the key's directories one
// name at a time from the root's descriptor with O_NOFOLLOW, and renames the temporary file from
// .tmp's descriptor into the last of them, so a link anywhere in a key's directories, one that stays
// inside the root or one that leads out, is refused with ErrStorage (reason "Not an object file"),
// nothing is written through it (not even a directory on its far side) and the temporary file is
// removed. A Put over a key whose file is a link replaces the link and leaves its target alone.
// Files are created 0600 and directories 0700 (the process's umask may narrow them further).
//
// # Names on disk
//
// Each key segment becomes one directory or file name, escaped so that it is safe on
// case-insensitive and normalization-insensitive file systems (APFS by default): the bytes a-z, 0-9,
// "-" and "_" stay; "." stays except as the first byte; every other byte (uppercase, a space, "%",
// each byte of a non-ASCII character) becomes "%" and two lowercase hex digits. The key
// users/123/avatar.png is the file users/123/avatar.png; "A" is "%41" and "a" is "a", so they never
// collide. No name starts with a dot, so ".tmp" in the root is the store's own.
//
// An escaped segment is limited to 255 bytes, the most a file name can hold, so local refuses one
// key that the other drivers accept: a segment of 255 lowercase ASCII letters fits, but one of 255
// capitals (three bytes each) does not, nor does one of 86 capitals. It is
// objectstore.ErrInvalidKey with the reason "Segment too long for a directory", from every method,
// never the key itself.
//
// # On disk
//
// An object is one file: a header of 512 bytes, then the object's bytes. The header is the line
// "objectstore/local 1", the ETag (32 lowercase hex digits), the content type, then newlines up to
// 512 bytes. Size is the file's size minus 512 and Modified is the file's modification time in
// UTC. The files are not raw copies of the objects, so a static file server cannot serve the
// directory. A file under 512 bytes, or whose header does not parse, is objectstore.ErrStorage with
// the reason "Corrupt object file".
//
// Put copies the body through a 32 KiB buffer into a file in <root>/.tmp (never holding the body in
// memory), writes the header, flushes the file, makes the key's directories and renames the file
// into place, then flushes the directory. A reader sees the old object or the new one, never
// part of either, and a reader that opened the old file keeps reading it whole. A failed Put removes
// its temporary file and leaves the key as it was. Open removes files in .tmp more than an hour old
// (a crashed Put's), and ".probe-*" files in the root more than an hour old (a crash during Open's
// writability test), and logs "objectstore.tempFiles.removed" at debug level with their count.
//
// # Parent and child keys
//
// A key that is the parent or the child of another ("a" and "a/b") is refused with
// objectstore.ErrKeyConflict, as the memory driver does: a file cannot also be a directory. Only an
// empty directory at the key (left by a crash or a race) is not a key, and a Put over it replaces
// it; a directory holding anything, even only empty directories, is a conflict. Delete removes the
// file and then every directory above it that became empty, up to the root, with rmdir only (it
// never removes a file, and never follows a link); it never removes the root or .tmp, and Delete of
// a directory name is not an error and removes nothing. The key's file itself is removed with unlink
// only, so a Put that fills its place with a directory meanwhile does not make Delete fail: the key
// is absent, and Delete is nil.
//
// # Errors and logs
//
// An absent file, a file where a directory should be, and a directory where the file should be are
// objectstore.ErrNotFound (Delete: nil). A refused permission is objectstore.ErrAccessDenied; any
// other disk failure (a full disk, a link out of the root) is objectstore.ErrStorage wrapping the os
// error. A context that ends is ErrCanceled or ErrTimeout, ahead of a body's error, which is ahead of
// the disk's. The store logs nothing per call: "objectstore.cleanup.failed" at warn level when a
// temporary file or an empty directory cannot be removed after the call's result was decided, and
// "objectstore.dirSync.failed" when the directory of a stored object cannot be flushed.
package local

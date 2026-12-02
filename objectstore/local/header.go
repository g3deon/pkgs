package local

import (
	"bytes"
	"errors"
	"io"

	"go.g3deon.com/pkgs/objectstore"
)

// Every object file starts with a header of headerSize bytes: the line "objectstore/local 1", the
// ETag line (32 lowercase hex digits), the content type line, then newlines up to the size. The
// object's bytes follow. A fixed size means Size is the file's size minus the header, and that a
// Put can write the header last, at offset 0, once it knows the ETag it made.
const (
	headerSize  = 512
	headerMagic = "objectstore/local 1\n"
	etagSize    = 32
)

// errCorrupt says a file does not start with a valid header. It is internal: the caller turns it
// into the fault that names the file's operation.
var errCorrupt = errors.New("corrupt object file")

// encodeHeader makes the header of an object. The content type has been validated, so it is at
// most 255 bytes and the three lines always fit.
func encodeHeader(etag, contentType string) []byte {
	b := make([]byte, headerSize)
	n := copy(b, headerMagic)
	n += copy(b[n:], etag)
	b[n] = '\n'
	n++
	n += copy(b[n:], contentType)
	b[n] = '\n'
	n++
	for ; n < headerSize; n++ {
		b[n] = '\n'
	}
	return b
}

// readHeader reads the header from the start of r, leaving r at the first byte of the object. A
// file that is too short or whose header does not parse is errCorrupt; any other error is the read's.
func readHeader(r io.Reader) (etag, contentType string, err error) {
	var b [headerSize]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return "", "", errCorrupt
		}
		return "", "", err
	}
	rest, ok := bytes.CutPrefix(b[:], []byte(headerMagic))
	if !ok {
		return "", "", errCorrupt
	}
	etagLine, rest, ok := bytes.Cut(rest, []byte{'\n'})
	if !ok || !isETag(etagLine) {
		return "", "", errCorrupt
	}
	typeLine, padding, ok := bytes.Cut(rest, []byte{'\n'})
	if !ok || len(typeLine) == 0 || objectstore.ValidateContentType(string(typeLine)) != nil {
		return "", "", errCorrupt
	}
	if len(bytes.Trim(padding, "\n")) != 0 {
		return "", "", errCorrupt
	}
	return string(etagLine), string(typeLine), nil
}

// isETag reports whether b is 32 lowercase hex digits, the form every Put writes.
func isETag(b []byte) bool {
	if len(b) != etagSize {
		return false
	}
	for _, c := range b {
		if unhex(c) < 0 {
			return false
		}
	}
	return true
}

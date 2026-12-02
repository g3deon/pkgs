package objectstore_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
	"go.g3deon.com/pkgs/objectstore/memory"
)

var _ objectstore.Store = (*memory.Store)(nil)

// blindErrBody is the failure of the fake bodies below.
var blindErrBody = fault.Define(39901, fault.Internal, "Blind body failure")

// blindWait bounds every call that a broken promise could turn into a hang.
const blindWait = 5 * time.Second

// blindHead is an error's text up to the first ": ", the fault's code and its pairs; what follows is
// the cause, which the documentation does not fix.
func blindHead(err error) string {
	if err == nil {
		return ""
	}
	s := err.Error()
	if i := strings.Index(s, ": "); i >= 0 {
		return s[:i]
	}
	return s
}

// blindText is the text a fault with exactly these pairs, in this order, has.
func blindText(code fault.Code, args ...any) string {
	return fault.New(code, args...).Error()
}

func blindPut(t *testing.T, s objectstore.Store, key, body, contentType string) objectstore.Info {
	t.Helper()
	info, err := s.Put(context.Background(), key, strings.NewReader(body), objectstore.PutOptions{ContentType: contentType})
	if err != nil {
		t.Fatalf("Put(%q) error = %v", key, err)
	}
	return info
}

func blindRead(t *testing.T, s objectstore.Store, key string) string {
	t.Helper()
	rc, _, err := s.Get(context.Background(), key)
	if err != nil {
		t.Fatalf("Get(%q) error = %v", key, err)
	}
	defer rc.Close()
	b, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("ReadAll(%q) error = %v", key, err)
	}
	return string(b)
}

func blindKeys(t *testing.T, s objectstore.Store, prefix string) []string {
	t.Helper()
	var keys []string
	for info, err := range s.List(context.Background(), prefix) {
		if err != nil {
			t.Fatalf("List(%q) error = %v", prefix, err)
		}
		keys = append(keys, info.Key)
	}
	return keys
}

// blindOnlyReader hides any Len or WriteTo so the body is of unknown length.
type blindOnlyReader struct{ r io.Reader }

func (b blindOnlyReader) Read(p []byte) (int, error) { return b.r.Read(p) }

// blindFailingBody yields its data, then fails with err.
type blindFailingBody struct {
	data []byte
	err  error
}

func (b *blindFailingBody) Read(p []byte) (int, error) {
	if len(b.data) == 0 {
		return 0, b.err
	}
	n := copy(p, b.data)
	b.data = b.data[n:]
	return n, nil
}

// blindEOFWithData returns its whole data and io.EOF in the same call.
type blindEOFWithData struct {
	data []byte
	done bool
}

func (b *blindEOFWithData) Read(p []byte) (int, error) {
	if b.done {
		return 0, io.EOF
	}
	b.done = true
	return copy(p, b.data), io.EOF
}

// blindCancelingBody cancels the Put's context on its first Read and returns data without an error;
// it counts its Reads.
type blindCancelingBody struct {
	cancel context.CancelFunc
	reads  int
	fail   bool
}

func (b *blindCancelingBody) Read(p []byte) (int, error) {
	b.reads++
	if b.reads > 4 {
		return 0, io.EOF
	}
	b.cancel()
	if b.fail {
		return 0, fault.New(blindErrBody)
	}
	return copy(p, "chunk"), nil
}

// blindBlockingBody blocks until its context ends and then fails with the context's error, as a body
// bound to the context does.
type blindBlockingBody struct{ ctx context.Context }

func (b blindBlockingBody) Read([]byte) (int, error) {
	<-b.ctx.Done()
	return 0, b.ctx.Err()
}

// blindGatedBody blocks its first Read until gate is closed, then yields data.
type blindGatedBody struct {
	started chan struct{}
	gate    chan struct{}
	once    sync.Once
	data    []byte
}

func (b *blindGatedBody) Read(p []byte) (int, error) {
	b.once.Do(func() { close(b.started) })
	<-b.gate
	if len(b.data) == 0 {
		return 0, io.EOF
	}
	n := copy(p, b.data)
	b.data = b.data[n:]
	return n, nil
}

// blindSegments builds a valid-looking key of total bytes, in segments of 200 bytes or fewer, never
// ending in a slash.
func blindSegments(total int) string {
	var b strings.Builder
	for b.Len() < total {
		if b.Len() > 0 {
			b.WriteByte('/')
		}
		n := min(200, total-b.Len())
		b.WriteString(strings.Repeat("k", n))
	}
	s := b.String()
	if strings.HasSuffix(s, "/") {
		s = s[:len(s)-2] + "kk"
	}
	return s
}

// "Module 914": each code with its documented kind and message; "ErrAccessDenied is Internal on purpose".
func TestBlindFaultTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		give        fault.Code
		wantNumber  int
		wantKind    fault.Code
		wantMessage string
	}{
		{"InvalidKey", objectstore.ErrInvalidKey, 91401, fault.InvalidArgument, "Invalid object key"},
		{"InvalidContentType", objectstore.ErrInvalidContentType, 91402, fault.InvalidArgument, "Invalid content type"},
		{"NotFound", objectstore.ErrNotFound, 91403, fault.NotFound, "Object not found"},
		{"KeyConflict", objectstore.ErrKeyConflict, 91404, fault.FailedPrecondition, "The key is a parent or a child of another key"},
		{"BodyRead", objectstore.ErrBodyRead, 91405, fault.InvalidArgument, "Cannot read the content to store"},
		{"Canceled", objectstore.ErrCanceled, 91406, fault.Canceled, "The object store call was canceled"},
		{"Timeout", objectstore.ErrTimeout, 91407, fault.DeadlineExceeded, "The object store call timed out"},
		{"Unavailable", objectstore.ErrUnavailable, 91408, fault.Unavailable, "The object store is unavailable"},
		{"AccessDenied", objectstore.ErrAccessDenied, 91409, fault.Internal, "The object store refused access"},
		{"Storage", objectstore.ErrStorage, 91410, fault.Internal, "Object store failure"},
		{"InvalidConfig", objectstore.ErrInvalidConfig, 91411, fault.InvalidArgument, "Invalid object store setting"},
		{"Open", objectstore.ErrOpen, 91412, fault.Internal, "Cannot open the object store"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.give.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.give.Kind(); got != tt.wantKind {
				t.Errorf("Kind() = %v, want %v", got, tt.wantKind)
			}
			if got := tt.give.Message(); got != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got, tt.wantMessage)
			}
		})
	}
}

// "Everything else is allowed: spaces, %, #, ?, ~, uppercase, any Unicode." with the limits
// MaxKeyBytes and MaxSegmentBytes inclusive.
func TestBlindValidateKeyAccepts(t *testing.T) {
	t.Parallel()
	if n := len(blindSegments(objectstore.MaxKeyBytes)); n != objectstore.MaxKeyBytes {
		t.Fatalf("fixture is %d bytes, want %d", n, objectstore.MaxKeyBytes)
	}
	tests := []struct {
		name    string
		giveKey string
	}{
		{"Plain", "a"},
		{"Nested", "invoices/2026/11/a.pdf"},
		{"Space", "with space/file name"},
		{"Symbols", "100%/#tag/?q=1/~home"},
		{"Uppercase", "UPPER/Case"},
		{"Unicode", "año/日本語/emoji😀"},
		{"DotsInsideSegment", "a/.hidden/..x/x."},
		{"NoBreakSpace", "a\u00a0b"},
		{"LineSeparator", "a\u2028b"},
		{"ExactlyMaxSegment", strings.Repeat("s", objectstore.MaxSegmentBytes)},
		{"ExactlyMaxKey", blindSegments(objectstore.MaxKeyBytes)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if err := objectstore.ValidateKey(tt.giveKey); err != nil {
				t.Errorf("ValidateKey(%q) = %v, want nil", tt.giveKey, err)
			}
		})
	}
}

// "A refused key is ErrInvalidKey with the pairs "argument" ("key") and "reason", never the key
// itself. The first rule broken, in this order, is the reason: ..."
func TestBlindValidateKeyRefuses(t *testing.T) {
	t.Parallel()
	tooLong := blindSegments(objectstore.MaxKeyBytes + 1)
	if len(tooLong) != objectstore.MaxKeyBytes+1 {
		t.Fatalf("fixture length %d", len(tooLong))
	}
	tests := []struct {
		name       string
		giveKey    string
		wantReason string
	}{
		{"Empty", "", "Empty"},
		{"TooLong", tooLong, "Too long"},
		{"TooLongBeforeUTF8", tooLong[:1000] + "\xff" + tooLong[1001:], "Too long"},
		{"InvalidUTF8", "blindsecret/\xff", "Invalid UTF-8"},
		{"InvalidUTF8BeforeControl", "blindsecret\x00/\xfe", "Invalid UTF-8"},
		{"ControlNUL", "blindsecret\x00a", "Control character"},
		{"ControlNewline", "blindsecret\nb", "Control character"},
		{"ControlUnitSeparator", "blindsecret\x1fc", "Control character"},
		{"ControlDEL", "blindsecret\x7fd", "Control character"},
		{"ControlC1", "blindsecret\u0085e", "Control character"},
		{"ControlC1Last", "blindsecret\u009ff", "Control character"},
		{"ControlBeforeBackslash", "blindsecret\t\\", "Control character"},
		{"Backslash", "blindsecret\\g", "Backslash"},
		{"BackslashBeforeLeadingSlash", "/blindsecret\\h", "Backslash"},
		{"LeadingSlash", "/blindsecret", "Leading slash"},
		{"LeadingSlashBeforeTrailing", "/blindsecret/", "Leading slash"},
		{"TrailingSlash", "blindsecret/", "Trailing slash"},
		{"TrailingSlashBeforeEmptySegment", "blindsecret//x/", "Trailing slash"},
		{"EmptySegment", "blindsecret//x", "Empty segment"},
		{"EmptySegmentBeforeDot", "blindsecret//./x", "Empty segment"},
		{"DotSegment", "blindsecret/./x", "Dot segment"},
		{"DotDotSegment", "blindsecret/../x", "Dot segment"},
		{"DotFirst", "./blindsecret", "Dot segment"},
		{"DotDotLast", "blindsecret/..", "Dot segment"},
		{"DotBeforeSegmentTooLong", "./" + strings.Repeat("z", objectstore.MaxSegmentBytes+1), "Dot segment"},
		{"SegmentTooLong", "blindsecret/" + strings.Repeat("z", objectstore.MaxSegmentBytes+1), "Segment too long"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := objectstore.ValidateKey(tt.giveKey)
			if !fault.Is(err, objectstore.ErrInvalidKey) {
				t.Fatalf("ValidateKey(%q) = %v, want ErrInvalidKey", tt.giveKey, err)
			}
			want := blindText(objectstore.ErrInvalidKey, "argument", "key", "reason", tt.wantReason)
			if got := blindHead(err); got != want {
				t.Errorf("head = %q, want %q", got, want)
			}
			if tt.giveKey != "" && strings.Contains(err.Error(), tt.giveKey) {
				t.Errorf("error %q holds the refused key", err)
			}
			if strings.Contains(err.Error(), "blindsecret") {
				t.Errorf("error %q holds part of the refused key", err)
			}
		})
	}
}

// Anchors the format: "91401 Invalid object key" with argument then reason, one literal case.
func TestBlindValidateKeyLiteralText(t *testing.T) {
	t.Parallel()
	err := objectstore.ValidateKey("")
	if got := blindHead(err); !strings.HasPrefix(got, "91401 Invalid object key argument=key reason=") {
		t.Errorf("head = %q, want it to start with %q", got, "91401 Invalid object key argument=key reason=")
	}
}

// "ValidatePrefix ... "" (everything) or the rules of ValidateKey with "argument" "prefix", except that
// the last segment may be partial. It is not checked for "." or "..", so "a/." lists "a/.hidden", and
// "Empty" and "Trailing slash" do not apply, so "a/" is a prefix. Its length is still checked."
func TestBlindValidatePrefix(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		givePrefix string
		wantReason string // "" when accepted
	}{
		{"Empty", "", ""},
		{"TrailingSlash", "a/", ""},
		{"PartialDot", "a/.", ""},
		{"PartialDotDot", "a/..", ""},
		{"OnlyDot", ".", ""},
		{"PartialSegment", "invoices/20", ""},
		{"ExactlyMaxKey", blindSegments(objectstore.MaxKeyBytes), ""},
		{"TooLong", blindSegments(objectstore.MaxKeyBytes + 1), "Too long"},
		{"InvalidUTF8", "blindsecret\xff", "Invalid UTF-8"},
		{"Control", "blindsecret\x01", "Control character"},
		{"Backslash", "blindsecret\\", "Backslash"},
		{"LeadingSlash", "/blindsecret", "Leading slash"},
		{"EmptySegment", "blindsecret//x", "Empty segment"},
		{"EmptySegmentBeforeEnd", "blindsecret//", "Empty segment"},
		{"DotSegmentNotLast", "blindsecret/./x", "Dot segment"},
		{"DotDotSegmentNotLast", "../blindsecret", "Dot segment"},
		{"LastSegmentTooLong", "blindsecret/" + strings.Repeat("z", objectstore.MaxSegmentBytes+1), "Segment too long"},
		{"InnerSegmentTooLong", strings.Repeat("z", objectstore.MaxSegmentBytes+1) + "/blindsecret", "Segment too long"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := objectstore.ValidatePrefix(tt.givePrefix)
			if tt.wantReason == "" {
				if err != nil {
					t.Errorf("ValidatePrefix(%q) = %v, want nil", tt.givePrefix, err)
				}
				return
			}
			if !fault.Is(err, objectstore.ErrInvalidKey) {
				t.Fatalf("ValidatePrefix(%q) = %v, want ErrInvalidKey", tt.givePrefix, err)
			}
			want := blindText(objectstore.ErrInvalidKey, "argument", "prefix", "reason", tt.wantReason)
			if got := blindHead(err); got != want {
				t.Errorf("head = %q, want %q", got, want)
			}
			if strings.Contains(err.Error(), "blindsecret") {
				t.Errorf("error %q holds the refused prefix", err)
			}
		})
	}
}

// "ValidateContentType reports whether contentType can be stored: "" ... or at most
// MaxContentTypeBytes of printable ASCII (0x20 to 0x7E), not starting or ending with a space, that
// mime.ParseMediaType reads as "type/subtype", one slash with both sides not empty. A refusal is
// ErrInvalidContentType with the pair "reason" ..., never the value."
func TestBlindValidateContentType(t *testing.T) {
	t.Parallel()
	exact := "application/" + strings.Repeat("x", objectstore.MaxContentTypeBytes-len("application/"))
	tests := []struct {
		name       string
		give       string
		wantErr    bool
		wantReason string // "" when the doc names no reason
	}{
		{"Empty", "", false, ""},
		{"Plain", "application/pdf", false, ""},
		{"WithParameter", "text/plain; charset=utf-8", false, ""},
		{"ExactlyMax", exact, false, ""},
		{"TooLong", exact + "x", true, "Too long"},
		{"Newline", "text/blindsecret\n", true, "Not printable ASCII"},
		{"Tab", "text/blindsecret\tx", true, "Not printable ASCII"},
		{"DEL", "text/blindsecret\x7f", true, "Not printable ASCII"},
		{"NonASCII", "text/blindsecretñ", true, "Not printable ASCII"},
		{"NoSlash", "blindsecret", true, "Not a media type"},
		{"EmptySubtype", "blindsecret/", true, "Not a media type"},
		{"EmptyType", "/blindsecret", true, "Not a media type"},
		{"TwoSlashes", "text/blind/secret", true, "Not a media type"},
		{"LeadingSpace", " text/blindsecret", true, ""},
		{"TrailingSpace", "text/blindsecret ", true, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			err := objectstore.ValidateContentType(tt.give)
			if !tt.wantErr {
				if err != nil {
					t.Errorf("ValidateContentType(%q) = %v, want nil", tt.give, err)
				}
				return
			}
			if !fault.Is(err, objectstore.ErrInvalidContentType) {
				t.Fatalf("ValidateContentType(%q) = %v, want ErrInvalidContentType", tt.give, err)
			}
			if tt.wantReason != "" {
				want := blindText(objectstore.ErrInvalidContentType, "reason", tt.wantReason)
				if got := blindHead(err); got != want {
					t.Errorf("head = %q, want %q", got, want)
				}
			}
			if strings.Contains(err.Error(), "blindsecret") || strings.Contains(err.Error(), "blind/secret") || strings.Contains(err.Error(), tt.give) {
				t.Errorf("error %q holds the refused value", err)
			}
		})
	}
}

// "Put returns the Key, the Size (the bytes read), the ContentType and the ETag; Modified is zero.
// Get and Stat fill every field." "Modified is UTC". "A Put without a content type stores
// DefaultContentType".
func TestBlindInfoFields(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx := context.Background()
	before := time.Now()
	put, err := s.Put(ctx, "docs/a", blindOnlyReader{strings.NewReader("hello world")}, objectstore.PutOptions{})
	if err != nil {
		t.Fatalf("Put error = %v", err)
	}
	if put.Key != "docs/a" || put.Size != 11 || put.ContentType != objectstore.DefaultContentType {
		t.Errorf("Put Info = %+v", put)
	}
	if put.ETag == "" || strings.ContainsAny(put.ETag, `"`) {
		t.Errorf("Put ETag = %q, want not empty, no quotes", put.ETag)
	}
	if !put.Modified.IsZero() {
		t.Errorf("Put Modified = %v, want zero", put.Modified)
	}

	stat, err := s.Stat(ctx, "docs/a")
	if err != nil {
		t.Fatalf("Stat error = %v", err)
	}
	rc, got, err := s.Get(ctx, "docs/a")
	if err != nil {
		t.Fatalf("Get error = %v", err)
	}
	defer rc.Close()
	for name, info := range map[string]objectstore.Info{"Stat": stat, "Get": got} {
		if info.Key != "docs/a" || info.Size != 11 || info.ContentType != objectstore.DefaultContentType || info.ETag != put.ETag {
			t.Errorf("%s Info = %+v, want the Put's fields", name, info)
		}
		if info.Modified.IsZero() || info.Modified.Location() != time.UTC {
			t.Errorf("%s Modified = %v, want set, in UTC", name, info.Modified)
		}
		if d := info.Modified.Sub(before); d < -time.Second || d > time.Minute {
			t.Errorf("%s Modified = %v, not near the Put at %v", name, info.Modified, before)
		}
	}
}

// "The ETag of an object is 16 random bytes in lowercase hex made at each Put." and "changes when
// the content changes".
func TestBlindETagFreshEachPut(t *testing.T) {
	t.Parallel()
	s := memory.New()
	hex32 := regexp.MustCompile(`^[0-9a-f]{32}$`)
	seen := map[string]bool{}
	for range 5 {
		info := blindPut(t, s, "same", "same bytes", "")
		if !hex32.MatchString(info.ETag) {
			t.Errorf("ETag = %q, want 32 lowercase hex characters", info.ETag)
		}
		if seen[info.ETag] {
			t.Errorf("ETag %q repeated across Puts", info.ETag)
		}
		seen[info.ETag] = true
		stat, err := s.Stat(context.Background(), "same")
		if err != nil {
			t.Fatalf("Stat error = %v", err)
		}
		if stat.ETag != info.ETag {
			t.Errorf("Stat ETag = %q, want the last Put's %q", stat.ETag, info.ETag)
		}
	}
}

// "It is stored and returned as given, parameters included" and "Nothing is sniffed from the bytes".
func TestBlindContentTypeStoredAsGiven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		giveContentType string
		giveBody        string
		wantContentType string
	}{
		{"Parameters", "text/plain; charset=utf-8", "hi", "text/plain; charset=utf-8"},
		{"CaseKept", "Text/HTML;Charset=UTF-8", "hi", "Text/HTML;Charset=UTF-8"},
		{"HTMLNotSniffed", "", "<!DOCTYPE html><html><body>x</body></html>", objectstore.DefaultContentType},
		{"PDFNotSniffed", "", "%PDF-1.7", objectstore.DefaultContentType},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := memory.New()
			put := blindPut(t, s, "k", tt.giveBody, tt.giveContentType)
			stat, err := s.Stat(context.Background(), "k")
			if err != nil {
				t.Fatalf("Stat error = %v", err)
			}
			if put.ContentType != tt.wantContentType || stat.ContentType != tt.wantContentType {
				t.Errorf("ContentType Put %q, Stat %q, want %q", put.ContentType, stat.ContentType, tt.wantContentType)
			}
		})
	}
}

// "Put stores body under key, reading it to the end" and "Size (the bytes read)": a reader that
// returns its last bytes together with io.EOF, and an empty body.
func TestBlindPutReadsToTheEnd(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveBody io.Reader
		wantData string
	}{
		{"DataWithEOF", &blindEOFWithData{data: []byte("tail bytes")}, "tail bytes"},
		{"Empty", blindOnlyReader{strings.NewReader("")}, ""},
		{"Large", blindOnlyReader{bytes.NewReader(bytes.Repeat([]byte("0123456789"), 100_000))}, strings.Repeat("0123456789", 100_000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := memory.New()
			info, err := s.Put(context.Background(), "k", tt.giveBody, objectstore.PutOptions{})
			if err != nil {
				t.Fatalf("Put error = %v", err)
			}
			if info.Size != int64(len(tt.wantData)) {
				t.Errorf("Size = %d, want %d", info.Size, len(tt.wantData))
			}
			if got := blindRead(t, s, "k"); got != tt.wantData {
				t.Errorf("stored %d bytes, want %d", len(got), len(tt.wantData))
			}
		})
	}
}

// "ErrNotFound comes from Get itself, never from the first Read; on error the reader is nil and the
// Info is the zero Info." "Stat ... A missing key is ErrNotFound." Pairs: exactly "key".
func TestBlindNotFound(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx := context.Background()
	blindPut(t, s, "present/other", "x", "")

	rc, info, err := s.Get(ctx, "missing/a.pdf")
	if !fault.Is(err, objectstore.ErrNotFound) {
		t.Fatalf("Get error = %v, want ErrNotFound", err)
	}
	if rc != nil {
		t.Errorf("Get reader = %v, want nil", rc)
	}
	if info != (objectstore.Info{}) {
		t.Errorf("Get Info = %+v, want zero", info)
	}
	if got, want := blindHead(err), "91403 Object not found key=missing/a.pdf"; got != want {
		t.Errorf("Get head = %q, want %q", got, want)
	}

	_, err = s.Stat(ctx, "missing/a.pdf")
	if !fault.Is(err, objectstore.ErrNotFound) {
		t.Fatalf("Stat error = %v, want ErrNotFound", err)
	}
	if got, want := blindHead(err), blindText(objectstore.ErrNotFound, "key", "missing/a.pdf"); got != want {
		t.Errorf("Stat head = %q, want %q", got, want)
	}
}

// "Delete of a key that holds nothing is not an error" and the object is gone after a Delete.
func TestBlindDeleteIdempotent(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx := context.Background()
	if err := s.Delete(ctx, "never/stored"); err != nil {
		t.Errorf("Delete of a key never stored = %v, want nil", err)
	}
	blindPut(t, s, "k", "x", "")
	for i := range 2 {
		if err := s.Delete(ctx, "k"); err != nil {
			t.Errorf("Delete #%d = %v, want nil", i+1, err)
		}
	}
	if _, err := s.Stat(ctx, "k"); !fault.Is(err, objectstore.ErrNotFound) {
		t.Errorf("Stat after Delete = %v, want ErrNotFound", err)
	}
	if keys := blindKeys(t, s, ""); len(keys) != 0 {
		t.Errorf("List after Delete = %q, want none", keys)
	}
}

// "Keys are compared as bytes: "A" and "a" are two keys, and so are "é" in NFC and in NFD."
func TestBlindKeysComparedAsBytes(t *testing.T) {
	t.Parallel()
	s := memory.New()
	keys := map[string]string{"A": "upper", "a": "lower", "é": "nfc", "é": "nfd"}
	for k, v := range keys {
		blindPut(t, s, k, v, "")
	}
	for k, v := range keys {
		if got := blindRead(t, s, k); got != v {
			t.Errorf("Get(%q) = %q, want %q", k, got, v)
		}
	}
	if got := blindKeys(t, s, ""); len(got) != 4 {
		t.Errorf("List = %q, want four keys", got)
	}
}

// "It refuses a key that is a parent or a child of another with objectstore.ErrKeyConflict"; the pair
// is "key".
func TestBlindKeyConflict(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		giveFirst string
		giveThen  string
	}{
		{"ChildOfObject", "a", "a/b"},
		{"DeepChildOfObject", "a", "a/b/c"},
		{"ParentOfObject", "x/y", "x"},
		{"GrandparentOfObject", "p/q/r", "p"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := memory.New()
			blindPut(t, s, tt.giveFirst, "first", "")
			_, err := s.Put(context.Background(), tt.giveThen, strings.NewReader("then"), objectstore.PutOptions{})
			if !fault.Is(err, objectstore.ErrKeyConflict) {
				t.Fatalf("Put(%q) = %v, want ErrKeyConflict", tt.giveThen, err)
			}
			if got, want := blindHead(err), blindText(objectstore.ErrKeyConflict, "key", tt.giveThen); got != want {
				t.Errorf("head = %q, want %q", got, want)
			}
			if got := blindRead(t, s, tt.giveFirst); got != "first" {
				t.Errorf("first object = %q, want it kept", got)
			}
			if _, err := s.Stat(context.Background(), tt.giveThen); !fault.Is(err, objectstore.ErrNotFound) {
				t.Errorf("Stat(%q) = %v, want ErrNotFound", tt.giveThen, err)
			}
		})
	}
}

// Only a parent or a child conflicts: a sibling sharing bytes ("a" and "ab", "a/b" and "a/bc") does
// not, and once the parent is deleted the child can be stored.
func TestBlindKeyConflictOnlyForParents(t *testing.T) {
	t.Parallel()
	s := memory.New()
	for _, k := range []string{"a", "ab", "a-b", "x/b", "x/bc", "x.b"} {
		blindPut(t, s, k, k, "")
	}
	if err := s.Delete(context.Background(), "a"); err != nil {
		t.Fatalf("Delete error = %v", err)
	}
	blindPut(t, s, "a/b", "child", "")
}

// "a call validates its arguments first, the key (ValidateKey) or prefix (ValidatePrefix) and then the
// content type (ValidateContentType), and only then checks the context. So an invalid key with a
// canceled context is ErrInvalidKey".
func TestBlindValidationBeforeContext(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Hour))
	defer cancel2()
	const badKey = "blindsecret//bad"
	const badType = "blindsecret"
	tests := []struct {
		name     string
		giveCall func(context.Context, objectstore.Store) error
		wantCode fault.Code
		wantHead string
	}{
		{"PutKey", func(ctx context.Context, s objectstore.Store) error {
			_, err := s.Put(ctx, badKey, strings.NewReader("x"), objectstore.PutOptions{})
			return err
		}, objectstore.ErrInvalidKey, blindText(objectstore.ErrInvalidKey, "argument", "key", "reason", "Empty segment")},
		{"PutKeyBeforeContentType", func(ctx context.Context, s objectstore.Store) error {
			_, err := s.Put(ctx, badKey, strings.NewReader("x"), objectstore.PutOptions{ContentType: badType})
			return err
		}, objectstore.ErrInvalidKey, blindText(objectstore.ErrInvalidKey, "argument", "key", "reason", "Empty segment")},
		{"PutContentType", func(ctx context.Context, s objectstore.Store) error {
			_, err := s.Put(ctx, "good", strings.NewReader("x"), objectstore.PutOptions{ContentType: badType})
			return err
		}, objectstore.ErrInvalidContentType, blindText(objectstore.ErrInvalidContentType, "reason", "Not a media type")},
		{"Get", func(ctx context.Context, s objectstore.Store) error {
			_, _, err := s.Get(ctx, badKey)
			return err
		}, objectstore.ErrInvalidKey, blindText(objectstore.ErrInvalidKey, "argument", "key", "reason", "Empty segment")},
		{"Stat", func(ctx context.Context, s objectstore.Store) error {
			_, err := s.Stat(ctx, badKey)
			return err
		}, objectstore.ErrInvalidKey, blindText(objectstore.ErrInvalidKey, "argument", "key", "reason", "Empty segment")},
		{"Delete", func(ctx context.Context, s objectstore.Store) error {
			return s.Delete(ctx, badKey)
		}, objectstore.ErrInvalidKey, blindText(objectstore.ErrInvalidKey, "argument", "key", "reason", "Empty segment")},
		{"List", func(ctx context.Context, s objectstore.Store) error {
			for _, err := range s.List(ctx, badKey) {
				return err
			}
			return nil
		}, objectstore.ErrInvalidKey, blindText(objectstore.ErrInvalidKey, "argument", "prefix", "reason", "Empty segment")},
	}
	for _, tt := range tests {
		for ctxName, giveCtx := range map[string]context.Context{"Canceled": canceled, "Expired": expired} {
			t.Run(tt.name+"/"+ctxName, func(t *testing.T) {
				t.Parallel()
				s := memory.New()
				err := tt.giveCall(giveCtx, s)
				if !fault.Is(err, tt.wantCode) {
					t.Fatalf("error = %v, want %v", err, tt.wantCode)
				}
				if got := blindHead(err); got != tt.wantHead {
					t.Errorf("head = %q, want %q", got, tt.wantHead)
				}
				if strings.Contains(err.Error(), "blindsecret") {
					t.Errorf("error %q holds a refused value", err)
				}
				if keys := blindKeys(t, s, ""); len(keys) != 0 {
					t.Errorf("stored %q after a refusal", keys)
				}
			})
		}
	}
}

// "A context that ends during a call returns ErrCanceled (wrapping context.Canceled) or ErrTimeout
// (wrapping context.DeadlineExceeded)" with pairs "op" and "key" or "prefix" ("op" comes before
// "key"), and a valid key with a done context is a context fault: nothing stored or deleted.
func TestBlindContextAlreadyDone(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Hour))
	defer cancel2()
	contextTests := []struct {
		name     string
		giveCtx  context.Context
		wantCode fault.Code
		wantErr  error
	}{
		{"Canceled", canceled, objectstore.ErrCanceled, context.Canceled},
		{"Expired", expired, objectstore.ErrTimeout, context.DeadlineExceeded},
	}
	tests := []struct {
		name     string
		giveCall func(context.Context, objectstore.Store) error
		wantOp   string
		wantArg  string
		wantVal  string
	}{
		{"Put", func(ctx context.Context, s objectstore.Store) error {
			_, err := s.Put(ctx, "kept", strings.NewReader("new"), objectstore.PutOptions{})
			return err
		}, "Put", "key", "kept"},
		{"PutConflicting", func(ctx context.Context, s objectstore.Store) error {
			_, err := s.Put(ctx, "kept/child", strings.NewReader("new"), objectstore.PutOptions{})
			return err
		}, "Put", "key", "kept/child"},
		{"Get", func(ctx context.Context, s objectstore.Store) error {
			rc, _, err := s.Get(ctx, "kept")
			if rc != nil {
				rc.Close()
			}
			return err
		}, "Get", "key", "kept"},
		{"GetMissing", func(ctx context.Context, s objectstore.Store) error {
			_, _, err := s.Get(ctx, "missing")
			return err
		}, "Get", "key", "missing"},
		{"Stat", func(ctx context.Context, s objectstore.Store) error {
			_, err := s.Stat(ctx, "kept")
			return err
		}, "Stat", "key", "kept"},
		{"Delete", func(ctx context.Context, s objectstore.Store) error {
			return s.Delete(ctx, "kept")
		}, "Delete", "key", "kept"},
		{"List", func(ctx context.Context, s objectstore.Store) error {
			n := 0
			var first error
			for _, err := range s.List(ctx, "ke") {
				n++
				if n == 1 {
					first = err
				}
				if n > 1 {
					return errors.New("List yielded more than one value")
				}
			}
			return first
		}, "List", "prefix", "ke"},
	}
	for _, ct := range contextTests {
		for _, tt := range tests {
			t.Run(ct.name+"/"+tt.name, func(t *testing.T) {
				t.Parallel()
				s := memory.New()
				blindPut(t, s, "kept", "old", "")
				err := tt.giveCall(ct.giveCtx, s)
				if !fault.Is(err, ct.wantCode) {
					t.Fatalf("error = %v, want %v", err, ct.wantCode)
				}
				if !errors.Is(err, ct.wantErr) {
					t.Errorf("error = %v, does not wrap %v", err, ct.wantErr)
				}
				want := blindText(ct.wantCode, "op", tt.wantOp, tt.wantArg, tt.wantVal)
				if got := blindHead(err); got != want {
					t.Errorf("head = %q, want %q", got, want)
				}
				if got := blindRead(t, s, "kept"); got != "old" {
					t.Errorf("object = %q, want the old one kept", got)
				}
				if keys := blindKeys(t, s, ""); len(keys) != 1 {
					t.Errorf("List = %q, want only the old key", keys)
				}
			})
		}
	}
}

// "When the body of a Put fails, Put returns ErrBodyRead wrapping the reader's error and stores
// nothing", "so errors.As finds an *http.MaxBytesError", "on failure the key holds what it held";
// ErrBodyRead carries the pair "key"; object bytes never appear in an error.
func TestBlindBodyRead(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveOld  bool
		giveBody func() io.Reader
		wantErr  func(*testing.T, error)
	}{
		{"FaultFromBody", false, func() io.Reader {
			return &blindFailingBody{data: []byte("blindbytes-1"), err: fault.New(blindErrBody)}
		}, func(t *testing.T, err error) {
			if !fault.Is(err, blindErrBody) {
				t.Errorf("error = %v, does not wrap the body's fault", err)
			}
		}},
		{"PlainErrorKeepsOld", true, func() io.Reader {
			return &blindFailingBody{data: []byte("blindbytes-2"), err: io.ErrUnexpectedEOF}
		}, func(t *testing.T, err error) {
			if !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("error = %v, does not wrap io.ErrUnexpectedEOF", err)
			}
		}},
		{"MaxBytes", true, func() io.Reader {
			return http.MaxBytesReader(httptest.NewRecorder(), io.NopCloser(strings.NewReader("blindbytes-3 and more")), 4)
		}, func(t *testing.T, err error) {
			var mbe *http.MaxBytesError
			if !errors.As(err, &mbe) {
				t.Errorf("errors.As(%v, *http.MaxBytesError) = false", err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := memory.New()
			if tt.giveOld {
				blindPut(t, s, "obj", "old", "text/old")
			}
			_, err := s.Put(context.Background(), "obj", tt.giveBody(), objectstore.PutOptions{ContentType: "text/new"})
			if !fault.Is(err, objectstore.ErrBodyRead) {
				t.Fatalf("Put error = %v, want ErrBodyRead", err)
			}
			if got, want := blindHead(err), blindText(objectstore.ErrBodyRead, "key", "obj"); got != want {
				t.Errorf("head = %q, want %q", got, want)
			}
			if strings.Contains(err.Error(), "blindbytes") {
				t.Errorf("error %q holds object bytes", err)
			}
			tt.wantErr(t, err)
			info, err := s.Stat(context.Background(), "obj")
			if !tt.giveOld {
				if !fault.Is(err, objectstore.ErrNotFound) {
					t.Errorf("Stat after failed Put = %+v, %v, want ErrNotFound", info, err)
				}
				return
			}
			if err != nil || info.ContentType != "text/old" || blindRead(t, s, "obj") != "old" {
				t.Errorf("old object not kept: %+v, %v", info, err)
			}
		})
	}
}

// "The context is checked before each Read of body, and once it has ended the result is ErrCanceled
// or ErrTimeout even if body itself failed too" and "The order is the context, then the body's error".
func TestBlindPutContextDuringBody(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveFail bool
	}{
		{"BodyReturnsData", false},
		{"BodyFailsToo", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := memory.New()
			blindPut(t, s, "obj", "old", "")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			body := &blindCancelingBody{cancel: cancel, fail: tt.giveFail}
			_, err := s.Put(ctx, "obj", body, objectstore.PutOptions{})
			if !fault.Is(err, objectstore.ErrCanceled) {
				t.Fatalf("Put error = %v, want ErrCanceled", err)
			}
			if fault.Is(err, objectstore.ErrBodyRead) {
				t.Errorf("Put error = %v, also ErrBodyRead", err)
			}
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Put error = %v, does not wrap context.Canceled", err)
			}
			if got, want := blindHead(err), blindText(objectstore.ErrCanceled, "op", "Put", "key", "obj"); got != want {
				t.Errorf("head = %q, want %q", got, want)
			}
			if body.reads != 1 {
				t.Errorf("body read %d times after the context ended, want 1 Read in all", body.reads)
			}
			if got := blindRead(t, s, "obj"); got != "old" {
				t.Errorf("object = %q, want the old one", got)
			}
		})
	}
}

// "a body bound to the context fails when it ends": a body that never ends under a deadline is
// ErrTimeout wrapping context.DeadlineExceeded, not ErrBodyRead.
func TestBlindPutDeadlineDuringBody(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := s.Put(ctx, "slow", blindBlockingBody{ctx}, objectstore.PutOptions{})
		done <- err
	}()
	var err error
	select {
	case err = <-done:
	case <-time.After(blindWait):
		t.Fatal("Put did not return after its deadline")
	}
	if !fault.Is(err, objectstore.ErrTimeout) || fault.Is(err, objectstore.ErrBodyRead) {
		t.Fatalf("Put error = %v, want ErrTimeout only", err)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Put error = %v, does not wrap context.DeadlineExceeded", err)
	}
	if got, want := blindHead(err), blindText(objectstore.ErrTimeout, "op", "Put", "key", "slow"); got != want {
		t.Errorf("head = %q, want %q", got, want)
	}
	if _, err := s.Stat(context.Background(), "slow"); !fault.Is(err, objectstore.ErrNotFound) {
		t.Errorf("Stat = %v, want ErrNotFound", err)
	}
}

// "A Read returns io.EOF unchanged at the end" and "The caller closes the reader; a second Close
// returns nil."
func TestBlindGetReaderEnd(t *testing.T) {
	t.Parallel()
	s := memory.New()
	blindPut(t, s, "k", "abc", "")
	rc, _, err := s.Get(context.Background(), "k")
	if err != nil {
		t.Fatalf("Get error = %v", err)
	}
	buf := make([]byte, 16)
	var got []byte
	for range 10 {
		n, err := rc.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			if err != io.EOF {
				t.Errorf("Read at the end = %v, want io.EOF unchanged", err)
			}
			break
		}
	}
	if string(got) != "abc" {
		t.Errorf("read %q, want %q", got, "abc")
	}
	if n, err := rc.Read(buf); n != 0 || err != io.EOF {
		t.Errorf("Read after the end = %d, %v, want 0, io.EOF", n, err)
	}
	if err := rc.Close(); err != nil {
		t.Errorf("first Close = %v", err)
	}
	if err := rc.Close(); err != nil {
		t.Errorf("second Close = %v, want nil", err)
	}
}

// "the reader Get returns stays bound to the context": "a Read after it ends is ErrCanceled or
// ErrTimeout (pair "op" Read)".
func TestBlindGetReaderBoundToContext(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		giveCtx  func() (context.Context, context.CancelFunc, func())
		wantCode fault.Code
		wantErr  error
	}{
		{"Canceled", func() (context.Context, context.CancelFunc, func()) {
			ctx, cancel := context.WithCancel(context.Background())
			return ctx, cancel, cancel
		}, objectstore.ErrCanceled, context.Canceled},
		{"Timeout", func() (context.Context, context.CancelFunc, func()) {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			return ctx, cancel, func() { <-ctx.Done() }
		}, objectstore.ErrTimeout, context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := memory.New()
			blindPut(t, s, "k", strings.Repeat("x", 4096), "")
			ctx, cancel, end := tt.giveCtx()
			defer cancel()
			rc, _, err := s.Get(ctx, "k")
			if err != nil {
				t.Fatalf("Get error = %v", err)
			}
			defer rc.Close()
			first := make([]byte, 10)
			if _, err := rc.Read(first); err != nil {
				t.Fatalf("first Read = %v", err)
			}
			end()
			n, err := rc.Read(make([]byte, 10))
			if !fault.Is(err, tt.wantCode) {
				t.Fatalf("Read after the context = %d, %v, want %v", n, err, tt.wantCode)
			}
			if !errors.Is(err, tt.wantErr) {
				t.Errorf("Read error = %v, does not wrap %v", err, tt.wantErr)
			}
			if got, want := blindHead(err), blindText(tt.wantCode, "op", "Read", "key", "k"); got != want {
				t.Errorf("head = %q, want %q", got, want)
			}
		})
	}
}

// "A reader that Get returned keeps the version it opened, whatever a later Put or Delete does".
func TestBlindGetReaderKeepsVersion(t *testing.T) {
	t.Parallel()
	s := memory.New()
	ctx := context.Background()
	blindPut(t, s, "k", "version-one", "")
	afterPut, _, err := s.Get(ctx, "k")
	if err != nil {
		t.Fatalf("Get error = %v", err)
	}
	defer afterPut.Close()
	afterDelete, _, err := s.Get(ctx, "k")
	if err != nil {
		t.Fatalf("Get error = %v", err)
	}
	defer afterDelete.Close()
	head := make([]byte, 3)
	if _, err := io.ReadFull(afterPut, head); err != nil {
		t.Fatalf("Read error = %v", err)
	}

	blindPut(t, s, "k", "version-two, longer", "")
	rest, err := io.ReadAll(afterPut)
	if err != nil {
		t.Fatalf("ReadAll error = %v", err)
	}
	if got := string(head) + string(rest); got != "version-one" {
		t.Errorf("reader opened before a Put read %q, want %q", got, "version-one")
	}

	if err := s.Delete(ctx, "k"); err != nil {
		t.Fatalf("Delete error = %v", err)
	}
	all, err := io.ReadAll(afterDelete)
	if err != nil {
		t.Fatalf("ReadAll after Delete = %v", err)
	}
	if string(all) != "version-one" {
		t.Errorf("reader opened before a Delete read %q, want %q", all, "version-one")
	}
}

// "List yields every object whose key starts with prefix ("" is every object), in byte order of the
// keys, at any depth; the prefix matches by bytes, so "a/b" matches "a/bc". Each Info has Key, Size
// and Modified; ContentType and ETag are empty."
func TestBlindListOrderAndPrefix(t *testing.T) {
	t.Parallel()
	s := memory.New()
	all := []string{
		"a/b", "a/bc", "a/b-x/y", "a/b.z", "a/c/d/e", "a-b", "a.b", "B", "Z/0", "z", "é/x", "日本",
		"x/.hidden", "x/..y", "x/y",
	}
	for i, k := range all {
		blindPut(t, s, k, strings.Repeat("v", i), "text/plain")
	}
	want := map[string][]string{
		"":     {"B", "Z/0", "a-b", "a.b", "a/b", "a/b-x/y", "a/b.z", "a/bc", "a/c/d/e", "x/..y", "x/.hidden", "x/y", "z", "é/x", "日本"},
		"a/b":  {"a/b", "a/b-x/y", "a/b.z", "a/bc"},
		"a/":   {"a/b", "a/b-x/y", "a/b.z", "a/bc", "a/c/d/e"},
		"a":    {"a-b", "a.b", "a/b", "a/b-x/y", "a/b.z", "a/bc", "a/c/d/e"},
		"x/.":  {"x/..y", "x/.hidden"},
		"x/..": {"x/..y"},
		"é":    {"é/x"},
		"q":    nil,
	}
	for prefix, wantKeys := range want {
		got := blindKeys(t, s, prefix)
		if strings.Join(got, "|") != strings.Join(wantKeys, "|") {
			t.Errorf("List(%q) = %q, want %q", prefix, got, wantKeys)
		}
	}
	size := map[string]int64{}
	for i, k := range all {
		size[k] = int64(i)
	}
	for info, err := range s.List(context.Background(), "") {
		if err != nil {
			t.Fatalf("List error = %v", err)
		}
		if info.Size != size[info.Key] {
			t.Errorf("List %q Size = %d, want %d", info.Key, info.Size, size[info.Key])
		}
		if info.ContentType != "" || info.ETag != "" {
			t.Errorf("List %q ContentType %q ETag %q, want both empty", info.Key, info.ContentType, info.ETag)
		}
		if info.Modified.IsZero() || info.Modified.Location() != time.UTC {
			t.Errorf("List %q Modified = %v, want set, in UTC", info.Key, info.Modified)
		}
	}
}

// "An invalid prefix or a context already done yields one error, and after any error List yields
// nothing more."
func TestBlindListErrorThenStops(t *testing.T) {
	t.Parallel()
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	tests := []struct {
		name       string
		giveCtx    context.Context
		givePrefix string
		wantCode   fault.Code
	}{
		{"InvalidPrefix", context.Background(), "/blindsecret", objectstore.ErrInvalidKey},
		{"Canceled", canceled, "k", objectstore.ErrCanceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := memory.New()
			for _, k := range []string{"k1", "k2", "k3"} {
				blindPut(t, s, k, "x", "")
			}
			var yields int
			var first error
			for _, err := range s.List(tt.giveCtx, tt.givePrefix) {
				yields++
				if yields == 1 {
					first = err
				}
			}
			if yields != 1 {
				t.Errorf("List yielded %d values, want one error", yields)
			}
			if !fault.Is(first, tt.wantCode) {
				t.Errorf("List error = %v, want %v", first, tt.wantCode)
			}
		})
	}
}

// "Breaking out of the loop stops the listing" and memory: "A List holds no lock while the caller's
// loop body runs, so the body may call Put or Delete." "every key that stays is yielded once".
func TestBlindListBodyMayWrite(t *testing.T) {
	t.Parallel()
	s := memory.New()
	for _, k := range []string{"d/1", "d/2", "d/3", "d/4", "d/5"} {
		blindPut(t, s, k, "x", "")
	}
	done := make(chan []string, 1)
	go func() {
		var seen []string
		ctx := context.Background()
		for info, err := range s.List(ctx, "d/") {
			if err != nil {
				done <- append(seen, "error: "+err.Error())
				return
			}
			seen = append(seen, info.Key)
			switch info.Key {
			case "d/1":
				if err := s.Delete(ctx, "d/4"); err != nil {
					seen = append(seen, "delete: "+err.Error())
				}
				if _, err := s.Put(ctx, "e/new", strings.NewReader("y"), objectstore.PutOptions{}); err != nil {
					seen = append(seen, "put: "+err.Error())
				}
			case "d/2":
				if _, err := s.Put(ctx, "d/3", strings.NewReader("replaced"), objectstore.PutOptions{}); err != nil {
					seen = append(seen, "replace: "+err.Error())
				}
			}
		}
		done <- seen
	}()
	var seen []string
	select {
	case seen = <-done:
	case <-time.After(blindWait):
		t.Fatal("a Put or Delete inside the List loop did not return")
	}
	// d/4, deleted during the loop, may or may not be yielded; every key that stays is yielded once.
	var stayed []string
	for _, k := range seen {
		if k != "d/4" {
			stayed = append(stayed, k)
		}
	}
	if got, want := strings.Join(stayed, "|"), "d/1|d/2|d/3|d/5"; got != want {
		t.Errorf("List yielded %q, want %q (d/4 aside)", seen, want)
	}

	// Breaking out, then writing right away, does not block.
	broke := make(chan error, 1)
	go func() {
		for range s.List(context.Background(), "") {
			break
		}
		_, err := s.Put(context.Background(), "after/break", strings.NewReader("z"), objectstore.PutOptions{})
		broke <- err
	}()
	select {
	case err := <-broke:
		if err != nil {
			t.Errorf("Put after break = %v", err)
		}
	case <-time.After(blindWait):
		t.Fatal("a Put after breaking out of List did not return")
	}
}

// memory: "The whole body is read before the lock is taken, so a slow body never stops readers", and
// readers see the old object until the Put ends.
func TestBlindSlowPutDoesNotStopReaders(t *testing.T) {
	t.Parallel()
	s := memory.New()
	blindPut(t, s, "k", "old", "")
	body := &blindGatedBody{started: make(chan struct{}), gate: make(chan struct{}), data: []byte("new")}
	putDone := make(chan error, 1)
	go func() {
		_, err := s.Put(context.Background(), "k", body, objectstore.PutOptions{})
		putDone <- err
	}()
	select {
	case <-body.started:
	case <-time.After(blindWait):
		t.Fatal("Put never read its body")
	}

	readers := make(chan string, 1)
	go func() {
		var got string
		if rc, _, err := s.Get(context.Background(), "k"); err != nil {
			got = "get: " + err.Error()
		} else {
			b, err := io.ReadAll(rc)
			rc.Close()
			got = string(b)
			if err != nil {
				got += " read: " + err.Error()
			}
		}
		if _, err := s.Stat(context.Background(), "other"); !fault.Is(err, objectstore.ErrNotFound) {
			got += fmt.Sprintf(" stat: %v", err)
		}
		if err := s.Delete(context.Background(), "other"); err != nil {
			got += " delete: " + err.Error()
		}
		for _, err := range s.List(context.Background(), "") {
			if err != nil {
				got += " list: " + err.Error()
			}
		}
		readers <- got
	}()
	select {
	case got := <-readers:
		if got != "old" {
			t.Errorf("read during a slow Put = %q, want %q", got, "old")
		}
	case <-time.After(blindWait):
		close(body.gate)
		t.Fatal("readers blocked by a Put whose body is slow")
	}
	close(body.gate)
	select {
	case err := <-putDone:
		if err != nil {
			t.Fatalf("Put error = %v", err)
		}
	case <-time.After(blindWait):
		t.Fatal("Put did not finish")
	}
	if got := blindRead(t, s, "k"); got != "new" {
		t.Errorf("after the Put = %q, want %q", got, "new")
	}
}

// "Put replaces what a key held atomically: readers see the old object or the new one, never part of
// either" and "Every implementation is safe for concurrent use."
func TestBlindConcurrentReplace(t *testing.T) {
	t.Parallel()
	s := memory.New()
	versions := map[string]bool{}
	for _, c := range "ABCD" {
		versions[strings.Repeat(string(c), 64<<10)] = true
	}
	blindPut(t, s, "hot", strings.Repeat("A", 64<<10), "")
	var wg sync.WaitGroup
	errs := make(chan string, 64)
	for _, c := range "ABCD" {
		wg.Go(func() {
			for range 20 {
				_, err := s.Put(context.Background(), "hot", strings.NewReader(strings.Repeat(string(c), 64<<10)), objectstore.PutOptions{})
				if err != nil {
					errs <- "Put: " + err.Error()
					return
				}
			}
		})
	}
	for range 4 {
		wg.Go(func() {
			for range 20 {
				rc, info, err := s.Get(context.Background(), "hot")
				if err != nil {
					errs <- "Get: " + err.Error()
					return
				}
				b, err := io.ReadAll(rc)
				rc.Close()
				if err != nil {
					errs <- "Read: " + err.Error()
					return
				}
				if !versions[string(b)] || info.Size != int64(len(b)) {
					errs <- "read a torn or mismatched version"
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

package fault_test

// Blind tests: written only from the package's public header (go doc -all) and docs/ERRORS.md,
// without reading the implementation. Each test quotes the promise it checks.

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"go.g3deon.com/pkgs/fault"
)

// Module 399 is reserved for these tests; every code is defined once, here, because Define
// panics on a number defined twice in a process.
var (
	blindNotFound = fault.Define(39901, fault.NotFound, "Blind thing not found")
	blindOrder    = fault.Define(39902, fault.NotFound, "Order not found")
	blindInternal = fault.Define(39903, fault.Internal, "Blind cannot save")
	blindInvalid  = fault.Define(39904, fault.InvalidArgument, "Blind invalid input")
	blindAborted  = fault.Define(39905, fault.Aborted, "Blind aborted")
	blindDeadline = fault.Define(39906, fault.DeadlineExceeded, "Blind too slow")
	blindLast     = fault.Define(39999, fault.Unavailable, "Blind last error of the module")
)

var blindSentinel = errors.New("blind plain cause")

// blindKinds is the kind table of docs/ERRORS.md.
var blindKinds = []struct {
	name         string
	give         fault.Code
	wantNumber   int
	wantMessage  string
	wantExpected bool
}{
	{"NotFound", fault.NotFound, 1, "Not found", true},
	{"InvalidArgument", fault.InvalidArgument, 2, "Invalid argument", true},
	{"AlreadyExists", fault.AlreadyExists, 3, "Already exists", true},
	{"Unauthenticated", fault.Unauthenticated, 4, "Unauthenticated", true},
	{"PermissionDenied", fault.PermissionDenied, 5, "Permission denied", true},
	{"FailedPrecondition", fault.FailedPrecondition, 6, "Failed precondition", true},
	{"ResourceExhausted", fault.ResourceExhausted, 7, "Resource exhausted", true},
	{"Canceled", fault.Canceled, 8, "Canceled", true},
	{"DeadlineExceeded", fault.DeadlineExceeded, 9, "Deadline exceeded", false},
	{"Unavailable", fault.Unavailable, 10, "Unavailable", false},
	{"Unimplemented", fault.Unimplemented, 11, "Unimplemented", false},
	{"Internal", fault.Internal, 12, "Internal server error", false},
	{"Aborted", fault.Aborted, 13, "Aborted", true},
}

// "Number is the code's MMMEE number, a kind's own number (kinds own 1-89)"; "Kind is the common
// kind of the code; a kind is its own kind"; "kinds 1-8 and 13 are the caller's doing, the rest are
// the system's"; "String is "<number> <message>"". A wrong entry here would send the wrong status
// to every client, since the edge maps kinds to statuses.
func TestBlindKindsMatchTheCatalogue(t *testing.T) {
	t.Parallel()

	seen := map[fault.Code]string{}
	for _, tt := range blindKinds {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.give.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.give.Message(); got != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got, tt.wantMessage)
			}
			if got := tt.give.Expected(); got != tt.wantExpected {
				t.Errorf("Expected() = %v, want %v", got, tt.wantExpected)
			}
			if got := tt.give.Kind(); got != tt.give {
				t.Errorf("Kind() = %v, want the kind itself", got)
			}
			want := fmt.Sprintf("%d %s", tt.wantNumber, tt.wantMessage)
			if got := tt.give.String(); got != want {
				t.Errorf("String() = %q, want %q", got, want)
			}
		})
		if other, ok := seen[tt.give]; ok {
			t.Errorf("kinds %s and %s compare equal; codes must be distinct with ==", other, tt.name)
		}
		seen[tt.give] = tt.name
	}
}

// "Number is ... 0 for the zero Code"; "the zero Code has none" (no kind). A zero Code that
// reported a kind or a number would be mistaken for a real failure.
func TestBlindZeroCode(t *testing.T) {
	t.Parallel()

	var zero fault.Code
	if got := zero.Number(); got != 0 {
		t.Errorf("zero Code Number() = %d, want 0", got)
	}
	if got := zero.Kind(); got != (fault.Code{}) {
		t.Errorf("zero Code Kind() = %v, want the zero Code", got)
	}
	if zero.Expected() {
		t.Error("zero Code Expected() = true, want false: it has no kind, so the caller caused nothing")
	}
	for _, tt := range blindKinds {
		if tt.give == zero {
			t.Errorf("kind %s equals the zero Code", tt.name)
		}
	}
}

// "Define makes a code from an MMMEE number, one of the common kinds and a short message." A
// defined code must keep each of the three, and inherit Expected from its kind alone.
func TestBlindDefinedCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		give         fault.Code
		wantNumber   int
		wantKind     fault.Code
		wantMessage  string
		wantExpected bool
	}{
		{"not found", blindNotFound, 39901, fault.NotFound, "Blind thing not found", true},
		{"internal", blindInternal, 39903, fault.Internal, "Blind cannot save", false},
		{"invalid argument", blindInvalid, 39904, fault.InvalidArgument, "Blind invalid input", true},
		{"aborted is the caller's (kind 13)", blindAborted, 39905, fault.Aborted, "Blind aborted", true},
		{"deadline is the system's (kind 9)", blindDeadline, 39906, fault.DeadlineExceeded, "Blind too slow", false},
		{"highest error of a module", blindLast, 39999, fault.Unavailable, "Blind last error of the module", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.give.Number(); got != tt.wantNumber {
				t.Errorf("Number() = %d, want %d", got, tt.wantNumber)
			}
			if got := tt.give.Kind(); got != tt.wantKind {
				t.Errorf("Kind() = %v, want %v", got, tt.wantKind)
			}
			if got := tt.give.Message(); got != tt.wantMessage {
				t.Errorf("Message() = %q, want %q", got, tt.wantMessage)
			}
			if got := tt.give.Expected(); got != tt.wantExpected {
				t.Errorf("Expected() = %v, want %v", got, tt.wantExpected)
			}
			want := fmt.Sprintf("%d %s", tt.wantNumber, tt.wantMessage)
			if got := tt.give.String(); got != want {
				t.Errorf("String() = %q, want %q", got, want)
			}
			if tt.give == tt.wantKind {
				t.Error("a module code compares equal to its kind; callers match with ==")
			}
		})
	}
}

// "It panics on anything invalid or on a number already defined". Each row that a buggy Define
// might accept uses its own unused number, so one missing panic does not make another row
// panic for the wrong reason (a duplicate).
func TestBlindDefinePanics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		giveNumber int
		giveKind   fault.Code
	}{
		{"already defined", 39901, fault.NotFound},
		{"already defined with another kind", 39903, fault.InvalidArgument},
		{"zero", 0, fault.Internal},
		{"negative", -39950, fault.Internal},
		{"a kind's number", 12, fault.Internal},
		{"error part 00", 39900, fault.Internal},
		{"six digits", 399510, fault.Internal},
		{"zero Code as kind", 39952, fault.Code{}},
		{"module code as kind", 39953, blindNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("Define(%d, %v, ...) did not panic", tt.giveNumber, tt.giveKind)
				}
			}()
			fault.Define(tt.giveNumber, tt.giveKind, "Blind invalid definition")
		})
	}
}

// The header's example: "err.Error() is "10801 Order not found orderID=A1"", and "String is
// "<number> <message>", the head of a fault's text". A fault's text is what logs show; a change
// in its shape breaks every log search.
func TestBlindFaultText(t *testing.T) {
	t.Parallel()

	t.Run("example layout", func(t *testing.T) {
		got := fault.New(blindOrder, "orderID", "A1").Error()
		if want := "39902 Order not found orderID=A1"; got != want {
			t.Errorf("Error() = %q, want %q", got, want)
		}
	})
	t.Run("no context is the head alone", func(t *testing.T) {
		if got, want := fault.New(blindOrder).Error(), blindOrder.String(); got != want {
			t.Errorf("Error() = %q, want %q", got, want)
		}
	})
	t.Run("every pair is in the text", func(t *testing.T) {
		got := fault.New(blindOrder, "orderID", "A1", "userID", "U9").Error()
		if !strings.HasPrefix(got, blindOrder.String()) {
			t.Errorf("Error() = %q, want it to start with %q", got, blindOrder.String())
		}
		for _, want := range []string{"orderID=A1", "userID=U9"} {
			if !strings.Contains(got, want) {
				t.Errorf("Error() = %q, want it to contain %q", got, want)
			}
		}
	})
	t.Run("a kind used directly", func(t *testing.T) {
		got := fault.New(fault.NotFound, "id", "X7").Error()
		if !strings.HasPrefix(got, "1 Not found") || !strings.Contains(got, "id=X7") {
			t.Errorf("Error() = %q, want the kind's head and id=X7", got)
		}
	})
}

// "Metadata ... is never part of a fault's text"; "A Metadata among args is the fault's public
// metadata, not a pair." Metadata in the text would leak what the client reads into logs, or
// make the pairs after it shift.
func TestBlindMetadataStaysOutOfText(t *testing.T) {
	t.Parallel()

	md := fault.Metadata{"blindRetryAfterKey": "blindRetryValue"}
	tests := []struct {
		name string
		give error
	}{
		{"first", fault.New(blindOrder, md, "orderID", "A1")},
		{"last", fault.New(blindOrder, "orderID", "A1", md)},
		{"between pairs", fault.New(blindOrder, "orderID", "A1", md, "userID", "U9")},
		{"in Wrap", fault.Wrap(blindSentinel, blindOrder, "orderID", "A1", md)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text := tt.give.Error()
			if strings.Contains(text, "blindRetryAfterKey") || strings.Contains(text, "blindRetryValue") {
				t.Errorf("Error() = %q, metadata leaked into the text", text)
			}
			if !strings.Contains(text, "orderID=A1") {
				t.Errorf("Error() = %q, want the pair orderID=A1 kept", text)
			}
			got := fault.MetadataOf(tt.give)
			if len(got) != 1 || got["blindRetryAfterKey"] != "blindRetryValue" {
				t.Errorf("MetadataOf() = %v, want %v", got, md)
			}
		})
	}
	t.Run("pair after metadata keeps its key", func(t *testing.T) {
		text := fault.New(blindOrder, "orderID", "A1", md, "userID", "U9").Error()
		if !strings.Contains(text, "userID=U9") {
			t.Errorf("Error() = %q, want the pair userID=U9 after the metadata", text)
		}
	})
}

// "Is reports whether any fault in err's chain has the code. A kind matches every module code of
// that kind. A plain error matches nothing, not even Internal".
func TestBlindIs(t *testing.T) {
	t.Parallel()

	wrapped := fault.Wrap(fault.New(blindNotFound, "id", "1"), blindInternal)
	tests := []struct {
		name     string
		giveErr  error
		giveCode fault.Code
		want     bool
	}{
		{"own code", fault.New(blindNotFound), blindNotFound, true},
		{"own kind", fault.New(blindNotFound), fault.NotFound, true},
		{"other code of the same kind", fault.New(blindNotFound), blindOrder, false},
		{"other kind", fault.New(blindNotFound), fault.Internal, false},
		{"kind used directly", fault.New(fault.NotFound), fault.NotFound, true},
		{"kind does not match a module code", fault.New(fault.NotFound), blindNotFound, false},
		{"plain error is not Internal", blindSentinel, fault.Internal, false},
		{"plain error is not any kind", blindSentinel, fault.NotFound, false},
		{"nil", nil, fault.Internal, false},
		{"through %w", fmt.Errorf("blind: %w", fault.New(blindInvalid)), blindInvalid, true},
		{"through %w by kind", fmt.Errorf("blind: %w", fault.New(blindInvalid)), fault.InvalidArgument, true},
		{"outer of a wrap", wrapped, blindInternal, true},
		{"inner of a wrap", wrapped, blindNotFound, true},
		{"inner kind of a wrap", wrapped, fault.NotFound, true},
		{"outer kind of a wrap", wrapped, fault.Internal, true},
		{"neither", wrapped, blindInvalid, false},
		{"wrap of plain error", fault.Wrap(blindSentinel, blindAborted), fault.Aborted, true},
		{"fields alone", fault.Fields{"a": "b"}, fault.InvalidArgument, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fault.Is(tt.giveErr, tt.giveCode); got != tt.want {
				t.Errorf("Is(%v, %v) = %v, want %v", tt.giveErr, tt.giveCode, got, tt.want)
			}
		})
	}
}

// "CodeOf is the code of the outermost fault in err's chain, Internal when err is not a fault,
// and the zero Code when err is nil." The edge picks a status from it, so "outermost" matters.
func TestBlindCodeOf(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		give error
		want fault.Code
	}{
		{"nil", nil, fault.Code{}},
		{"plain", blindSentinel, fault.Internal},
		{"fields alone", fault.Fields{"a": "b"}, fault.Internal},
		{"fault", fault.New(blindNotFound), blindNotFound},
		{"kind", fault.New(fault.Unauthenticated), fault.Unauthenticated},
		{"wrap of plain", fault.Wrap(blindSentinel, blindInvalid), blindInvalid},
		{"wrap of fault is the outer", fault.Wrap(fault.New(blindNotFound), blindInternal), blindInternal},
		{"three deep", fault.Wrap(fault.Wrap(fault.New(blindNotFound), blindInternal), blindAborted), blindAborted},
		{"%w around a fault", fmt.Errorf("blind: %w", fault.New(blindNotFound)), blindNotFound},
		{"%w around a wrap", fmt.Errorf("blind: %w", fault.Wrap(fault.New(blindNotFound), blindInvalid)), blindInvalid},
		{"%w around a plain error", fmt.Errorf("blind: %w", blindSentinel), fault.Internal},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fault.CodeOf(tt.give); got != tt.want {
				t.Errorf("CodeOf() = %v, want %v", got, tt.want)
			}
		})
	}
}

// "Expected reports whether the caller caused the failure err describes; a plain error never is."
// A wrong answer moves a server bug into the caller's column, or the other way round.
func TestBlindExpected(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		give error
		want bool
	}{
		{"nil", nil, false},
		{"plain", blindSentinel, false},
		{"%w around a plain error", fmt.Errorf("blind: %w", blindSentinel), false},
		{"not found", fault.New(blindNotFound), true},
		{"invalid argument", fault.New(blindInvalid), true},
		{"aborted", fault.New(blindAborted), true},
		{"internal", fault.New(blindInternal), false},
		{"deadline exceeded", fault.New(blindDeadline), false},
		{"kind used directly", fault.New(fault.PermissionDenied), true},
		{"system kind used directly", fault.New(fault.Unavailable), false},
		{"%w around a caller's fault", fmt.Errorf("blind: %w", fault.New(blindInvalid)), true},
		{"wrap of plain error by a caller's code", fault.Wrap(blindSentinel, blindInvalid), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fault.Expected(tt.give); got != tt.want {
				t.Errorf("Expected() = %v, want %v", got, tt.want)
			}
		})
	}
}

// "Wrap makes a fault with the code that has err as its cause; Wrap(nil, ...) is nil, ... and so is
// Wrap of a Fields with no entries." The nil must be a true nil interface: a typed nil would make
// `if err != nil` true for a call that succeeded.
func TestBlindWrapNil(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		give error
	}{
		{"nil", nil},
		{"empty Fields", fault.Fields{}},
		{"nil Fields", fault.Fields(nil)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fault.Wrap(tt.give, blindInvalid, "k", "v"); got != nil {
				t.Errorf("Wrap() = %#v, want a nil error", got)
			}
		})
	}
}

// "Wrap makes a fault with the code that has err as its cause". The cause must stay reachable by
// errors.Is and errors.As, or a caller loses the sentinel it checks for.
func TestBlindWrapKeepsCause(t *testing.T) {
	t.Parallel()

	err := fault.Wrap(blindSentinel, blindInternal, "k", "v")
	if !errors.Is(err, blindSentinel) {
		t.Error("errors.Is(Wrap(sentinel), sentinel) = false, want the cause in the chain")
	}
	if got := fault.CodeOf(err); got != blindInternal {
		t.Errorf("CodeOf() = %v, want %v", got, blindInternal)
	}
	outer := fmt.Errorf("blind: %w", fault.Wrap(err, blindAborted))
	if !errors.Is(outer, blindSentinel) {
		t.Error("the sentinel is lost two wraps deep")
	}
	var fields fault.Fields
	if !errors.As(fault.Wrap(fault.Fields{"x": "y"}, blindInvalid), &fields) || fields["x"] != "y" {
		t.Errorf("errors.As found Fields %v, want the wrapped Fields", fields)
	}
}

// "FieldsOf is a copy of the first Fields in err's chain, or nil when there is none; the copy
// keeps a reader from changing what the next one sees."
func TestBlindFieldsOf(t *testing.T) {
	t.Parallel()

	validation := fault.Fields{"items": "At least one item", "email": "Not an email"}
	tests := []struct {
		name string
		give error
		want fault.Fields
	}{
		{"nil", nil, nil},
		{"plain", blindSentinel, nil},
		{"fault without fields", fault.New(blindInvalid), nil},
		{"wrap of plain", fault.Wrap(blindSentinel, blindInvalid), nil},
		{"fields alone", fault.Fields{"a": "b"}, fault.Fields{"a": "b"}},
		{"wrapped", fault.Wrap(validation, blindInvalid), validation},
		{"wrapped twice", fault.Wrap(fault.Wrap(validation, blindInvalid), blindInternal), validation},
		{"behind %w", fmt.Errorf("blind: %w", fault.Wrap(validation, blindInvalid)), validation},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := fault.FieldsOf(tt.give)
			if tt.want == nil {
				if got != nil {
					t.Errorf("FieldsOf() = %v, want nil", got)
				}
				return
			}
			if !blindSameMap(got, tt.want) {
				t.Errorf("FieldsOf() = %v, want %v", got, tt.want)
			}
		})
	}

	t.Run("copy is isolated", func(t *testing.T) {
		err := fault.Wrap(fault.Fields{"items": "At least one item"}, blindInvalid)
		first := fault.FieldsOf(err)
		first["items"] = "changed by a reader"
		first["injected"] = "by a reader"
		delete(first, "items")
		second := fault.FieldsOf(err)
		if len(second) != 1 || second["items"] != "At least one item" {
			t.Errorf("second FieldsOf() = %v, a reader's change reached it", second)
		}
	})
}

// "MetadataOf is a copy of the outermost fault's metadata, or nil when it has none. Faults further
// in the chain are not looked at". Metadata from an inner fault was meant for whoever handled it
// there; returning it would send a client a hint that was not for it.
func TestBlindMetadataOf(t *testing.T) {
	t.Parallel()

	inner := fault.New(blindNotFound, fault.Metadata{"retryAfter": "30"})
	tests := []struct {
		name string
		give error
		want fault.Metadata
	}{
		{"nil", nil, nil},
		{"plain", blindSentinel, nil},
		{"fault without metadata", fault.New(blindNotFound, "k", "v"), nil},
		{"own metadata", inner, fault.Metadata{"retryAfter": "30"}},
		{"behind %w the fault is still outermost", fmt.Errorf("blind: %w", inner), fault.Metadata{"retryAfter": "30"}},
		{"outer fault without metadata hides the inner", fault.Wrap(inner, blindInternal), nil},
		{"outer metadata only", fault.Wrap(inner, blindInternal, fault.Metadata{"region": "eu"}), fault.Metadata{"region": "eu"}},
		{"wrap of plain with metadata", fault.Wrap(blindSentinel, blindAborted, fault.Metadata{"a": "1", "b": "2"}), fault.Metadata{"a": "1", "b": "2"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := fault.MetadataOf(tt.give)
			if tt.want == nil {
				if got != nil {
					t.Errorf("MetadataOf() = %v, want nil", got)
				}
				return
			}
			if !blindSameMap(got, tt.want) {
				t.Errorf("MetadataOf() = %v, want %v", got, tt.want)
			}
		})
	}

	t.Run("copy is isolated", func(t *testing.T) {
		err := fault.New(blindNotFound, fault.Metadata{"retryAfter": "30"})
		first := fault.MetadataOf(err)
		first["retryAfter"] = "0"
		first["injected"] = "x"
		second := fault.MetadataOf(err)
		if len(second) != 1 || second["retryAfter"] != "30" {
			t.Errorf("second MetadataOf() = %v, a reader's change reached it", second)
		}
	})
}

// "Error lists the pairs sorted by key, so the text does not change from one run to the next." Go
// randomizes map order on each range, so many keys and many calls expose an unsorted listing.
func TestBlindFieldsErrorSorted(t *testing.T) {
	t.Parallel()

	fields := fault.Fields{}
	var keys []string
	for i := range 26 {
		key := "key" + string(rune('A'+i))
		keys = append(keys, key)
		fields[key] = "#"
	}
	first := fields.Error()
	for range 50 {
		if got := fields.Error(); got != first {
			t.Fatalf("Error() changed between calls:\n%q\n%q", first, got)
		}
	}
	last := -1
	for _, key := range keys {
		at := strings.Index(first, key)
		if at < 0 {
			t.Fatalf("Error() = %q, missing key %q", first, key)
		}
		if at <= last {
			t.Fatalf("Error() = %q, key %q is out of order", first, key)
		}
		last = at
	}

	t.Run("values are listed", func(t *testing.T) {
		text := fault.Fields{"items": "At least one item"}.Error()
		if !strings.Contains(text, "items") || !strings.Contains(text, "At least one item") {
			t.Errorf("Error() = %q, want the field and its problem", text)
		}
	})
}

// Readers of one shared fault must not race: FieldsOf and MetadataOf promise copies, so callers
// that change their copy in parallel touch no shared memory. Run with -race.
func TestBlindConcurrentReaders(t *testing.T) {
	t.Parallel()

	err := fault.Wrap(fault.Fields{"items": "At least one item"}, blindInvalid,
		"orderID", "A1", fault.Metadata{"retryAfter": "30"})
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			for range 200 {
				fields := fault.FieldsOf(err)
				fields["items"] = fmt.Sprint(i)
				md := fault.MetadataOf(err)
				md["retryAfter"] = fmt.Sprint(i)
				_ = err.Error()
				_ = fault.Is(err, fault.InvalidArgument)
				_ = fault.CodeOf(err)
			}
		})
	}
	wg.Wait()
	if got := fault.FieldsOf(err)["items"]; got != "At least one item" {
		t.Errorf("FieldsOf()[items] = %q after concurrent readers, want it unchanged", got)
	}
	if got := fault.MetadataOf(err)["retryAfter"]; got != "30" {
		t.Errorf("MetadataOf()[retryAfter] = %q after concurrent readers, want it unchanged", got)
	}
}

func blindSameMap[M ~map[string]string](got, want M) bool {
	if len(got) != len(want) {
		return false
	}
	for k, v := range want {
		if w, ok := got[k]; !ok || w != v {
			return false
		}
	}
	return true
}

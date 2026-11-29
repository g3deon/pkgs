package fault

import (
	"fmt"
	"strconv"
	"sync"
)

// Code identifies one kind of failure by number. The fields are unexported so a code can only come
// from a kind below or from Define, and the struct stays comparable: callers match with ==.
type Code struct {
	number  int
	kind    int
	message string
}

// kinds is indexed by number-1. A kind is a Code whose kind is its own number, so Kind() needs no
// special case and Define can tell a kind from a module code.
var kinds = [...]Code{
	{1, 1, "Not found"},
	{2, 2, "Invalid argument"},
	{3, 3, "Already exists"},
	{4, 4, "Unauthenticated"},
	{5, 5, "Permission denied"},
	{6, 6, "Failed precondition"},
	{7, 7, "Resource exhausted"},
	{8, 8, "Canceled"},
	{9, 9, "Deadline exceeded"},
	{10, 10, "Unavailable"},
	{11, 11, "Unimplemented"},
	{12, 12, "Internal server error"},
	{13, 13, "Aborted"},
}

// The common kinds, in the style of gRPC. Variables because a Code is a struct, not a constant.
var (
	NotFound           = kinds[0]
	InvalidArgument    = kinds[1]
	AlreadyExists      = kinds[2]
	Unauthenticated    = kinds[3]
	PermissionDenied   = kinds[4]
	FailedPrecondition = kinds[5]
	ResourceExhausted  = kinds[6]
	Canceled           = kinds[7]
	DeadlineExceeded   = kinds[8]
	Unavailable        = kinds[9]
	Unimplemented      = kinds[10]
	Internal           = kinds[11]
	Aborted            = kinds[12]
)

// Number is the code's MMMEE number, a kind's own number (kinds own 1-89), or 0 for the zero Code.
func (c Code) Number() int { return c.number }

// Kind is the common kind of the code; a kind is its own kind, and the zero Code has none.
func (c Code) Kind() Code {
	if c.kind < 1 || c.kind > len(kinds) {
		return Code{}
	}
	return kinds[c.kind-1]
}

// Message is a short English text for developers, never shown to an end user as is.
func (c Code) Message() string { return c.message }

// Expected reports whether the caller caused the failure, which is decided by the kind alone:
// kinds 1-8 and 13 are the caller's doing, the rest are the system's.
func (c Code) Expected() bool {
	return c.kind >= 1 && c.kind <= 8 || c.kind == 13
}

// String is "<number> <message>", the head of a fault's text.
func (c Code) String() string { return strconv.Itoa(c.number) + " " + c.message }

var (
	registryMu sync.Mutex
	registry   = map[int]struct{}{}
)

// Define makes a code from an MMMEE number, one of the common kinds and a short message. It panics
// on anything invalid or on a number already defined: codes are declared as package variables at
// program start, where a mistake must stop the program, not travel as an error nobody can handle.
func Define(number int, kind Code, message string) Code {
	switch {
	case number < 10000 || number > 99999:
		panic(fmt.Sprintf("fault: code %d is not MMMEE (five digits)", number))
	case number%100 == 0:
		panic(fmt.Sprintf("fault: code %d ends in 00, error numbers go from 01 to 99", number))
	case kind.number < 1 || kind.number > len(kinds) || kind != kinds[kind.number-1]:
		panic(fmt.Sprintf("fault: code %d needs one of the common kinds, got %q", number, kind.String()))
	case message == "":
		panic(fmt.Sprintf("fault: code %d needs a message", number))
	}

	registryMu.Lock()
	defer registryMu.Unlock()
	if _, taken := registry[number]; taken {
		panic(fmt.Sprintf("fault: code %d is already defined", number))
	}
	registry[number] = struct{}{}
	return Code{number: number, kind: kind.number, message: message}
}

package fault_test

import (
	"sync"
	"sync/atomic"
	"testing"

	"go.g3deon.com/pkgs/fault"
)

// The registry lives as long as the process, so a Define inside a test body panics on the second
// run of go test -count=2. Codes the tests only read are package variables, defined once; module
// 108 belongs to this file.
var (
	errDefOrderNotFound = fault.Define(10801, fault.NotFound, "Order not found")
	errDefCannotSave    = fault.Define(10802, fault.Internal, "Cannot save")
	errDefModuleCode    = fault.Define(10806, fault.NotFound, "A module code")
)

// Concurrent Define is exercised while the package variables are initialised, which happens once
// per process; the test below only checks what came back.
var concurrentCodes, concurrentPanics = defineConcurrently()

const concurrentN = 50

func defineConcurrently() ([]fault.Code, []any) {
	codes := make([]fault.Code, concurrentN)
	panics := make([]any, concurrentN)

	var wg sync.WaitGroup
	for i := range concurrentN {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { panics[i] = recover() }()
			codes[i] = fault.Define(20000+i*100+1, fault.Internal, "x")
		}()
	}
	wg.Wait()
	return codes, panics
}

// runs gives every run of a test that must Define at run time its own number, one module per call
// (40001, 40101...), so go test -count=N finds the registry as empty of it as the first run did and
// never reaches an error 00. Modules 400-999 allow 600 calls.
var runs atomic.Int32

func freshNumber() int { return (399+int(runs.Add(1)))*100 + 1 }

func TestKinds_NumbersMessagesExpected(t *testing.T) {
	tests := []struct {
		give         fault.Code
		wantNumber   int
		wantMessage  string
		wantExpected bool
	}{
		{fault.NotFound, 1, "Not found", true},
		{fault.InvalidArgument, 2, "Invalid argument", true},
		{fault.AlreadyExists, 3, "Already exists", true},
		{fault.Unauthenticated, 4, "Unauthenticated", true},
		{fault.PermissionDenied, 5, "Permission denied", true},
		{fault.FailedPrecondition, 6, "Failed precondition", true},
		{fault.ResourceExhausted, 7, "Resource exhausted", true},
		{fault.Canceled, 8, "Canceled", true},
		{fault.DeadlineExceeded, 9, "Deadline exceeded", false},
		{fault.Unavailable, 10, "Unavailable", false},
		{fault.Unimplemented, 11, "Unimplemented", false},
		{fault.Internal, 12, "Internal server error", false},
		{fault.Aborted, 13, "Aborted", true},
	}
	for _, tt := range tests {
		t.Run(tt.wantMessage, func(t *testing.T) {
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
		})
	}
}

func TestDefine_ValidCode_CarriesNumberKindMessage(t *testing.T) {
	c := errDefOrderNotFound

	if got := c.Number(); got != 10801 {
		t.Errorf("Number() = %d, want 10801", got)
	}
	if got := c.Kind(); got != fault.NotFound {
		t.Errorf("Kind() = %v, want NotFound", got)
	}
	if got := c.Message(); got != "Order not found" {
		t.Errorf("Message() = %q, want %q", got, "Order not found")
	}
	if !c.Expected() {
		t.Error("Expected() = false, want true (from kind NotFound)")
	}
	if got := c.String(); got != "10801 Order not found" {
		t.Errorf("String() = %q, want %q", got, "10801 Order not found")
	}
	if c != c {
		t.Error("a code is not equal to itself")
	}
	if c == fault.NotFound {
		t.Error("a defined code equals its kind")
	}
}

func TestDefine_FailureKind_NotExpected(t *testing.T) {
	c := errDefCannotSave

	if c.Expected() {
		t.Error("Expected() = true, want false (from kind Internal)")
	}
}

func TestDefine_Invalid_Panics(t *testing.T) {
	moduleCode := errDefModuleCode

	tests := []struct {
		name        string
		giveNumber  int
		giveKind    fault.Code
		giveMessage string
	}{
		{"number too short", 9999, fault.NotFound, "Short"},
		{"number too long", 100000, fault.NotFound, "Long"},
		{"error 00", 10800, fault.NotFound, "Error zero"},
		{"kind is a module code", 10803, moduleCode, "Kind not common"},
		{"kind is the zero code", 10804, fault.Code{}, "Kind missing"},
		{"empty message", 10805, fault.NotFound, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("Define(%d, ...) did not panic", tt.giveNumber)
				}
			}()
			fault.Define(tt.giveNumber, tt.giveKind, tt.giveMessage)
		})
	}
}

func TestDefine_PanicRegistersNothing(t *testing.T) {
	n := freshNumber()
	func() {
		defer func() { _ = recover() }()
		fault.Define(n, fault.NotFound, "")
	}()

	c := fault.Define(n, fault.NotFound, "Now valid")

	if c.Number() != n {
		t.Errorf("Number() = %d, want %d", c.Number(), n)
	}
}

func TestDefine_SameNumberTwice_Panics(t *testing.T) {
	n := freshNumber()
	fault.Define(n, fault.NotFound, "A")

	defer func() {
		if recover() == nil {
			t.Errorf("the second Define(%d, ...) did not panic", n)
		}
	}()
	fault.Define(n, fault.Internal, "B")
}

func TestDefine_Concurrent_DistinctNumbersSucceed(t *testing.T) {
	for i := range concurrentN {
		if concurrentPanics[i] != nil {
			t.Errorf("Define(%d, ...) panicked: %v", 20000+i*100+1, concurrentPanics[i])
		}
		if got, want := concurrentCodes[i].Number(), 20000+i*100+1; got != want {
			t.Errorf("codes[%d].Number() = %d, want %d", i, got, want)
		}
	}
}

func TestCode_Zero_NumberZeroNotExpected(t *testing.T) {
	var c fault.Code

	if c.Number() != 0 {
		t.Errorf("Number() = %d, want 0", c.Number())
	}
	if c.Expected() {
		t.Error("Expected() = true, want false")
	}
}

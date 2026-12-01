package snowflake_test

// Blind tests: written only from the package's public header (go doc -all) and docs/ERRORS.md,
// without reading the implementation. Each test quotes the promise it checks.

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/snowflake"
)

// blindEpoch is the layout's origin: "41 bits of milliseconds since 2010-11-04T01:42:54.657Z".
var blindEpoch = time.Date(2010, 11, 4, 1, 42, 54, 657_000_000, time.UTC)

// blindMake builds an ID by the published layout: 41 bits of time, 10 of node, 12 of sequence.
func blindMake(ms int64, node, seq int) snowflake.ID {
	return snowflake.ID(ms<<22 | int64(node)<<12 | int64(seq))
}

func blindGenerator(t *testing.T, node int) *snowflake.Generator {
	t.Helper()
	gen, err := snowflake.New(snowflake.Config{Node: node})
	if err != nil {
		t.Fatalf("New(Node: %d) error = %v", node, err)
	}
	return gen
}

// "New refuses a node outside 0..1023 (ErrInvalidNode)"; "ErrInvalidNode stops startup" and is
// InvalidArgument. Both ends of the range must be accepted, or node 0 or 1023 cannot run.
func TestBlindNewNodeRange(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		give    int
		wantErr bool
	}{
		{"zero", 0, false},
		{"one", 1, false},
		{"highest", 1023, false},
		{"just below", -1, true},
		{"just above", 1024, true},
		{"eleven bits", 2047, true},
		{"huge", math.MaxInt, true},
		{"most negative", math.MinInt, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen, err := snowflake.New(snowflake.Config{Node: tt.give})
			if !tt.wantErr {
				if err != nil || gen == nil {
					t.Fatalf("New() = %v, %v; want a generator", gen, err)
				}
				if got := snowflake.ID(gen.Next()).Node(); got != tt.give {
					t.Errorf("Node() of a generated ID = %d, want %d", got, tt.give)
				}
				return
			}
			if got := fault.CodeOf(err); got != snowflake.ErrInvalidNode {
				t.Fatalf("New() error = %v, want %v", err, snowflake.ErrInvalidNode)
			}
			if !fault.Is(err, fault.InvalidArgument) {
				t.Error("ErrInvalidNode is not of kind InvalidArgument")
			}
			// docs/ERRORS.md: pairs `node`, `max`.
			text := err.Error()
			if !strings.Contains(text, "node="+strconv.Itoa(tt.give)) || !strings.Contains(text, "max=") {
				t.Errorf("Error() = %q, want the pairs node=%d and max", text, tt.give)
			}
		})
	}
}

// "An ID is a positive int64 with the layout Twitter published: 41 bits of milliseconds since
// 2010-11-04T01:42:54.657Z, 10 bits of node (0 to 1023) and 12 bits of sequence"; "Node is the
// node that made the ID"; "Time is the millisecond the ID was made, in UTC." IDs stored by
// bwmarrin's copies must decode the same, so the layout is checked bit by bit.
func TestBlindLayout(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		give     snowflake.ID
		wantNode int
		wantTime time.Time
	}{
		{"epoch, node 0, seq 1", blindMake(0, 0, 1), 0, blindEpoch},
		{"epoch, node 1", blindMake(0, 1, 0), 1, blindEpoch},
		{"sequence does not spill into node", blindMake(5, 3, 4095), 3, blindEpoch.Add(5 * time.Millisecond)},
		{"highest node", blindMake(1, 1023, 0), 1023, blindEpoch.Add(time.Millisecond)},
		{"highest node and sequence", blindMake(1, 1023, 4095), 1023, blindEpoch.Add(time.Millisecond)},
		{"a known 2026 instant", blindMake(time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC).UnixMilli()-blindEpoch.UnixMilli(), 7, 9), 7, time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)},
		{"last millisecond of the 41 bits", snowflake.ID(math.MaxInt64), 1023, time.Date(2080, 7, 10, 17, 30, 30, 208_000_000, time.UTC)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.give.Node(); got != tt.wantNode {
				t.Errorf("Node() = %d, want %d", got, tt.wantNode)
			}
			got := tt.give.Time()
			if !got.Equal(tt.wantTime) {
				t.Errorf("Time() = %v, want %v", got, tt.wantTime)
			}
			if got.Location() != time.UTC {
				t.Errorf("Time() location = %v, want UTC", got.Location())
			}
		})
	}
}

// "Next returns the next ID, greater than every ID this generator returned before"; IDs are
// positive and carry the generator's node and the time they were made. A burst far past 4096 IDs
// in one goroutine crosses the per-millisecond sequence many times: the place where the
// sequence wraps or spills into the node bits.
func TestBlindNextBurst(t *testing.T) {
	t.Parallel()

	const node, count = 517, 50_000
	gen := blindGenerator(t, node)
	before := time.Now().Truncate(time.Millisecond)
	ids := make([]int64, count)
	for i := range ids {
		ids[i] = gen.Next()
	}
	after := time.Now()

	perMillisecond := map[int64]int{}
	for i, raw := range ids {
		if raw <= 0 {
			t.Fatalf("ID %d = %d, want positive", i, raw)
		}
		if i > 0 && raw <= ids[i-1] {
			t.Fatalf("ID %d = %d is not greater than the one before, %d", i, raw, ids[i-1])
		}
		id := snowflake.ID(raw)
		if got := id.Node(); got != node {
			t.Fatalf("ID %d Node() = %d, want %d", i, got, node)
		}
		made := id.Time()
		if made.Before(before) || made.After(after) {
			t.Fatalf("ID %d Time() = %v, want between %v and %v", i, made, before, after)
		}
		perMillisecond[made.UnixMilli()]++
	}
	for ms, n := range perMillisecond {
		if n > 4096 {
			t.Errorf("%d IDs in millisecond %d, want at most 4096", n, ms)
		}
	}
}

// "Generator makes IDs for one node. Safe for concurrent use." and every ID is "greater than every
// ID this generator returned before", so no two goroutines may get the same ID, and each goroutine
// sees its own IDs increase. Run with -race.
func TestBlindNextConcurrent(t *testing.T) {
	t.Parallel()

	const goroutines, perGoroutine = 16, 3000
	gen := blindGenerator(t, 3)
	results := make([][]int64, goroutines)
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() {
			ids := make([]int64, perGoroutine)
			for i := range ids {
				ids[i] = gen.Next()
			}
			results[g] = ids
		})
	}
	wg.Wait()

	seen := make(map[int64]bool, goroutines*perGoroutine)
	for g, ids := range results {
		for i, id := range ids {
			if seen[id] {
				t.Fatalf("ID %d was returned twice", id)
			}
			seen[id] = true
			if i > 0 && id <= ids[i-1] {
				t.Fatalf("goroutine %d: ID %d is not greater than its previous %d", g, id, ids[i-1])
			}
		}
	}
	if after := gen.Next(); after <= blindMax(results) {
		t.Errorf("Next() after the goroutines = %d, want greater than every earlier ID", after)
	}
}

// "10 bits of node": two generators on two nodes never make the same ID, so two processes with
// different SNOWFLAKE_NODE values cannot collide.
func TestBlindNodesNeverCollide(t *testing.T) {
	t.Parallel()

	nodes := []int{0, 1, 512, 1023}
	seen := map[int64]int{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, node := range nodes {
		gen := blindGenerator(t, node)
		wg.Go(func() {
			for range 5000 {
				id := gen.Next()
				mu.Lock()
				if other, ok := seen[id]; ok {
					t.Errorf("ID %d made by node %d and node %d", id, other, node)
				}
				seen[id] = node
				mu.Unlock()
				if got := snowflake.ID(id).Node(); got != node {
					t.Errorf("Node() = %d, want %d", got, node)
				}
			}
		})
	}
	wg.Wait()
}

// "Parse reads the canonical decimal text of a positive ID: ASCII digits only, no sign, no
// leading zero, no spaces, at most 9223372036854775807." Every accepted spelling must parse to
// its value, and String must give it back unchanged ("one ID has one spelling").
func TestBlindParseAccepts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		give string
		want snowflake.ID
	}{
		{"1", 1},
		{"9", 9},
		{"10", 10},
		{"4194304", 1 << 22},
		{"9007199254740993", 9007199254740993},
		{"9223372036854775807", math.MaxInt64},
		{"9223372036854775806", math.MaxInt64 - 1},
		{"1000000000000000000", 1_000_000_000_000_000_000},
	}
	for _, tt := range tests {
		t.Run(tt.give, func(t *testing.T) {
			got, err := snowflake.Parse(tt.give)
			if err != nil {
				t.Fatalf("Parse(%q) error = %v", tt.give, err)
			}
			if got != tt.want {
				t.Errorf("Parse(%q) = %d, want %d", tt.give, int64(got), int64(tt.want))
			}
			if s := got.String(); s != tt.give {
				t.Errorf("String() = %q, want %q", s, tt.give)
			}
		})
	}
}

// "Anything else is ErrInvalidID. The text is never put in the error: it comes from a client and
// may be a secret that was sent to the wrong field." ErrInvalidID "can come from a client's text,
// so it is the caller's to fix".
func TestBlindParseRefuses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		give string
	}{
		{"empty", ""},
		{"zero", "0"},
		{"zeros", "000"},
		{"leading zero", "0123456789"},
		{"negative", "-1234567"},
		{"negative zero", "-0"},
		{"plus sign", "+1234567"},
		{"leading space", " 1234567"},
		{"trailing space", "1234567 "},
		{"trailing newline", "1234567\n"},
		{"inner space", "123 4567"},
		{"decimal point", "1234567.0"},
		{"exponent", "1234567e3"},
		{"hex", "0x1234567"},
		{"underscore", "1_234_567"},
		{"letters", "blindSecretToken"},
		{"one past the maximum", "9223372036854775808"},
		{"far past the maximum", "123456789012345678901234567890"},
		{"maximum uint64", "18446744073709551615"},
		{"arabic-indic digits", "١٢٣٤٥٦٧"},
		{"full-width digits", "１２３４５６７"},
		{"NUL inside", "1234\x00567"},
		{"quoted", "\"1234567\""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := snowflake.Parse(tt.give)
			if err == nil {
				t.Fatalf("Parse(%q) = %d, nil; want ErrInvalidID", tt.give, int64(got))
			}
			if code := fault.CodeOf(err); code != snowflake.ErrInvalidID {
				t.Errorf("CodeOf() = %v, want %v", code, snowflake.ErrInvalidID)
			}
			if !fault.Expected(err) {
				t.Error("Expected() = false; a client's bad ID is the caller's to fix")
			}
			if len(tt.give) >= 3 && strings.Contains(err.Error(), tt.give) {
				t.Errorf("Error() = %q, carries the client's text", err.Error())
			}
		})
	}
}

// docs/ERRORS.md: 90501 carries `reason`: `Empty`, `Not a decimal number`, `Out of range`. Only
// inputs whose reason no reading can dispute are checked.
func TestBlindParseReasons(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		give       string
		wantReason string
	}{
		{"empty", "", "Empty"},
		{"letters", "abcdef", "Not a decimal number"},
		{"overflow", "9223372036854775808", "Out of range"},
		{"far overflow", "99999999999999999999999", "Out of range"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := snowflake.Parse(tt.give)
			if err == nil {
				t.Fatal("Parse() error = nil")
			}
			if !strings.Contains(err.Error(), tt.wantReason) {
				t.Errorf("Error() = %q, want the reason %q", err.Error(), tt.wantReason)
			}
		})
	}
}

// "String is the decimal text"; "MarshalText is the decimal text"; Parse reads it back. A random
// sweep across the positive range catches any value whose text does not round-trip.
func TestBlindTextRoundTrip(t *testing.T) {
	t.Parallel()

	rng := rand.New(rand.NewPCG(1, 2))
	values := []int64{1, math.MaxInt64, 1 << 53, 1<<53 + 1}
	for range 2000 {
		values = append(values, rng.Int64N(math.MaxInt64)+1)
	}
	for _, v := range values {
		id := snowflake.ID(v)
		want := strconv.FormatInt(v, 10)
		if got := id.String(); got != want {
			t.Fatalf("String() = %q, want %q", got, want)
		}
		text, err := id.MarshalText()
		if err != nil || string(text) != want {
			t.Fatalf("MarshalText() = %q, %v; want %q", text, err, want)
		}
		back, err := snowflake.Parse(want)
		if err != nil || back != id {
			t.Fatalf("Parse(%q) = %d, %v; want %d", want, int64(back), err, v)
		}
		var into snowflake.ID
		if err := into.UnmarshalText(text); err != nil || into != id {
			t.Fatalf("UnmarshalText(%q) = %d, %v; want %d", text, int64(into), err, v)
		}
	}
}

// "in JSON it is a string, because JavaScript numbers lose precision above 2^53"; "encoding/json
// writes it as a string, also as a map key."
func TestBlindJSONEncoding(t *testing.T) {
	t.Parallel()

	type blindOrder struct {
		ID     snowflake.ID   `json:"id"`
		Ref    *snowflake.ID  `json:"ref"`
		Lines  []snowflake.ID `json:"lines"`
		Nobody *snowflake.ID  `json:"nobody"`
	}
	ref := snowflake.ID(9007199254740993)
	tests := []struct {
		name string
		give any
		want string
	}{
		{"value", snowflake.ID(math.MaxInt64), `"9223372036854775807"`},
		{"above 2^53", snowflake.ID(9007199254740993), `"9007199254740993"`},
		{"struct", blindOrder{ID: 42, Ref: &ref, Lines: []snowflake.ID{1, 2}},
			`{"id":"42","ref":"9007199254740993","lines":["1","2"],"nobody":null}`},
		{"map key", map[snowflake.ID]int{7: 1}, `{"7":1}`},
		{"map value", map[string]snowflake.ID{"a": 5}, `{"a":"5"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.give)
			if err != nil {
				t.Fatalf("Marshal() error = %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("Marshal() = %s, want %s", got, tt.want)
			}
		})
	}
}

// "Text from a client is parsed strictly"; "a JSON number is refused, since a browser may already
// have rounded it"; strings, map keys and nested values decode through UnmarshalText.
func TestBlindJSONDecoding(t *testing.T) {
	t.Parallel()

	t.Run("accepted", func(t *testing.T) {
		var got struct {
			ID    snowflake.ID          `json:"id"`
			Ptr   *snowflake.ID         `json:"ptr"`
			Lines []snowflake.ID        `json:"lines"`
			ByID  map[snowflake.ID]bool `json:"byID"`
		}
		in := `{"id":"9223372036854775807","ptr":"9007199254740993","lines":["1","22"],"byID":{"333":true}}`
		if err := json.Unmarshal([]byte(in), &got); err != nil {
			t.Fatalf("Unmarshal() error = %v", err)
		}
		if got.ID != math.MaxInt64 || got.Ptr == nil || *got.Ptr != 9007199254740993 {
			t.Errorf("decoded %d and %v, want the exact values", int64(got.ID), got.Ptr)
		}
		if len(got.Lines) != 2 || got.Lines[0] != 1 || got.Lines[1] != 22 {
			t.Errorf("Lines = %v, want [1 22]", got.Lines)
		}
		if !got.ByID[333] || len(got.ByID) != 1 {
			t.Errorf("ByID = %v, want map[333:true]", got.ByID)
		}
	})

	tests := []struct {
		name string
		give string
	}{
		{"number", `{"id":123}`},
		{"number above 2^53", `{"id":9007199254740993}`},
		{"float", `{"id":1.5}`},
		{"bool", `{"id":true}`},
		{"leading zero string", `{"id":"0123"}`},
		{"negative string", `{"id":"-5"}`},
		{"empty string", `{"id":""}`},
		{"zero string", `{"id":"0"}`},
		{"spaces in string", `{"id":" 5"}`},
		{"overflow string", `{"id":"9223372036854775808"}`},
		{"bad map key", `{"byID":{"01":true}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := struct {
				ID   snowflake.ID          `json:"id"`
				ByID map[snowflake.ID]bool `json:"byID"`
			}{ID: 77}
			if err := json.Unmarshal([]byte(tt.give), &got); err == nil {
				t.Fatalf("Unmarshal(%s) error = nil, want a refusal", tt.give)
			}
			if got.ID != 77 {
				t.Errorf("ID = %d after a refused value, want it left at 77", int64(got.ID))
			}
		})
	}
}

// "UnmarshalText is Parse ... and leaves *id as it was when the text is refused." A decoder that
// zeroed or half-wrote the ID would store a wrong reference.
func TestBlindUnmarshalTextRefusal(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		give []byte
	}{
		{"nil", nil},
		{"empty", []byte{}},
		{"leading zero", []byte("012")},
		{"sign", []byte("+12")},
		{"overflow", []byte("9223372036854775808")},
		{"digits then junk", []byte("123abc")},
		{"secret", []byte("blindSecretPassword")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			id := snowflake.ID(4242)
			err := id.UnmarshalText(tt.give)
			if code := fault.CodeOf(err); code != snowflake.ErrInvalidID {
				t.Fatalf("UnmarshalText(%q) error = %v, want %v", tt.give, err, snowflake.ErrInvalidID)
			}
			if id != 4242 {
				t.Errorf("id = %d after a refused text, want 4242", int64(id))
			}
			if len(tt.give) >= 3 && strings.Contains(err.Error(), string(tt.give)) {
				t.Errorf("Error() = %q, carries the client's text", err.Error())
			}
		})
	}
}

// "database/sql stores it as an int64 with no Scanner or Valuer." A Valuer or Scanner would change
// how every repository stores and reads IDs.
func TestBlindNoSQLInterfaces(t *testing.T) {
	t.Parallel()

	var value any = snowflake.ID(1)
	var pointer any = new(snowflake.ID)
	if _, ok := value.(driver.Valuer); ok {
		t.Error("ID implements driver.Valuer")
	}
	if _, ok := pointer.(driver.Valuer); ok {
		t.Error("*ID implements driver.Valuer")
	}
	if _, ok := value.(sql.Scanner); ok {
		t.Error("ID implements sql.Scanner")
	}
	if _, ok := pointer.(sql.Scanner); ok {
		t.Error("*ID implements sql.Scanner")
	}
	// database/sql's default converter turns a defined int64 type into an int64.
	got, err := driver.DefaultParameterConverter.ConvertValue(snowflake.ID(math.MaxInt64))
	if err != nil || got != int64(math.MaxInt64) {
		t.Errorf("ConvertValue() = %#v, %v; want int64(%d)", got, err, int64(math.MaxInt64))
	}
}

func blindMax(results [][]int64) int64 {
	var most int64
	for _, ids := range results {
		for _, id := range ids {
			most = max(most, id)
		}
	}
	return most
}

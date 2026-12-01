package ids_test

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/ids"
)

// The results go to these, so the compiler cannot drop the work that makes them.
var (
	sinkList []int64
	sinkErr  error
)

// distinctIDs returns count different IDs of 19 digits, the size of a Snowflake ID today, in the
// range ParseList accepts. The same count gives the same IDs on every run.
func distinctIDs(count int) []string {
	const (
		first = 1_700_000_000_000_000_000
		step  = 1_234_567_891_011
	)
	texts := make([]string, count)
	for i := range texts {
		texts[i] = strconv.FormatInt(first+int64(i)*step, 10)
	}
	return texts
}

// listOf joins count items taken in turn from the first distinct IDs, so distinct == count is a
// list with no repeats and a smaller distinct is a list that repeats them.
func listOf(count, distinct int) string {
	texts := distinctIDs(distinct)
	items := make([]string, count)
	for i := range items {
		items[i] = texts[i%distinct]
	}
	return strings.Join(items, ",")
}

// naiveParse is what a handler writes without ids: split, parse each item, drop repeats with a map.
// It is the baseline for the numbers, and it is also less strict than ParseList (it accepts a sign
// and a leading zero, and it has no cap), so it is the cheapest possible answer to a weaker question.
func naiveParse(raw string) ([]int64, error) {
	parts := strings.Split(raw, ",")
	list := make([]int64, 0, len(parts))
	seen := make(map[int64]struct{}, len(parts))
	for _, part := range parts {
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("parsing an ID: %w", err)
		}
		if _, dup := seen[id]; !dup {
			seen[id] = struct{}{}
			list = append(list, id)
		}
	}
	return list, nil
}

// benchmarkParseList runs ParseList over a list that must hold want IDs once repeats are dropped.
func benchmarkParseList(b *testing.B, raw string, max, want int) {
	b.Helper()

	list, err := ids.ParseList(raw, max)
	if err != nil {
		b.Fatal(err)
	}
	if len(list) != want {
		b.Fatalf("got %d IDs, want %d", len(list), want)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()

	for b.Loop() {
		sinkList, sinkErr = ids.ParseList(raw, max)
	}
}

func BenchmarkParseList_1(b *testing.B) {
	benchmarkParseList(b, listOf(1, 1), 1, 1)
}

func BenchmarkParseList_10(b *testing.B) {
	benchmarkParseList(b, listOf(10, 10), 10, 10)
}

func BenchmarkParseList_100(b *testing.B) {
	benchmarkParseList(b, listOf(100, 100), 100, 100)
}

func BenchmarkParseList_1000(b *testing.B) {
	benchmarkParseList(b, listOf(1000, 1000), 1000, 1000)
}

func BenchmarkParseList_repeats(b *testing.B) {
	benchmarkParseList(b, listOf(100, 10), 100, 10)
}

// The refusal costs one scan for the commas; what it allocates is the fault, the same for any size.
func BenchmarkParseList_overCap(b *testing.B) {
	const (
		size = 1 << 20
		max  = 100
	)
	raw := strings.Repeat("1,", size/2)

	_, err := ids.ParseList(raw, max)
	if !fault.Is(err, ids.ErrTooManyIDs) {
		b.Fatalf("got %v, want %v", err, ids.ErrTooManyIDs)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()

	for b.Loop() {
		sinkList, sinkErr = ids.ParseList(raw, max)
	}
}

func BenchmarkParseList_badItem(b *testing.B) {
	raw := listOf(99, 99) + ",12a"

	_, err := ids.ParseList(raw, 100)
	if !fault.Is(err, ids.ErrInvalidList) {
		b.Fatalf("got %v, want %v", err, ids.ErrInvalidList)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()

	for b.Loop() {
		sinkList, sinkErr = ids.ParseList(raw, 100)
	}
}

func BenchmarkBaseline_SplitParseInt_100(b *testing.B) {
	raw := listOf(100, 100)

	list, err := naiveParse(raw)
	if err != nil {
		b.Fatal(err)
	}
	if len(list) != 100 {
		b.Fatalf("got %d IDs, want 100", len(list))
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()

	for b.Loop() {
		sinkList, sinkErr = naiveParse(raw)
	}
}

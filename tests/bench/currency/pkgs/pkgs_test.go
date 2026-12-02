package pkgs_test

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
	"unsafe"

	"go.g3deon.com/pkgs/currency"
	"go.g3deon.com/pkgs/tests/bench/currency/benchkit"
)

var candidate = benchkit.Candidate{
	Name: "go.g3deon.com/pkgs/currency",
	ByNumeric: func(n int) (string, int, bool, bool) {
		c, err := currency.FromNumeric(n)
		if err != nil {
			return "", 0, false, false
		}
		minor, hasMinor := c.MinorUnits()
		return c.Code(), minor, hasMinor, true
	},
	ByAlpha: func(code string) (int, bool) {
		c, err := currency.Parse(code)
		if err != nil {
			return 0, false
		}
		return c.Numeric(), true
	},
}

func TestGates(t *testing.T)  { benchkit.RunGates(t, candidate) }
func TestMemory(t *testing.T) { benchkit.RunMemory(t, candidate) }

func BenchmarkNumericHit(b *testing.B)  { benchkit.NumericHit(b, candidate) }
func BenchmarkAlphaHit(b *testing.B)    { benchkit.AlphaHit(b, candidate) }
func BenchmarkNumericMiss(b *testing.B) { benchkit.NumericMiss(b, candidate) }
func BenchmarkAlphaMiss(b *testing.B)   { benchkit.AlphaMiss(b, candidate) }

// The encodings are findings of this package alone: go-money has no equivalent to compare with.
var (
	sinkScanTarget currency.Currency
	sinkBytes      []byte
	sinkValue      driver.Value
	sinkErr        error
)

// Each benchmark's input is made outside the loop, and a failure stops it before it is timed.
func BenchmarkScan(b *testing.B) {
	b.ReportAllocs()
	var c currency.Currency
	for b.Loop() {
		sinkErr = c.Scan(int64(214))
	}
	sinkScanTarget = c
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

// Value uses USD (840), not DOP (214): the runtime boxes an integer below 256 without allocating, and
// an assigned numeric code above that is what a real row costs.
func BenchmarkValue(b *testing.B) {
	b.ReportAllocs()
	c := currency.USD
	for b.Loop() {
		sinkValue, sinkErr = c.Value()
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkMarshalText(b *testing.B) {
	b.ReportAllocs()
	c := currency.DOP
	for b.Loop() {
		sinkBytes, sinkErr = c.MarshalText()
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkUnmarshalText(b *testing.B) {
	b.ReportAllocs()
	var c currency.Currency
	give := []byte("DOP")
	for b.Loop() {
		sinkErr = c.UnmarshalText(give)
	}
	sinkScanTarget = c
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkJSONRoundTrip(b *testing.B) {
	b.ReportAllocs()
	type body struct {
		C currency.Currency `json:"currency"`
	}
	give := body{C: currency.DOP}
	var got body
	for b.Loop() {
		sinkBytes, sinkErr = json.Marshal(give)
		if sinkErr != nil {
			b.Fatal(sinkErr)
		}
		if sinkErr = json.Unmarshal(sinkBytes, &got); sinkErr != nil {
			b.Fatal(sinkErr)
		}
	}
	sinkScanTarget = got.C
}

// The Amount benchmarks have the names of gomoney's, so tools/benchtable lines them up. Each input is
// made outside the loop, and a failure stops the benchmark after it, before anything is reported.
var (
	sinkAmount  currency.Amount
	sinkAmounts []currency.Amount
	sinkCompare int
	sinkSlice   []byte
)

var (
	// 1500.25 and 25.00 DOP, the same numbers gomoney uses.
	amountA = mustAmount(150025, currency.DOP)
	amountB = mustAmount(2500, currency.DOP)
)

func mustAmount(minor int64, c currency.Currency) currency.Amount {
	a, err := currency.NewAmount(minor, c)
	if err != nil {
		panic(err)
	}
	return a
}

func BenchmarkAmountNew(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkAmount, sinkErr = currency.NewAmount(150025, currency.DOP)
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkAmountAdd(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkAmount, sinkErr = amountA.Add(amountB)
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkAmountSub(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkAmount, sinkErr = amountA.Sub(amountB)
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkAmountCompare(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkCompare, sinkErr = amountA.Compare(amountB)
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkAmountSplit3(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkAmounts = amountA.Split(3)
	}
}

// Not like for like: gomoney's Display adds the symbol and the grouping ("RD$1,500.25"), and this
// writes bare digits into a buffer that is reused.
func BenchmarkAmountFormat(b *testing.B) {
	b.ReportAllocs()
	buf := make([]byte, 0, 32)
	ok := true
	for b.Loop() {
		buf, ok = amountA.AppendMajor(buf[:0])
	}
	sinkSlice = buf
	if !ok {
		b.Fatal("AppendMajor refused DOP")
	}
}

// Not like for like: gomoney has no text parser, so its side is NewFromFloat, which goes through a
// float64 and rounds, and this reads the digits exactly.
func BenchmarkAmountParse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkAmount, sinkErr = currency.ParseAmount("1500.25", currency.DOP)
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

// The shape differs from gomoney's: this is {"amountMinor":150025,"currency":"DOP"}, read back as an
// int64, and gomoney's is {"amount":150025,"currency":"DOP"}, read back through a float64.
func BenchmarkAmountJSONRoundTrip(b *testing.B) {
	b.ReportAllocs()
	type body struct {
		A currency.Amount `json:"amount"`
	}
	give := body{A: amountA}
	var got body
	for b.Loop() {
		sinkBytes, sinkErr = json.Marshal(give)
		if sinkErr != nil {
			b.Fatal(sinkErr)
		}
		if sinkErr = json.Unmarshal(sinkBytes, &got); sinkErr != nil {
			b.Fatal(sinkErr)
		}
	}
	sinkAmount = got.A
}

// amountsKept is how many amounts TestAmountMemory keeps alive.
const amountsKept = 1_000_000

// TestAmountMemory prints the size of one Amount and what a million of them cost on the heap. It never
// fails: the lines are findings.
func TestAmountMemory(t *testing.T) {
	name := candidate.Name
	fmt.Fprintf(t.Output(), "memory %s amount_size %d bytes\n", name, unsafe.Sizeof(currency.Amount{}))

	before := heapNow()
	kept := make([]currency.Amount, amountsKept)
	for i := range kept {
		kept[i] = mustAmount(int64(i), currency.DOP)
	}
	after := heapNow()
	runtime.KeepAlive(kept)
	fmt.Fprintf(t.Output(), "memory %s amounts_1e6 heap %d objects %d\n", name,
		int64(after.HeapAlloc)-int64(before.HeapAlloc), int64(after.HeapObjects)-int64(before.HeapObjects))
}

// heapNow reads the heap after two collections: the first can leave finalizer-freed objects for the
// second.
func heapNow() runtime.MemStats {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m
}

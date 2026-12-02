package gomoney_test

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strconv"
	"testing"
	"unsafe"

	money "github.com/Rhymond/go-money"
	"go.g3deon.com/pkgs/tests/bench/currency/benchkit"
)

// numericText is every numeric code as the three-digit string go-money looks it up by, made once
// before any timer starts: its fastest correct input.
var numericText = func() (text [1000]string) {
	for n := range text {
		text[n] = fmt.Sprintf("%03d", n)
	}
	return text
}()

// The candidate never calls money.AddCurrency: the table is a package variable every importer
// shares, which is part of what the gates measure.
var candidate = benchkit.Candidate{
	Name: "gomoney",
	ByNumeric: func(n int) (string, int, bool, bool) {
		if n < 0 || n >= len(numericText) {
			return "", 0, false, false
		}
		c := money.GetCurrencyByNumericCode(numericText[n])
		if c == nil {
			return "", 0, false, false
		}
		// go-money has no "no minor units": every currency has a fraction, so hasMinor is always true.
		return c.Code, c.Fraction, true, true
	},
	ByAlpha: func(code string) (int, bool) {
		c := money.GetCurrency(code)
		if c == nil {
			return 0, false
		}
		// go-money holds currencies with no numeric code: found, but with the wrong one.
		if c.NumericCode == "" {
			return 0, true
		}
		n, err := strconv.Atoi(c.NumericCode)
		if err != nil {
			return 0, true
		}
		return n, true
	},
}

var sinkCurrency *money.Currency

func TestGates(t *testing.T)  { benchkit.RunGates(t, candidate) }
func TestMemory(t *testing.T) { benchkit.RunMemory(t, candidate) }

func BenchmarkNumericHit(b *testing.B)  { benchkit.NumericHit(b, candidate) }
func BenchmarkAlphaHit(b *testing.B)    { benchkit.AlphaHit(b, candidate) }
func BenchmarkNumericMiss(b *testing.B) { benchkit.NumericMiss(b, candidate) }
func BenchmarkAlphaMiss(b *testing.B)   { benchkit.AlphaMiss(b, candidate) }

// BenchmarkNumericHitSprintf is prima's path: the three-digit string is formatted inside the loop
// (finding).
func BenchmarkNumericHitSprintf(b *testing.B) {
	b.ReportAllocs()
	numerics := benchkit.Numerics(b)
	i := 0
	for b.Loop() {
		sinkCurrency = money.GetCurrencyByNumericCode(fmt.Sprintf("%03d", numerics[i]))
		i++
		if i == len(numerics) {
			i = 0
		}
	}
}

// The Amount benchmarks have the names of pkgs's, so tools/benchtable lines them up. Each input is
// made outside the loop, and a failure stops the benchmark after it. The candidate never calls
// money.AddCurrency.
var (
	sinkMoney   *money.Money
	sinkMonies  []*money.Money
	sinkCompare int
	sinkText    string
	sinkBytes   []byte
	sinkErr     error
)

var (
	// 1500.25 and 25.00 DOP, the same numbers pkgs uses.
	moneyA = money.New(150025, money.DOP)
	moneyB = money.New(2500, money.DOP)
)

func BenchmarkAmountNew(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkMoney = money.New(150025, money.DOP)
	}
}

func BenchmarkAmountAdd(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkMoney, sinkErr = moneyA.Add(moneyB)
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkAmountSub(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkMoney, sinkErr = moneyA.Subtract(moneyB)
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkAmountCompare(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkCompare, sinkErr = moneyA.Compare(moneyB)
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

func BenchmarkAmountSplit3(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkMonies, sinkErr = moneyA.Split(3)
	}
	if sinkErr != nil {
		b.Fatal(sinkErr)
	}
}

// Not like for like: Display adds the symbol and the grouping ("RD$1,500.25") and returns a new
// string, and pkgs's AppendMajor writes bare digits into a buffer that is reused.
func BenchmarkAmountFormat(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkText = moneyA.Display()
	}
}

// Not like for like: go-money has no text parser, so this is NewFromFloat, which goes through a
// float64 and rounds, and pkgs's ParseAmount reads the digits exactly.
func BenchmarkAmountParse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		sinkMoney = money.NewFromFloat(1500.25, money.DOP)
	}
}

// The shape differs from pkgs's: this is {"amount":150025,"currency":"DOP"}, read back through a
// float64, and pkgs's is {"amountMinor":150025,"currency":"DOP"}, read back as an int64.
func BenchmarkAmountJSONRoundTrip(b *testing.B) {
	b.ReportAllocs()
	type body struct {
		A *money.Money `json:"amount"`
	}
	give := body{A: moneyA}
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
	sinkMoney = got.A
}

// amountsKept is how many amounts TestAmountMemory keeps alive.
const amountsKept = 1_000_000

// TestAmountMemory prints the size of one Money and what a million *Money cost on the heap, the way
// a []*money.Money made with money.New holds them. It never fails: the lines are findings. The size
// is that of the Money behind the pointer; the slice also holds an 8-byte pointer to each.
func TestAmountMemory(t *testing.T) {
	name := candidate.Name
	fmt.Fprintf(t.Output(), "memory %s amount_size %d bytes\n", name, unsafe.Sizeof(money.Money{}))

	before := heapNow()
	kept := make([]*money.Money, amountsKept)
	for i := range kept {
		kept[i] = money.New(int64(i), money.DOP)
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

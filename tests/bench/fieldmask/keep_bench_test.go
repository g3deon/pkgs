package fieldmask_test

import (
	"testing"

	v1 "go.g3deon.com/fieldmask"
	"go.g3deon.com/pkgs/fieldmask"
)

// flat is v1's own benchmark struct.
type flat struct {
	A string  `json:"a"`
	B int     `json:"b"`
	C bool    `json:"c"`
	D float64 `json:"d"`
}

// The types below are shaped to what v1 survives: values only, no struct as the first field, and no
// two fields of one struct type, so both libraries run the same case.
type shipTo struct {
	City string `json:"city"`
	Zip  string `json:"zip"`
}

type billTo struct {
	City string `json:"city"`
	Zip  string `json:"zip"`
}

type nested struct {
	Name string `json:"name"`
	Note string `json:"note"`
	Ship shipTo `json:"ship"`
	Bill billTo `json:"bill"`
}

var (
	fullFlat   = flat{A: "alpha", B: 2, C: true, D: 4.5}
	fullNested = nested{
		Name: "Ana", Note: "fragile",
		Ship: shipTo{City: "Quito", Zip: "170101"},
		Bill: billTo{City: "Lima", Zip: "15001"},
	}
)

func mustMask(b *testing.B, paths ...string) fieldmask.Mask {
	b.Helper()
	m, err := fieldmask.New(paths...)
	if err != nil {
		b.Fatal(err)
	}
	return m
}

func BenchmarkKeep_Flat(b *testing.B) {
	paths := []string{"a", "b", "c"}

	b.Run("v1", func(b *testing.B) {
		m := v1.New(paths...)
		v := fullFlat
		if err := m.Apply(&v); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			v = fullFlat
			if err := m.Apply(&v); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("pkgs", func(b *testing.B) {
		m := mustMask(b, paths...)
		v := fullFlat
		if err := m.Keep(&v); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			v = fullFlat
			if err := m.Keep(&v); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkKeep_Nested(b *testing.B) {
	paths := []string{"name", "ship.city", "bill.zip"}

	b.Run("v1", func(b *testing.B) {
		m := v1.New(paths...)
		v := fullNested
		if err := m.Apply(&v); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			v = fullNested
			if err := m.Apply(&v); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("pkgs", func(b *testing.B) {
		m := mustMask(b, paths...)
		v := fullNested
		if err := m.Keep(&v); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		for b.Loop() {
			v = fullNested
			if err := m.Keep(&v); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkKeep_Parallel(b *testing.B) {
	m := mustMask(b, "name", "ship.city", "bill.zip")
	warm := fullNested
	if err := m.Keep(&warm); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		v := fullNested
		for pb.Next() {
			v = fullNested
			if err := m.Keep(&v); err != nil {
				b.Error(err)
				return
			}
		}
	})
}

func BenchmarkParse(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		if _, err := fieldmask.Parse("name,ship.city,bill.zip"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCheck(b *testing.B) {
	m := mustMask(b, "name", "ship.city", "bill.zip")
	if err := m.Check((*nested)(nil)); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := m.Check((*nested)(nil)); err != nil {
			b.Fatal(err)
		}
	}
}

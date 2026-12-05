package benchtable

import (
	"bytes"
	"fmt"
	"math"
	"strings"
)

// Render writes the Markdown: a line naming the machine, then one collapsible block per package
// (the label's first segment). A package measured on its own holds its table; one with several
// labels holds, under subtitles, the candidates' times side by side when they share benchmarks, and
// then each label's table. The blank lines around tables, headings and inside <details> are what
// makes GitHub draw them.
func Render(rep Report, goVersion, date string) []byte {
	var b bytes.Buffer
	cpu := rep.CPU
	if cpu == "" {
		cpu = "an unknown CPU"
	}
	fmt.Fprintf(&b, "Measured on %s, %s/%s, %s, %s, median of %d runs.\n", cpu, rep.GOOS, rep.GOARCH, goVersion, date, rep.Runs)
	for _, group := range sections(rep.Packages) {
		n := 0
		for _, p := range group {
			n += len(p.Benchmarks)
		}
		noun := "benchmarks"
		if n == 1 {
			noun = "benchmark"
		}
		fmt.Fprintf(&b, "\n<details><summary><b>%s</b> (%d %s)</summary>\n", section(group[0].Label), n, noun)
		if len(group) == 1 {
			table(&b, group[0])
		} else {
			compare(&b, group)
			for _, p := range group {
				fmt.Fprintf(&b, "\n#### %s\n", p.Label)
				table(&b, p)
			}
		}
		b.WriteString("\n</details>\n")
	}
	return b.Bytes()
}

// section is the package a label belongs to: currency/gomoney and currency/pkgs are both currency.
func section(label string) string {
	name, _, _ := strings.Cut(label, "/")
	return name
}

// sections groups the packages, which Read sorts by label, so a package's labels are adjacent.
func sections(packages []Package) [][]Package {
	var out [][]Package
	for _, p := range packages {
		if n := len(out); n > 0 && section(out[n-1][0].Label) == section(p.Label) {
			out[n-1] = append(out[n-1], p)
			continue
		}
		out = append(out, []Package{p})
	}
	return out
}

func table(b *bytes.Buffer, p Package) {
	b.WriteString("\n| Benchmark | Time/op | Bytes/op | Allocs/op |\n|---|---:|---:|---:|\n")
	for _, bm := range p.Benchmarks {
		fmt.Fprintf(b, "| `%s` | %s | %s | %d |\n", bm.Name, FormatTime(bm.Time), FormatBytes(bm.Bytes), int64(math.Round(bm.Allocs)))
	}
}

// compare writes the times of the benchmarks that two or more of a package's labels ran, one column
// per label that ran any of them. Names must match exactly: a memory store's Get beside a network
// client's Get/redis would compare things the benchmarks never meant to.
func compare(b *bytes.Buffer, group []Package) {
	if len(group) < 2 {
		return
	}
	times := make([]map[string]float64, len(group))
	ran := map[string]int{}
	var order []string
	for i, p := range group {
		times[i] = map[string]float64{}
		for _, bm := range p.Benchmarks {
			times[i][bm.Name] = bm.Time
			if ran[bm.Name] == 0 {
				order = append(order, bm.Name)
			}
			ran[bm.Name]++
		}
	}
	var rows []string
	for _, name := range order {
		if ran[name] >= 2 {
			rows = append(rows, name)
		}
	}
	var cols []int
	for i := range group {
		for _, name := range rows {
			if _, ok := times[i][name]; ok {
				cols = append(cols, i)
				break
			}
		}
	}
	if len(rows) == 0 {
		return
	}

	b.WriteString("\n#### Comparison\n\nTime per operation of each candidate (fastest in bold; — not measured):\n\n| Benchmark |")
	for _, i := range cols {
		fmt.Fprintf(b, " `%s` |", strings.TrimPrefix(group[i].Label, section(group[i].Label)+"/"))
	}
	b.WriteString("\n|---|" + strings.Repeat("---:|", len(cols)) + "\n")
	for _, name := range rows {
		fastest := math.Inf(1)
		for _, i := range cols {
			if t, ok := times[i][name]; ok {
				fastest = min(fastest, t)
			}
		}
		fmt.Fprintf(b, "| `%s` |", name)
		for _, i := range cols {
			t, ok := times[i][name]
			switch {
			case !ok:
				b.WriteString(" — |")
			case t == fastest:
				fmt.Fprintf(b, " **%s** |", FormatTime(t))
			default:
				fmt.Fprintf(b, " %s |", FormatTime(t))
			}
		}
		b.WriteString("\n")
	}
}

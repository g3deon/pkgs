package benchtable

import (
	"bytes"
	"fmt"
	"math"
)

// Render writes the Markdown: a line naming the machine, and a collapsible table per package. The
// blank lines inside <details> are what makes GitHub draw the table.
func Render(rep Report, goVersion, date string) []byte {
	var b bytes.Buffer
	cpu := rep.CPU
	if cpu == "" {
		cpu = "an unknown CPU"
	}
	fmt.Fprintf(&b, "Measured on %s, %s/%s, %s, %s, median of %d runs.\n", cpu, rep.GOOS, rep.GOARCH, goVersion, date, rep.Runs)
	for _, p := range rep.Packages {
		noun := "benchmarks"
		if len(p.Benchmarks) == 1 {
			noun = "benchmark"
		}
		fmt.Fprintf(&b, "\n<details><summary><b>%s</b> (%d %s)</summary>\n\n", p.Label, len(p.Benchmarks), noun)
		b.WriteString("| Benchmark | Time/op | Bytes/op | Allocs/op |\n|---|---:|---:|---:|\n")
		for _, bm := range p.Benchmarks {
			fmt.Fprintf(&b, "| `%s` | %s | %s | %d |\n", bm.Name, FormatTime(bm.Time), FormatBytes(bm.Bytes), int64(math.Round(bm.Allocs)))
		}
		b.WriteString("\n</details>\n")
	}
	return b.Bytes()
}

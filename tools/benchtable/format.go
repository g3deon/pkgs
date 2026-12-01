package benchtable

import (
	"math"
	"strconv"
	"strings"
)

// FormatTime says nanoseconds as ns, µs, ms or s with three significant digits: 412 ns, 1.23 µs,
// 18.4 ms.
func FormatTime(ns float64) string {
	return scale(ns, 1000, []string{"ns", "µs", "ms", "s"}, false)
}

// FormatBytes says a byte count as B (whole), KiB, MiB or GiB with three significant digits: 512 B,
// 1.50 KiB, 19.0 MiB.
func FormatBytes(n float64) string {
	return scale(n, 1024, []string{"B", "KiB", "MiB", "GiB"}, true)
}

// scale climbs the units while the rounded value reaches the base, so 999.6 ns is 1.00 µs and not
// "1000 ns". Whole says the first unit has no decimals.
func scale(v, base float64, units []string, whole bool) string {
	for unit := 0; ; unit++ {
		whole := whole && unit == 0
		rounded, decimals := round(v, whole)
		if rounded < base || unit == len(units)-1 {
			return strconv.FormatFloat(rounded, 'f', decimals, 64) + " " + units[unit]
		}
		v /= base
	}
}

// round rounds to three significant digits, or to a whole number, and says how many decimals show
// the digits that are left: trailing zeros stay, 1.50 and 19.0.
func round(v float64, whole bool) (rounded float64, decimals int) {
	if whole {
		return math.Round(v), 0
	}
	e := strconv.FormatFloat(v, 'e', 2, 64) // 1.23e+03
	rounded, _ = strconv.ParseFloat(e, 64)
	if rounded == 0 {
		return 0, 0
	}
	_, exp, _ := strings.Cut(e, "e")
	n, _ := strconv.Atoi(exp)
	return rounded, max(0, 2-n)
}

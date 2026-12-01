package progress

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	width     = 960
	margin    = 24
	cellSize  = 10
	pitch     = 12 // a cell and the 2px gap after it
	charWidth = 7  // a rough width for 11px sans-serif; no font metrics are available

	blockPad   = 10
	blockGap   = 12
	blockTitle = 26
	blockMin   = 160 // an area narrower than this wraps its cells into a tall column

	headerTitleY = 40
	headerCountY = 64
	headerBottom = 84
	badgeHeight  = 20
	badgeGap     = 8
	badgePad     = 16 // a badge's text is inset by half of it on each side
	badgeTextY   = 14
	badgesBottom = 24
	blockTitleY  = 17

	background = "#0d1117"
	border     = "#30363d"
	colorPass  = "#2da44e"
	colorWait  = "#6e7781"
	colorFail  = "#cf222e"
	textMain   = "#e6edf3"
	textMuted  = "#8b949e"

	fontStack = "-apple-system, Segoe UI, Helvetica, Arial, sans-serif"
)

type tally struct{ pass, pending, fail int }

func (t *tally) add(s Status) {
	switch s {
	case Pass:
		t.pass++
	case Pending:
		t.pending++
	default:
		t.fail++
	}
}

func (t tally) total() int { return t.pass + t.pending + t.fail }

type block struct {
	title string
	count tally
	cells []Cell

	minW, w, h, cols int
}

func textWidth(s string) int { return utf8.RuneCountInString(s) * charWidth }

// Render draws the picture. Areas keep the order they first appear in, which the caller fixes by
// the order it runs the modules; subjects and cells are sorted here, so the order tests arrive in
// within an area cannot change a byte.
func Render(title string, cells []Cell) []byte {
	blocks, all := buildBlocks(cells)
	return drawSVG(title, blocks, all)
}

func buildBlocks(cells []Cell) ([]*block, tally) {
	byTitle := map[string]*block{}
	var blocks []*block
	var all tally
	for _, c := range cells {
		b, ok := byTitle[c.Area]
		if !ok {
			b = &block{title: c.Area}
			byTitle[c.Area] = b
			blocks = append(blocks, b)
		}
		b.count.add(c.Status)
		all.add(c.Status)
		b.cells = append(b.cells, c)
	}
	for _, b := range blocks {
		slices.SortStableFunc(b.cells, func(x, y Cell) int { return cmp.Compare(x.Test, y.Test) })
	}
	return blocks, all
}

func drawSVG(title string, blocks []*block, all tally) []byte {
	var body bytes.Buffer
	y := writeHeader(&body, title, all)
	y = writeBadges(&body, y, blocks)
	y = writeBlocks(&body, y, blocks)
	height := y + margin - blockGap

	var out bytes.Buffer
	fmt.Fprintf(&out, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d" `+
		`role="img" aria-label="%s test progress" font-family="%s">`+"\n",
		width, height, width, height, esc(title), esc(fontStack))
	fmt.Fprintf(&out, "<title>%s test progress</title>\n", esc(title))
	fmt.Fprintf(&out, `<rect width="%d" height="%d" fill="%s"/>`+"\n", width, height, background)
	out.Write(body.Bytes())
	out.WriteString("</svg>\n")
	return out.Bytes()
}

func writeHeader(b *bytes.Buffer, title string, all tally) int {
	percent := 0
	if all.total() > 0 {
		percent = all.pass * 100 / all.total()
	}
	fmt.Fprintf(b, `<text x="%d" y="%d" font-size="22" font-weight="700" fill="%s">%s</text>`+"\n",
		margin, headerTitleY, textMain, esc(title))
	counts := fmt.Sprintf("%d/%d passing (%d%%), %d pending, %d failing",
		all.pass, all.total(), percent, all.pending, all.fail)
	fmt.Fprintf(b, `<text x="%d" y="%d" font-size="14" fill="%s">%s</text>`+"\n",
		margin, headerCountY, textMuted, esc(counts))
	return headerBottom
}

func writeBadges(b *bytes.Buffer, y int, blocks []*block) int {
	x := margin
	for _, blk := range blocks {
		label := fmt.Sprintf("%s %d/%d", blk.title, blk.count.pass, blk.count.total())
		fill := colorWait
		switch {
		case blk.count.fail > 0:
			fill = colorFail
		case blk.count.total() > 0 && blk.count.pass == blk.count.total():
			fill = colorPass
		}
		w := textWidth(label) + badgePad
		if x+w > width-margin && x > margin {
			x = margin
			y += badgeHeight + badgeGap
		}
		fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" rx="4" fill="%s"/>`+"\n",
			x, y, w, badgeHeight, fill)
		fmt.Fprintf(b, `<text x="%d" y="%d" font-size="12" font-weight="600" fill="#ffffff">%s</text>`+"\n",
			x+badgePad/2, y+badgeTextY, esc(label))
		x += w + badgeGap
	}
	return y + badgeHeight + badgesBottom
}

// writeBlocks packs the areas left to right in rows, each as wide as its cells ask for beyond a
// minimum that fits its title and its widest label.
func writeBlocks(b *bytes.Buffer, y int, blocks []*block) int {
	inner := width - 2*margin
	for _, blk := range blocks {
		blk.minW = blockMinWidth(blk)
	}

	for start := 0; start < len(blocks); {
		end, used := start, 0
		for end < len(blocks) {
			next := used + blocks[end].minW
			if end > start {
				next += blockGap
			}
			if next > inner && end > start {
				break
			}
			used = next
			end++
		}
		row := blocks[start:end]
		assignWidths(row, inner-used)

		rowH := 0
		for _, blk := range row {
			layoutBlock(blk)
			rowH = max(rowH, blk.h)
		}
		x := margin
		for _, blk := range row {
			writeBlock(b, x, y, rowH, blk)
			x += blk.w + blockGap
		}
		y += rowH + blockGap
		start = end
	}
	return y
}

func blockLabel(blk *block) string {
	return fmt.Sprintf("%s · %d/%d", blk.title, blk.count.pass, blk.count.total())
}

func blockMinWidth(blk *block) int {
	return max(blockMin, textWidth(blockLabel(blk))+2*blockPad)
}

// assignWidths shares what is left of a row among its blocks by their cell counts; the last block
// takes the rounding so the row is exactly full.
func assignWidths(row []*block, extra int) {
	weights, sum := make([]int, len(row)), 0
	for i, blk := range row {
		weights[i] = blk.count.total()
		sum += weights[i]
	}
	if sum == 0 {
		for i := range weights {
			weights[i] = 1
		}
		sum = len(row)
	}
	given := 0
	for i, blk := range row {
		share := extra * weights[i] / sum
		if i == len(row)-1 {
			share = extra - given
		}
		blk.w = blk.minW + share
		given += share
	}
}

// layoutBlock fills the area's width with cells, row after row.
func layoutBlock(blk *block) {
	inner := blk.w - 2*blockPad
	blk.cols = max(1, (inner+(pitch-cellSize))/pitch)
	rows := (len(blk.cells) + blk.cols - 1) / blk.cols
	blk.h = blockTitle + max(rows, 1)*pitch - (pitch - cellSize) + blockPad
}

func writeBlock(b *bytes.Buffer, x, y, h int, blk *block) {
	fmt.Fprintf(b, `<rect data-block="%s" x="%d" y="%d" width="%d" height="%d" rx="6" fill="none" stroke="%s"/>`+"\n",
		esc(blk.title), x, y, blk.w, h, border)
	fmt.Fprintf(b, `<text x="%d" y="%d" font-size="12" font-weight="700" fill="%s">%s</text>`+"\n",
		x+blockPad, y+blockTitleY, textMain, esc(blockLabel(blk)))
	for i, c := range blk.cells {
		cx, cy := x+blockPad+(i%blk.cols)*pitch, y+blockTitle+(i/blk.cols)*pitch
		fmt.Fprintf(b, `<rect x="%d" y="%d" width="%d" height="%d" rx="2" fill="%s"><title>%s</title></rect>`+"\n",
			cx, cy, cellSize, cellSize, fillFor(c.Status), esc(c.Test+" ("+string(c.Status)+")"))
	}
}

func fillFor(s Status) string {
	switch s {
	case Pass:
		return colorPass
	case Pending:
		return colorWait
	default:
		return colorFail
	}
}

func esc(s string) string {
	var b strings.Builder
	if err := xml.EscapeText(&b, []byte(s)); err != nil {
		// A strings.Builder never fails to write.
		panic(err)
	}
	return b.String()
}

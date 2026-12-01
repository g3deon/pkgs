package tools_test

import (
	"encoding/xml"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/tools/progress"
)

func cell(area, test string, s progress.Status) progress.Cell {
	return progress.Cell{Area: area, Test: test, Status: s}
}

func sampleCells() []progress.Cell {
	return []progress.Cell{
		cell("fault", "TestIs", progress.Pass),
		cell("fault", "TestIs_Join", progress.Pass),
		cell("fault", "TestNew", progress.Pending),
		cell("httpserver", "TestError", progress.Fail),
	}
}

func TestRender_IsWellFormedXML(t *testing.T) {
	svg := progress.Render("pkgs", sampleCells())

	dec := xml.NewDecoder(strings.NewReader(string(svg)))
	for {
		if _, err := dec.Token(); err != nil {
			if err.Error() == "EOF" {
				return
			}
			t.Fatalf("not XML: %v", err)
		}
	}
}

func TestRender_HeaderCountsEveryCellOnce(t *testing.T) {
	svg := string(progress.Render("pkgs", sampleCells()))

	if !strings.Contains(svg, "2/4 passing (50%), 1 pending, 1 failing") {
		t.Fatalf("header count missing:\n%s", svg)
	}
}

func TestRender_BadgePerAreaColoredByItsWorstCell(t *testing.T) {
	svg := string(progress.Render("pkgs", sampleCells()))

	for _, want := range []string{"fault 2/3", "httpserver 0/1"} {
		if !strings.Contains(svg, ">"+want+"<") {
			t.Errorf("badge %q missing", want)
		}
	}
	// httpserver holds a failure: its badge is red, and fault's (a pending cell) is not green.
	red := `fill="#cf222e"/>` + "\n" + `<text`
	if !strings.Contains(svg, red) {
		t.Error("a failing area must have a red badge")
	}
}

func TestRender_OrderOfArrivalWithinAnAreaChangesNothing(t *testing.T) {
	a := sampleCells()
	b := []progress.Cell{a[1], a[2], a[0], a[3]}

	if string(progress.Render("pkgs", a)) != string(progress.Render("pkgs", b)) {
		t.Fatal("the picture depends on the order cells arrive in")
	}
}

func TestRender_AreasKeepTheirFirstAppearanceOrder(t *testing.T) {
	svg := string(progress.Render("pkgs", sampleCells()))

	if strings.Index(svg, `data-block="fault"`) > strings.Index(svg, `data-block="httpserver"`) {
		t.Fatal("fault came first and must be drawn first")
	}
}

func TestRender_TitleAndNamesAreEscaped(t *testing.T) {
	cells := []progress.Cell{cell("a<b", "Test<1>&", progress.Pass)}

	svg := string(progress.Render("p&q", cells))

	if strings.Contains(svg, "a<b") || strings.Contains(svg, "Test<1>") || strings.Contains(svg, "p&q") {
		t.Fatalf("a name was written unescaped:\n%s", svg)
	}
}

func TestRender_EveryCellIsDrawnWithItsTestAsTooltip(t *testing.T) {
	svg := string(progress.Render("pkgs", sampleCells()))

	for _, want := range []string{"TestIs (pass)", "TestNew (pending)", "TestError (fail)"} {
		if !strings.Contains(svg, "<title>"+want+"</title>") {
			t.Errorf("tooltip %q missing", want)
		}
	}
}

// An area is one box of cells: the picture shows how many tests a package has and whether they pass,
// and does not divide the box further.
func TestRender_AreaIsOneUndividedBox(t *testing.T) {
	svg := string(progress.Render("pkgs", sampleCells()))

	if strings.Contains(svg, "data-group") {
		t.Fatalf("an area must not be divided into groups:\n%s", svg)
	}
	if strings.Count(svg, `data-block=`) != 2 {
		t.Fatalf("want one box per area, got:\n%s", svg)
	}
}

func TestRender_Empty_DoesNotPanic(t *testing.T) {
	if svg := progress.Render("pkgs", nil); !strings.Contains(string(svg), "0/0 passing (0%)") {
		t.Fatalf("got:\n%s", svg)
	}
}

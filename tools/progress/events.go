// Package progress turns the output of the suite (`go test -json`, one stream per module) into the
// picture the README shows: every test a cell, by package and by the subject it exercises.
package progress

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

type Status string

const (
	Pass    Status = "pass"
	Pending Status = "pending"
	Fail    Status = "fail"
)

// ErrNoTests is a package that ran no test: it did not build, has no test file, or its TestMain
// stopped it. A picture that left it out would look greener than the suite is.
var ErrNoTests = errors.New("a package ran no test; the suite did not build or did not run")

// Cell is one test function (its subtests are part of it).
type Cell struct {
	// Area is the package under test, as its test module is named; integration modules say so.
	Area   string
	Test   string
	Status Status
}

type testEvent struct {
	Action  string
	Package string
	Test    string
}

// ReadEvents reads the `go test -json` streams of one or many modules, one after another, and
// returns a cell per test function in the order the tests started.
func ReadEvents(r io.Reader) ([]Cell, error) {
	dec := json.NewDecoder(r)
	cells := []Cell{}
	index := map[string]int{} // package + test -> position in cells
	tests := map[string]int{} // package -> how many tests it ran
	var packages []string     // in the order they reported their own result

	for {
		var ev testEvent
		err := dec.Decode(&ev)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading go test -json: %w", err)
		}
		if ev.Package == "" {
			continue
		}
		if ev.Test == "" {
			switch ev.Action {
			case "pass", "fail", "skip":
				packages = append(packages, ev.Package)
			}
			continue
		}
		// A subtest's result belongs to the function that holds it.
		if strings.Contains(ev.Test, "/") {
			continue
		}
		key := ev.Package + "\x00" + ev.Test
		i, seen := index[key]
		if !seen {
			i = len(cells)
			index[key] = i
			cells = append(cells, Cell{
				Area:   areaOf(ev.Package),
				Test:   ev.Test,
				Status: Fail,
			})
			tests[ev.Package]++
		}
		switch ev.Action {
		case "pass":
			cells[i].Status = Pass
		case "skip":
			cells[i].Status = Pending
		case "fail":
			cells[i].Status = Fail
		}
	}

	for _, pkg := range packages {
		if tests[pkg] == 0 {
			return nil, fmt.Errorf("%s: %w", pkg, ErrNoTests)
		}
	}
	return cells, nil
}

// areaOf names a test package by its folder under tests/: tests/units/fault is "fault" and
// tests/integration/sqlite is "sqlite integration".
func areaOf(pkg string) string {
	_, rest, found := strings.Cut(pkg, "/tests/")
	if !found {
		return pkg
	}
	level, name, found := strings.Cut(rest, "/")
	if !found {
		return rest
	}
	if level == "units" {
		return name
	}
	return name + " " + level
}

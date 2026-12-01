package tools_test

import (
	"errors"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/tools/progress"
)

const (
	unitsFault = "go.g3deon.com/pkgs/tests/units/fault"
	unitsHTTP  = "go.g3deon.com/pkgs/tests/units/httpserver"
	integSQL   = "go.g3deon.com/pkgs/tests/integration/sqlite"
)

// stream builds the lines `go test -json` prints; an empty test is a package event.
func stream(events ...[3]string) string {
	var b strings.Builder
	for _, e := range events {
		b.WriteString(`{"Action":"` + e[0] + `","Package":"` + e[1] + `"`)
		if e[2] != "" {
			b.WriteString(`,"Test":"` + e[2] + `"`)
		}
		b.WriteString("}\n")
	}
	return b.String()
}

func TestReadEvents_TopLevelTestsOnly_OneCellEach(t *testing.T) {
	in := stream(
		[3]string{"run", unitsFault, "TestIs"},
		[3]string{"run", unitsFault, "TestIs/a_kind"},
		[3]string{"pass", unitsFault, "TestIs/a_kind"},
		[3]string{"pass", unitsFault, "TestIs"},
		[3]string{"pass", unitsFault, ""},
	)

	cells, err := progress.ReadEvents(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(cells) != 1 || cells[0].Test != "TestIs" || cells[0].Status != progress.Pass {
		t.Fatalf("got %+v, want one passing TestIs", cells)
	}
}

func TestReadEvents_Statuses(t *testing.T) {
	in := stream(
		[3]string{"pass", unitsFault, "TestA"},
		[3]string{"skip", unitsFault, "TestB"},
		[3]string{"fail", unitsFault, "TestC"},
		[3]string{"fail", unitsFault, ""},
	)

	cells, err := progress.ReadEvents(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	want := []progress.Status{progress.Pass, progress.Pending, progress.Fail}
	for i, w := range want {
		if cells[i].Status != w {
			t.Errorf("cell %d (%s): got %s, want %s", i, cells[i].Test, cells[i].Status, w)
		}
	}
}

func TestReadEvents_AreaIsTheTestModulesFolder(t *testing.T) {
	tests := []struct {
		name        string
		givePackage string
		giveTest    string
		wantArea    string
	}{
		{"a unit test", unitsFault, "TestIs_InsideJoin_Matches", "fault"},
		{"an integration test", integSQL, "TestOpen_File", "sqlite integration"},
		{"an example", unitsFault, "Example_wrap", "fault"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := stream(
				[3]string{"pass", tt.givePackage, tt.giveTest},
				[3]string{"pass", tt.givePackage, ""},
			)
			cells, err := progress.ReadEvents(strings.NewReader(in))
			if err != nil {
				t.Fatal(err)
			}
			if cells[0].Area != tt.wantArea {
				t.Errorf("got area %q, want %q", cells[0].Area, tt.wantArea)
			}
		})
	}
}

func TestReadEvents_PackageWithNoTest_IsAnError(t *testing.T) {
	tests := []struct {
		name string
		give string
	}{
		{"failed to build", stream([3]string{"fail", unitsFault, ""})},
		{"no test files", stream([3]string{"skip", unitsFault, ""})},
		{"one package silent among others", stream(
			[3]string{"pass", unitsFault, "TestA"},
			[3]string{"pass", unitsFault, ""},
			[3]string{"fail", unitsHTTP, ""},
		)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := progress.ReadEvents(strings.NewReader(tt.give))
			if !errors.Is(err, progress.ErrNoTests) {
				t.Fatalf("got %v, want ErrNoTests", err)
			}
		})
	}
}

func TestReadEvents_BadJSON_Fails(t *testing.T) {
	if _, err := progress.ReadEvents(strings.NewReader("not json")); err == nil {
		t.Fatal("want an error")
	}
}

func TestReadEvents_KeepsTheOrderTestsStarted(t *testing.T) {
	in := stream(
		[3]string{"pass", unitsHTTP, "TestB"},
		[3]string{"pass", unitsFault, "TestA"},
		[3]string{"pass", unitsHTTP, ""},
		[3]string{"pass", unitsFault, ""},
	)

	cells, err := progress.ReadEvents(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if cells[0].Area != "httpserver" || cells[1].Area != "fault" {
		t.Fatalf("got %+v, want httpserver first", cells)
	}
}

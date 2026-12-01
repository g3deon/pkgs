package tools_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/tools/benchtable"
)

func runBenchtable(t *testing.T, in string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err = benchtable.Command(args, strings.NewReader(in), &out, &errOut)
	return out.String(), errOut.String(), err
}

func goodBench() string {
	return benchBlock("fault", benchLine("Is", "412", "0", "0"))
}

func TestBenchtableCommand_PrintsTheTable(t *testing.T) {
	out, errOut, err := runBenchtable(t, goodBench(), "-go", "go1.26.0", "-date", "2026-11-30")
	if err != nil {
		t.Fatal(err)
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want nothing", errOut)
	}
	for _, want := range []string{"go1.26.0, 2026-11-30, median of 1 runs.", "<b>fault</b>", "| `Is` | 412 ns | 0 B | 0 |"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestBenchtableCommand_FailingInput_PrintsNothingAndSaysWhy(t *testing.T) {
	in := goodBench() + "FAIL\t" + benchRoot + "bad [build failed]\n"

	out, _, err := runBenchtable(t, in, "-go", "go1.26.0", "-date", "2026-11-30")

	if !errors.Is(err, benchtable.ErrFailed) || !strings.Contains(err.Error(), "bad") {
		t.Fatalf("got %v, want ErrFailed naming the package (main prints it on stderr)", err)
	}
	if out != "" {
		t.Errorf("stdout must stay empty so the README is not touched, got %q", out)
	}
}

func TestBenchtableCommand_NoBenchmarks_IsAnError(t *testing.T) {
	out, _, err := runBenchtable(t, "", "-go", "go1.26.0", "-date", "2026-11-30")

	if !errors.Is(err, benchtable.ErrNoBenchmarks) || out != "" {
		t.Fatalf("got %v and %q, want ErrNoBenchmarks and nothing", err, out)
	}
}

func TestBenchtableCommand_GoAndDateAreRequired(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"neither", nil},
		{"no date", []string{"-go", "go1.26.0"}},
		{"no go version", []string{"-date", "2026-11-30"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, _, err := runBenchtable(t, goodBench(), tt.args...)

			if err == nil || out != "" {
				t.Fatalf("got %v and %q, want an error and nothing", err, out)
			}
		})
	}
}

func TestBenchtableCommand_UnknownFlag_Fails(t *testing.T) {
	if _, _, err := runBenchtable(t, goodBench(), "-nope"); err == nil {
		t.Fatal("want an error")
	}
}

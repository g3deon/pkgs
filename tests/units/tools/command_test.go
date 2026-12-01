package tools_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/tools/progress"
)

func run(t *testing.T, in string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errOut bytes.Buffer
	err = progress.Command(args, strings.NewReader(in), &out, &errOut)
	return out.String(), errOut.String(), err
}

func passing() string {
	return stream(
		[3]string{"pass", unitsFault, "TestIs"},
		[3]string{"pass", unitsFault, ""},
	)
}

func TestCommand_DrawsToStdout(t *testing.T) {
	out, _, err := run(t, passing())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "1/1 passing") {
		t.Fatalf("picture lacks the count:\n%s", out)
	}
}

func TestCommand_NoTests_IsAnError(t *testing.T) {
	_, _, err := run(t, "")
	if !errors.Is(err, progress.ErrNoTests) {
		t.Fatalf("got %v, want ErrNoTests", err)
	}
}

func TestCommand_FailingTest_DrawsThePictureAndFails(t *testing.T) {
	in := stream(
		[3]string{"fail", unitsFault, "TestIs"},
		[3]string{"fail", unitsFault, ""},
	)

	out, errOut, err := run(t, in)

	if err == nil {
		t.Fatal("a red cell must fail the command")
	}
	if !strings.Contains(out, "0/1 passing") {
		t.Errorf("the picture must still be drawn:\n%s", out)
	}
	if !strings.Contains(errOut, "FAIL fault TestIs") {
		t.Errorf("the red cell must be named on stderr, got %q", errOut)
	}
}

func TestCommand_Check(t *testing.T) {
	dir := t.TempDir()
	drawn, _, err := run(t, passing())
	if err != nil {
		t.Fatal(err)
	}
	same := filepath.Join(dir, "same.svg")
	stale := filepath.Join(dir, "stale.svg")
	for path, content := range map[string]string{same: drawn, stale: "<svg>old</svg>"} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name    string
		give    string
		wantErr bool
	}{
		{"the picture on disk matches", same, false},
		{"the picture on disk is stale", stale, true},
		{"there is no picture on disk", filepath.Join(dir, "absent.svg"), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, _, err := run(t, passing(), "-check", tt.give)
			if (err != nil) != tt.wantErr {
				t.Errorf("got %v, wantErr %v", err, tt.wantErr)
			}
			if out != "" {
				t.Errorf("-check prints nothing, got %q", out)
			}
		})
	}
}

func TestCommand_UnknownFlag_Fails(t *testing.T) {
	if _, _, err := run(t, passing(), "-nope"); err == nil {
		t.Fatal("want an error")
	}
}

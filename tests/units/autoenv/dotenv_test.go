package autoenv_test

import (
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"go.g3deon.com/pkgs/autoenv"
	"go.g3deon.com/pkgs/fault"
)

func writeEnvFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), ".env")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReadFile_Lines(t *testing.T) {
	t.Parallel()
	path := writeEnvFile(t, "# comment\n\nexport A=1\nB = 'two words' # note\nC=\"x # y\"\nD=\nE=first\nE=second\nF=a=b\n")

	got, err := autoenv.ReadFile(path)

	if err != nil {
		t.Fatalf("ReadFile() = %v", err)
	}
	want := map[string]string{"A": "1", "B": "two words", "C": "x # y", "D": "", "E": "second", "F": "a=b"}
	if !maps.Equal(got, want) {
		t.Errorf("ReadFile() = %q, want %q", got, want)
	}
}

func TestReadFile_Values(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		giveContent string
		want        map[string]string
	}{
		{"a hash inside a value", "PASSWORD=abc#123\r\nUSER=u\r\n", map[string]string{"PASSWORD": "abc#123", "USER": "u"}},
		{"a hash after a tab", "A=x\t# note", map[string]string{"A": "x"}},
		{"a comment right after the equal sign", "A= # note", map[string]string{"A": ""}},
		{"a hash first in a value", "A=#x", map[string]string{"A": "#x"}},
		{"no final newline", "A=1", map[string]string{"A": "1"}},
		{"spaces around the value", "A=  x y \t\n", map[string]string{"A": "x y"}},
		{"quotes kept inside quotes", "A=\"it's\"\nB='say \"hi\"'", map[string]string{"A": "it's", "B": `say "hi"`}},
		{"a quote inside an unquoted value", "A=it's", map[string]string{"A": "it's"}},
		{"spaces inside quotes", "A=' x '", map[string]string{"A": " x "}},
		{"a comment after a closing quote", "A=\"x\"   # note", map[string]string{"A": "x"}},
		{"a key that starts like export", "exportA=1\nexport=2", map[string]string{"exportA": "1", "export": "2"}},
		{"export after a tab", "export\tA=1", map[string]string{"A": "1"}},
		{"an empty file", "", map[string]string{}},
		{"only comments and blanks", "# x\n   \n\t# y\r\n", map[string]string{}},
		{"a byte order mark before line 1", "\ufeffA=1\nB=2", map[string]string{"A": "1", "B": "2"}},
		{"a byte order mark before a comment", "\ufeff# x\nA=1", map[string]string{"A": "1"}},
		{"escapes in double quotes stay as written", `A="x\ny"`, map[string]string{"A": `x\ny`}},
		{"an indented comment", "  # x\nA=1", map[string]string{"A": "1"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeEnvFile(t, tt.giveContent)

			got, err := autoenv.ReadFile(path)

			if err != nil {
				t.Fatalf("ReadFile() = %v", err)
			}
			if got == nil || !maps.Equal(got, tt.want) {
				t.Errorf("ReadFile() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestReadFile_Missing_EmptyNoError(t *testing.T) {
	t.Parallel()

	got, err := autoenv.ReadFile(filepath.Join(t.TempDir(), "absent.env"))

	if err != nil {
		t.Fatalf("ReadFile() = %v, want nil", err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("ReadFile() = %#v, want an empty non-nil map", got)
	}
}

func TestReadFile_Directory_Unreadable(t *testing.T) {
	t.Parallel()
	path := t.TempDir()

	_, err := autoenv.ReadFile(path)

	if !fault.Is(err, autoenv.ErrUnreadableFile) {
		t.Fatalf("ReadFile() = %v, want ErrUnreadableFile", err)
	}
	if want := "91507 Cannot read the variables file path=" + path; !strings.HasPrefix(err.Error(), want) {
		t.Errorf("ReadFile().Error() = %q, want it to start with %q", err.Error(), want)
	}
}

func TestReadFile_InvalidLines(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		giveContent string
	}{
		{"no equal sign", "just words"},
		{"an empty key", "=value"},
		{"a key that starts with a digit", "1KEY=x"},
		{"a dash in a key", "MY-KEY=x"},
		{"an unclosed double quote", `A="unclosed`},
		{"an unclosed single quote", `A='unclosed`},
		{"text after a closing quote", `A="x" trailing`},
		{"a hash glued to a closing quote", `A="x"#note`},
		{"export alone", "export"},
		{"a space in a key", "MY KEY=x"},
		{"export with nothing after", "export "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := writeEnvFile(t, "OK=1\n"+tt.giveContent+"\n")

			got, err := autoenv.ReadFile(path)

			if !fault.Is(err, autoenv.ErrInvalidFile) {
				t.Fatalf("ReadFile() = %v, want ErrInvalidFile", err)
			}
			if want := "91508 A line of the variables file is not a variable path=" + path + " line=2"; err.Error() != want {
				t.Errorf("ReadFile().Error() = %q, want %q", err.Error(), want)
			}
			// The path holds the subtest's name, which may hold the same word.
			if strings.Contains(strings.ReplaceAll(err.Error(), path, ""), strings.TrimSpace(tt.giveContent)) {
				t.Errorf("ReadFile().Error() = %q holds the line's text", err.Error())
			}
			if got != nil {
				t.Errorf("ReadFile() = %q with an error, want nil", got)
			}
		})
	}
}

// A line that is refused may be a secret pasted on two lines: the error holds a path and a number,
// whatever the line says.
func TestReadFile_InvalidLine_NeverShowsAValue(t *testing.T) {
	t.Parallel()
	const secret = "s3cr3t-token-value"
	path := writeEnvFile(t, "TOKEN="+secret+"\r\nA=\"unclosed "+secret+"\n")

	_, err := autoenv.ReadFile(path)

	if !fault.Is(err, autoenv.ErrInvalidFile) {
		t.Fatalf("ReadFile() = %v, want ErrInvalidFile", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("ReadFile().Error() = %q holds a value", err.Error())
	}
	if want := "91508 A line of the variables file is not a variable path=" + path + " line=2"; err.Error() != want {
		t.Errorf("ReadFile().Error() = %q, want %q", err.Error(), want)
	}
}

func TestReadFile_LineNumbersCountEveryLine(t *testing.T) {
	t.Parallel()
	path := writeEnvFile(t, "# one\n\nA=1\r\n\nbad line\n")

	_, err := autoenv.ReadFile(path)

	if want := "91508 A line of the variables file is not a variable path=" + path + " line=" + strconv.Itoa(5); !fault.Is(err, autoenv.ErrInvalidFile) || err.Error() != want {
		t.Errorf("ReadFile() = %v, want %q", err, want)
	}
}

func TestReadFile_IntoLoad(t *testing.T) {
	t.Parallel()
	vars, err := autoenv.ReadFile(writeEnvFile(t, "APP_ENV=production\nDATABASE_URL=u\n"))
	if err != nil {
		t.Fatalf("ReadFile() = %v", err)
	}
	var cfg struct {
		Stage string `env:"APP_ENV"`
		URL   string `env:"DATABASE_URL"`
	}

	err = autoenv.Load(&cfg,
		autoenv.WithEnvironment(map[string]string{"APP_ENV": "test"}),
		autoenv.WithVariables(vars))

	if err != nil {
		t.Fatalf("Load() = %v", err)
	}
	if cfg.Stage != "test" || cfg.URL != "u" {
		t.Errorf("Stage, URL = %q, %q, want test, u: the file is below the environment", cfg.Stage, cfg.URL)
	}
}

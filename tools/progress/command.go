package progress

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// Check compares the picture the tests draw with the one on disk.
func Check(want []byte, path string) error {
	onDisk, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%w; run `just progress`", err)
	}
	if !bytes.Equal(onDisk, want) {
		return fmt.Errorf("%s is out of date; run `just progress` and commit it", path)
	}
	return nil
}

// Command is the whole of cmd/progress, so its guarantees can be tested.
func Command(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("progress", flag.ContinueOnError)
	fs.SetOutput(stderr)
	title := fs.String("title", "pkgs", "name drawn at the top of the picture")
	checkPath := fs.String("check", "", "path of the picture to compare with instead of printing")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cells, err := ReadEvents(stdin)
	if err != nil {
		return err
	}
	if len(cells) == 0 {
		return ErrNoTests
	}

	// A red cell is drawn and still fails the command: the picture shows what broke, and a
	// picture that matches is not a suite that passes.
	var failing []string
	for _, c := range cells {
		if c.Status == Fail {
			fmt.Fprintf(stderr, "FAIL %s %s\n", c.Area, c.Test)
			failing = append(failing, c.Area+" "+c.Test)
		}
	}
	svg := Render(*title, cells)
	var picErr error
	if *checkPath != "" {
		picErr = Check(svg, *checkPath)
	} else if _, err := stdout.Write(svg); err != nil {
		picErr = err
	}
	var redErr error
	if len(failing) > 0 {
		redErr = fmt.Errorf("%d failing: %s", len(failing), strings.Join(failing, ", "))
	}
	return errors.Join(picErr, redErr)
}

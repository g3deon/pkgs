package benchtable

import (
	"errors"
	"flag"
	"io"
)

// Command is the whole of cmd/benchtable, so its guarantees can be tested. Nothing reaches stdout
// unless the whole input is good: the recipe that splices the table into the README relies on it.
func Command(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("benchtable", flag.ContinueOnError)
	fs.SetOutput(stderr)
	goVersion := fs.String("go", "", "Go version the benchmarks ran with, as `go env GOVERSION` prints it")
	date := fs.String("date", "", "date of the run, as YYYY-MM-DD")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *goVersion == "" || *date == "" {
		return errors.New("-go and -date are required")
	}

	rep, err := Read(stdin)
	if err != nil {
		return err
	}
	_, err = stdout.Write(Render(rep, *goVersion, *date))
	return err
}

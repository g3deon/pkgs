// Command currencytable writes currency/table.go from the two ISO 4217 lists SIX Group publishes.
//
//	currencytable -one list-one.xml -three list-three.xml [-previous table.go] [-allow ANG,XYZ] [-out table.go]
//
// With -previous (normally the same path as -out) it refuses an update that leaves a numeric code
// unassigned, gives it to another code or drops a constant, unless the code is in -allow. It writes
// -out only when it succeeds; without -out it prints to stdout.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"go.g3deon.com/pkgs/tools/currencytable"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "currencytable:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("currencytable", flag.ContinueOnError)
	var (
		onePath      = flags.String("one", "", "ISO 4217 list one (current currencies), an XML file")
		threePath    = flags.String("three", "", "ISO 4217 list three (historic currencies), an XML file")
		previousPath = flags.String("previous", "", "the table.go being replaced; read when the file exists")
		allow        = flags.String("allow", "", "comma-separated codes the update may drop or reassign")
		outPath      = flags.String("out", "", "where to write the table (default: stdout)")
	)
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *onePath == "" || *threePath == "" {
		return errors.New("-one and -three are required")
	}

	one, err := os.Open(*onePath)
	if err != nil {
		return err
	}
	defer one.Close()
	three, err := os.Open(*threePath)
	if err != nil {
		return err
	}
	defer three.Close()

	var previous []byte
	if *previousPath != "" {
		previous, err = readIfExists(*previousPath)
		if err != nil {
			return err
		}
	}

	var allowed []string
	for _, code := range strings.Split(*allow, ",") {
		if code = strings.TrimSpace(code); code != "" {
			allowed = append(allowed, code)
		}
	}

	out, err := currencytable.Generate(one, three, previous, allowed)
	if err != nil {
		return err
	}
	if *outPath == "" {
		_, err = os.Stdout.Write(out)
		return err
	}
	return os.WriteFile(*outPath, out, 0o644)
}

// readIfExists returns nil, with no error, for a file that is not there: the first generation.
func readIfExists(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return b, err
}

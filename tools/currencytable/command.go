package currencytable

import (
	"errors"
	"flag"
	"io"
	"io/fs"
	"os"
	"strings"
)

// Command is the whole of cmd/currencytable, so its guarantees can be tested:
//
//	currencytable -one list-one.xml -three list-three.xml [-previous table.go] [-allow ANG,XYZ] [-out table.go]
//
// A -previous file that does not exist is the first generation. The table goes to -out, or to
// stdout without it, and only when Generate succeeds: a refusal leaves -out as it was.
func Command(args []string, stdout, stderr io.Writer) error {
	flags := flag.NewFlagSet("currencytable", flag.ContinueOnError)
	flags.SetOutput(stderr)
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

	out, err := Generate(one, three, previous, allowed)
	if err != nil {
		return err
	}
	if *outPath == "" {
		_, err = stdout.Write(out)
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

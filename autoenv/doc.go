// Package autoenv fills a struct with a program's settings and refuses the ones that are missing
// or wrong, naming the setting and where it came from, never its value.
//
// Each field is named by its env tag, which is the variable's whole name, or else derived from its
// json tag or its Go name in SNAKE_CASE (HTTPServer is HTTP_SERVER), joined to its parents' names
// and to the WithPrefix prefix. For each field the first non-empty value wins, from these layers:
//
//  1. the environment: the process's, or the map WithEnvironment gives instead;
//  2. the maps given with WithVariables, a later map winning over an earlier one;
//  3. the field's default tag.
//
// An empty value counts as unset in every layer, and a field no layer gives keeps the value it
// had. A field is a string, a bool, an integer, a float, a time.Duration, a type whose pointer
// implements encoding.TextUnmarshaler, a slice of these (comma-separated) or a pointer to one; any
// other type on a field that has a variable, a []byte included, is refused by every Load. The tags
// required:"true" and options:"a,b" refuse a missing value and one outside the list. No global
// state is read or written, so Load can run in parallel.
//
//	var cfg struct {
//		Port     string `default:"8080"`
//		Database struct {
//			Host string `env:"DB_HOST"`
//		}
//	}
//	err := autoenv.Load(&cfg, autoenv.WithPrefix("app"))
//	// reads APP_PORT and DB_HOST
//
// Every failure is a fault of module 915 (see docs/ERRORS.md in the repository); fault.Is finds it.
package autoenv

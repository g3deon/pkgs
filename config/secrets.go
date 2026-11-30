package config

import (
	"encoding"
	"reflect"
	"strings"
	"unicode"

	"go.g3deon.com/pkgs/encryption"
	"go.g3deon.com/pkgs/fault"
)

// Purpose is what a sealed setting is bound to, so its text opens only under the key it was sealed
// for: seal a value for the setting at key with Purpose(key), as the stage file's loader opens it.
//
// key is the path of the setting from the stage file's root, made of the file's YAML keys (not Go
// field names, not variable names) joined by ".": database.url for "database:\n  url: enc:...".
// No key contains a "." (a dotted key is refused when the file is read), so the path is
// unambiguous. A list item takes its list's path: http.origins for every item of
// "http:\n  origins: [...]". A mapping inside a list takes the list's path and then its own keys,
// with no index: "a: [{b: enc:...}]" is a.b. The path does not depend on LoadPart, the service,
// the stage or the directory, so a tool that seals a file's value needs only the file and the key.
// It must call Purpose instead of copying the rule.
func Purpose(key string) string { return "config:" + key }

// trimInvisible removes what a person cannot see from both ends of a text: spaces, control
// characters and format characters such as U+FEFF and U+200B. Both sides of the sealed-text rule use
// it, so no prefix hides a seal from the check that opens it, nor from the one that refuses it
// anywhere else.
func trimInvisible(s string) string {
	return strings.TrimFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
}

// sealedText answers the trimmed text and whether it is a sealed one.
func sealedText(s string) (string, bool) {
	text := trimInvisible(s)
	return text, encryption.IsSealed(text)
}

// sealedValue is a scalar of the stage file that holds a sealed text. text is trimmed already, and
// replace puts the opened plaintext where the scalar sits.
type sealedValue struct {
	key     string
	line    int
	text    string
	replace func(plaintext string)
}

// readKeyring answers nil when no keyring is set, which is not a failure until a value is sealed.
// The keyring is read from the environment only: a key in a file would sit next to what it opens.
// A set keyring is parsed even when nothing is sealed, so a broken one fails at once and not on
// the day a sealed value is added.
func readKeyring(variable string, environment, dotenv map[string]string, dotenvPath string) (*encryption.Keyring, error) {
	if dotenv[variable] != "" {
		return nil, fault.New(ErrKeysInFile, "variable", variable, "path", dotenvPath)
	}
	keys := environment[variable]
	if keys == "" {
		return nil, nil
	}
	ring, err := encryption.NewKeyring(keys)
	if err != nil {
		return nil, fault.Wrap(err, ErrInvalidKeys, "variable", variable)
	}
	return ring, nil
}

// openSealed opens the values in order, so the first failure is the one earliest in the file.
func openSealed(ring *encryption.Keyring, variable, file string, sealed []sealedValue) error {
	for _, s := range sealed {
		if ring == nil {
			return fault.New(ErrNoKeys, "variable", variable, "key", s.key, "line", s.line)
		}
		plaintext, err := ring.Open(s.text, Purpose(s.key))
		if err != nil {
			return fault.Wrap(err, ErrOpen, "path", file, "key", s.key, "line", s.line)
		}
		s.replace(plaintext)
	}
	return nil
}

// inSection keeps the values at or under a top-level section, which is all LoadPart opens.
func inSection(sealed []sealedValue, section string) []sealedValue {
	var kept []sealedValue
	for _, s := range sealed {
		if s.key == section || strings.HasPrefix(s.key, section+".") {
			kept = append(kept, s)
		}
	}
	return kept
}

var textUnmarshaler = reflect.TypeFor[encoding.TextUnmarshaler]()

// sealedField walks a filled value and answers the Go path of the first string that holds a sealed
// text, or "". Nothing outside the stage file opens a sealed text, so a field must never keep one.
// A string kind is checked even when its type reads itself from text, but a struct that does is
// opaque: what it kept is unexported, and reaching it would mean reading the standard library's
// internals (time.Time, netip.Addr).
//
// A field autoenv never fills (env:"-", json:"-" without an env tag, unexported) is skipped: what it
// holds was put there by the program, not read. visited holds the pointers followed, so a value
// that points back to itself ends the walk instead of the program.
func sealedField(v reflect.Value, path string, visited map[uintptr]bool) string {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() || visited[v.Pointer()] {
			return ""
		}
		visited[v.Pointer()] = true
		return sealedField(v.Elem(), path, visited)
	case reflect.String:
		if _, sealed := sealedText(v.String()); sealed {
			return path
		}
	case reflect.Slice:
		if v.Type().Elem().Kind() != reflect.String {
			return ""
		}
		for i := range v.Len() {
			if _, sealed := sealedText(v.Index(i).String()); sealed {
				return path
			}
		}
	case reflect.Struct:
		if reflect.PointerTo(v.Type()).Implements(textUnmarshaler) {
			return ""
		}
		for i := range v.NumField() {
			field := v.Type().Field(i)
			if skippedByAutoenv(field) {
				continue
			}
			name := field.Name
			if path != "" {
				name = path + "." + name
			}
			if found := sealedField(v.Field(i), name, visited); found != "" {
				return found
			}
		}
	}
	return ""
}

// skippedByAutoenv mirrors the fields autoenv does not read: a dash in the env tag (or in the json
// tag when there is no env tag), and an unexported field other than an embedded struct, which it
// walks for its exported fields.
func skippedByAutoenv(field reflect.StructField) bool {
	envTag := field.Tag.Get("env")
	if envTag == "-" || envTag == "" && field.Tag.Get("json") == "-" {
		return true
	}
	return !field.IsExported() && !(field.Anonymous && field.Type.Kind() == reflect.Struct)
}

// refuseSealed is step 10: autoenv has filled the target, and a sealed text in it came from the
// environment, .env or a default tag, where nothing opens it.
func refuseSealed(target any) error {
	if field := sealedField(reflect.ValueOf(target), "", map[uintptr]bool{}); field != "" {
		return fault.New(ErrSealedOutsideFile, "field", field)
	}
	return nil
}

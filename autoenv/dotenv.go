package autoenv

import (
	"errors"
	"io/fs"
	"os"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// ReadFile returns the variables of the .env file at path, without touching the process
// environment: pass them to Load with WithVariables. A missing file is an empty map and no error,
// since production has none.
//
// A line is blank, a comment (# first), or KEY=value, optionally after "export ". Spaces around
// the key and the value are trimmed; a value in matching '...' or "..." is taken as it is, without
// the quotes and without reading escapes (A="x\ny" is a backslash and an n, unlike godotenv and
// Docker); a # that follows a space or a tab, outside quotes, starts a comment. A key is
// [A-Za-z_][A-Za-z0-9_]*. A later line wins over an earlier one with the same key. Any other line is
// refused with its number: neither it nor any value is in the error, since a file holds secrets.
func ReadFile(path string) (map[string]string, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, fault.Wrap(err, ErrUnreadableFile, "path", path)
	}

	variables := map[string]string{}
	number := 0
	// Editors on Windows put a byte order mark first, which would make line 1's key invalid.
	text := strings.TrimPrefix(string(content), "\ufeff")
	for line := range strings.SplitSeq(text, "\n") {
		number++
		key, value, ok, blank := parseLine(line)
		if blank {
			continue
		}
		if !ok {
			return nil, fault.New(ErrInvalidFile, "path", path, "line", number)
		}
		variables[key] = value
	}
	return variables, nil
}

// parseLine reads one line. blank is true for an empty line or a comment; ok is false for a line
// that is not a variable.
func parseLine(line string) (key, value string, ok, blank bool) {
	line = strings.Trim(strings.TrimSuffix(line, "\r"), " \t")
	if line == "" || line[0] == '#' {
		return "", "", false, true
	}
	if rest, found := strings.CutPrefix(line, "export"); found && rest != "" && (rest[0] == ' ' || rest[0] == '\t') {
		line = strings.Trim(rest, " \t")
	}
	name, raw, found := strings.Cut(line, "=")
	if key = strings.Trim(name, " \t"); !found || !isKey(key) {
		return "", "", false, false
	}
	value, ok = parseValue(raw)
	return key, value, ok, false
}

// parseValue reads what follows the equal sign. Quotes hold a value verbatim, so a # inside is
// not a comment and nothing but a comment may follow the closing quote.
func parseValue(raw string) (string, bool) {
	trimmed := strings.TrimLeft(raw, " \t")
	if trimmed != "" && (trimmed[0] == '"' || trimmed[0] == '\'') {
		value, rest, closed := strings.Cut(trimmed[1:], trimmed[:1])
		if !closed {
			return "", false
		}
		if after := strings.TrimLeft(rest, " \t"); after != "" && (len(after) == len(rest) || after[0] != '#') {
			return "", false
		}
		return value, true
	}
	// A # right after the equal sign is part of the value (A=#x); after a space it is a comment.
	for i := 1; i < len(raw); i++ {
		if raw[i] == '#' && (raw[i-1] == ' ' || raw[i-1] == '\t') {
			raw = raw[:i]
			break
		}
	}
	return strings.Trim(raw, " \t"), true
}

func isKey(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		if !letter && (i == 0 || c < '0' || c > '9') {
			return false
		}
	}
	return true
}

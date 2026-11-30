package config

import (
	"bytes"
	"io"
	"strconv"
	"strings"

	"go.g3deon.com/pkgs/fault"
	"go.yaml.in/yaml/v3"
)

// document is a stage file as autoenv takes it. lines holds the line of each top-level key's value,
// for the faults that point at a section.
type document struct {
	values map[string]any
	lines  map[string]int
}

// parseFile decodes a stage file through a yaml.Node tree and not into a map, because the decoder
// converts text (1.10 becomes the float 1.1, 0755 the integer 493) and a string setting must read
// exactly what the file says. Its errors quote the content, so none is ever wrapped or named: only
// the line number of a syntax error is read.
func parseFile(path string, content []byte) (document, error) {
	var root yaml.Node
	err := yaml.NewDecoder(bytes.NewReader(content)).Decode(&root)
	if err == io.EOF {
		return emptyDocument(), nil
	}
	if err != nil {
		return document{}, invalidFile(path, "syntax", "", syntaxLine(err))
	}

	node := root.Content[0]
	if isNull(node) {
		return emptyDocument(), nil
	}
	if node.Kind != yaml.MappingNode {
		return document{}, invalidFile(path, "not a mapping", "", node.Line)
	}

	values := convertMapping(node)
	lines := make(map[string]int, len(values))
	for i := 0; i < len(node.Content); i += 2 {
		lines[node.Content[i].Value] = node.Content[i+1].Line
	}
	return document{values: values, lines: lines}, nil
}

func emptyDocument() document {
	return document{values: map[string]any{}, lines: map[string]int{}}
}

// invalidFile pairs path, reason, then key and line only when known.
func invalidFile(path, reason, key string, line int) error {
	args := []any{"path", path, "reason", reason}
	if key != "" {
		args = append(args, "key", key)
	}
	if line != 0 {
		args = append(args, "line", line)
	}
	return fault.New(ErrInvalidFile, args...)
}

// syntaxLine reads the number of a leading "yaml: line N:" and nothing else of the message.
func syntaxLine(err error) int {
	rest, ok := strings.CutPrefix(err.Error(), "yaml: line ")
	if !ok {
		return 0
	}
	digits, _, ok := strings.Cut(rest, ":")
	if !ok {
		return 0
	}
	line, convErr := strconv.Atoi(digits)
	if convErr != nil {
		return 0
	}
	return line
}

// isNull is decided by the resolved tag, so a quoted "null" or "~" stays text.
func isNull(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.ShortTag() == "!!null"
}

func convert(node *yaml.Node) any {
	switch node.Kind {
	case yaml.ScalarNode:
		if isNull(node) {
			return nil
		}
		return node.Value
	case yaml.SequenceNode:
		items := make([]any, len(node.Content))
		for i, item := range node.Content {
			items[i] = convert(item)
		}
		return items
	case yaml.MappingNode:
		return convertMapping(node)
	}
	// An alias is not followed: whatever it points at is not read as a setting.
	return nil
}

func convertMapping(node *yaml.Node) map[string]any {
	values := make(map[string]any, len(node.Content)/2)
	for i := 0; i < len(node.Content); i += 2 {
		values[node.Content[i].Value] = convert(node.Content[i+1])
	}
	return values
}

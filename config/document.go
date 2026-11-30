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
	decoder := yaml.NewDecoder(bytes.NewReader(content))
	var root yaml.Node
	err := decoder.Decode(&root)
	if err == io.EOF {
		return emptyDocument(), nil
	}
	if err != nil {
		return document{}, invalidFile(path, "syntax", "", syntaxLine(err))
	}

	// A second document is looked for before the first is converted, so a stray "---" is reported
	// as that and not as whatever the first document's keys turn out to be.
	var next yaml.Node
	switch err := decoder.Decode(&next); {
	case err == io.EOF:
	case err != nil:
		return document{}, invalidFile(path, "syntax", "", syntaxLine(err))
	default:
		return document{}, invalidFile(path, "several documents", "", next.Line)
	}

	node := root.Content[0]
	converted, err := convert(path, node, "")
	if err != nil {
		return document{}, err
	}
	if converted == nil {
		return emptyDocument(), nil
	}
	values, ok := converted.(map[string]any)
	if !ok {
		return document{}, invalidFile(path, "not a mapping", "", node.Line)
	}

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

// supportedTags are the tags a setting may carry: what a settings file holds and nothing a decoder
// could turn into code or binary data.
var supportedTags = map[string]bool{
	"!!str": true, "!!int": true, "!!float": true, "!!bool": true, "!!null": true,
	"!!timestamp": true, "!!map": true, "!!seq": true,
}

// convert turns a node into what autoenv takes, refusing as it goes, in document order. path is the
// dotted path of the node (empty for the root); a refusal names it, and never a key that is not
// valid or a scalar's text, since either may be a secret pasted into the file.
func convert(file string, node *yaml.Node, path string) (any, error) {
	// An alias is refused before its tag is read, since ShortTag would answer with its target's.
	if node.Kind == yaml.AliasNode {
		return nil, invalidFile(file, "alias", path, node.Line)
	}
	if !supportedTags[node.ShortTag()] {
		return nil, invalidFile(file, "unsupported tag", path, node.Line)
	}

	switch node.Kind {
	case yaml.ScalarNode:
		if isNull(node) {
			return nil, nil
		}
		return node.Value, nil
	case yaml.SequenceNode:
		items := make([]any, len(node.Content))
		for i, item := range node.Content {
			// An item has no key of its own: a refusal names the list.
			value, err := convert(file, item, path)
			if err != nil {
				return nil, err
			}
			items[i] = value
		}
		return items, nil
	case yaml.MappingNode:
		return convertMapping(file, node, path)
	}
	return nil, invalidFile(file, "unsupported tag", path, node.Line)
}

func convertMapping(file string, node *yaml.Node, path string) (map[string]any, error) {
	values := make(map[string]any, len(node.Content)/2)
	for i := 0; i < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if !validKey(key) {
			return nil, invalidFile(file, "invalid key", path, key.Line)
		}
		child := key.Value
		if path != "" {
			child = path + "." + key.Value
		}
		if _, dup := values[key.Value]; dup {
			return nil, invalidFile(file, "duplicate key", child, key.Line)
		}
		converted, err := convert(file, value, child)
		if err != nil {
			return nil, err
		}
		values[key.Value] = converted
	}
	return values, nil
}

// validKey is a plain string scalar: a number, a boolean, a null, the merge key and a complex key
// are not names, and a dot would make a path ambiguous.
func validKey(key *yaml.Node) bool {
	return key.Kind == yaml.ScalarNode && key.ShortTag() == "!!str" && key.Value != "" &&
		!strings.Contains(key.Value, ".")
}

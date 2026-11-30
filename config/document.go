package config

import (
	"bytes"
	"io"
	"strconv"
	"strings"
	"unicode"

	"go.g3deon.com/pkgs/fault"
	"go.yaml.in/yaml/v3"
)

// document is a stage file as autoenv takes it. lines holds the line of each top-level key's value,
// for the faults that point at a section.
type document struct {
	values map[string]any
	lines  map[string]int
	// sealed holds the scalars that are sealed texts, in document order.
	sealed []sealedValue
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

	// The root's kind is checked before any child is converted, so a list of odd items is reported
	// as a list and not as its first odd item.
	node := root.Content[0]
	if isNull(node) {
		return emptyDocument(), nil
	}
	if node.Kind != yaml.MappingNode {
		return document{}, invalidFile(path, "not a mapping", "", node.Line)
	}
	c := converter{file: path}
	converted, err := c.convert(node, "")
	if err != nil {
		return document{}, err
	}
	// convert answers a map for a mapping node.
	values := converted.(map[string]any)

	lines := make(map[string]int, len(values))
	for i := 0; i < len(node.Content); i += 2 {
		lines[node.Content[i].Value] = node.Content[i+1].Line
	}
	return document{values: values, lines: lines, sealed: c.sealed}, nil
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

// nullTexts are the texts YAML reads as null.
var nullTexts = map[string]bool{"": true, "~": true, "null": true, "Null": true, "NULL": true}

// isNull is decided by the resolved tag, so a quoted "null" or "~" stays text. The text is checked
// too: "!!null 5" is a value the writer typed, and reading it as unset would drop it silently.
func isNull(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.ShortTag() == "!!null" && nullTexts[node.Value]
}

// tagFitsKind reports whether the node's tag does not contradict what the node is, which is how a
// written value could vanish: "!!map 5" or "!!null 5" would otherwise be read as something other
// than what the file says.
func tagFitsKind(node *yaml.Node) bool {
	tag := node.ShortTag()
	switch node.Kind {
	case yaml.MappingNode:
		return tag == "!!map"
	case yaml.SequenceNode:
		return tag == "!!seq"
	case yaml.ScalarNode:
		return tag != "!!map" && tag != "!!seq" && (tag != "!!null" || nullTexts[node.Value])
	}
	return false
}

// supportedTags are the tags a setting may carry: what a settings file holds and nothing a decoder
// could turn into code or binary data.
var supportedTags = map[string]bool{
	"!!str": true, "!!int": true, "!!float": true, "!!bool": true, "!!null": true,
	"!!timestamp": true, "!!map": true, "!!seq": true,
}

// converter walks a stage file's tree, and collects the sealed scalars it passes.
type converter struct {
	file   string
	sealed []sealedValue
}

// noteSealed records a scalar whose trimmed text is sealed. key is the path of the setting, which
// for a list item is its list's, and replace puts the plaintext into the slot the item came from.
func (c *converter) noteSealed(node *yaml.Node, key string, replace func(string)) {
	if node.Kind != yaml.ScalarNode {
		return
	}
	if text, sealed := sealedText(node.Value); sealed {
		c.sealed = append(c.sealed, sealedValue{key: key, line: node.Line, text: text, replace: replace})
	}
}

// convert turns a node into what autoenv takes, refusing as it goes, in document order. path is the
// dotted path of the node (empty for the root); a refusal names it, and never a key that is not
// valid or a scalar's text, since either may be a secret pasted into the file.
func (c *converter) convert(node *yaml.Node, path string) (any, error) {
	file := c.file
	// An alias is refused before its tag is read, since ShortTag would answer with its target's.
	if node.Kind == yaml.AliasNode {
		return nil, invalidFile(file, "alias", path, node.Line)
	}
	if !supportedTags[node.ShortTag()] || !tagFitsKind(node) {
		return nil, invalidFile(file, "unsupported tag", path, node.Line)
	}

	switch node.Kind {
	case yaml.ScalarNode:
		if isNull(node) {
			return nil, nil
		}
		// A seal is exactly the trimmed text. Anything else that holds the marker would be loaded as
		// written, ciphertext included, so it is refused; its text is never named.
		if _, sealed := sealedText(node.Value); !sealed && holdsMarker(node.Value) {
			return nil, invalidFile(file, "sealed text not alone", path, node.Line)
		}
		return node.Value, nil
	case yaml.SequenceNode:
		items := make([]any, len(node.Content))
		for i, item := range node.Content {
			// An item has no key of its own: a refusal names the list.
			value, err := c.convert(item, path)
			if err != nil {
				return nil, err
			}
			items[i] = value
			c.noteSealed(item, path, func(plaintext string) { items[i] = plaintext })
		}
		return items, nil
	case yaml.MappingNode:
		return c.convertMapping(node, path)
	}
	return nil, invalidFile(file, "unsupported tag", path, node.Line)
}

func (c *converter) convertMapping(node *yaml.Node, path string) (map[string]any, error) {
	file := c.file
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
		converted, err := c.convert(value, child)
		if err != nil {
			return nil, err
		}
		values[key.Value] = converted
		c.noteSealed(value, child, func(plaintext string) { values[key.Value] = plaintext })
	}
	return values, nil
}

// validKey is a plain string scalar: a number, a boolean, a null, the merge key and a complex key
// are not names, a dot would make a path ambiguous, and whitespace, a control character or a text
// holding the sealed marker is a value pasted where a name belongs (it would split or forge a line
// of an error or a log, or show a secret in one).
func validKey(key *yaml.Node) bool {
	return key.Kind == yaml.ScalarNode && key.ShortTag() == "!!str" && key.Value != "" &&
		!strings.Contains(key.Value, ".") &&
		strings.IndexFunc(key.Value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) < 0 &&
		!holdsMarker(key.Value)
}

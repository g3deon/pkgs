package autoenv

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.g3deon.com/pkgs/fault"
)

// A decoded mapping is a map[string]any (encoding/json, and go.yaml.in/yaml/v3 unless a key is not a
// string, which gives a map[any]any) or, from some other decoders, always a map[any]any; every
// function here takes both.

// member is the value at name when v is a mapping, else nil.
func member(v any, name string) any {
	switch m := v.(type) {
	case map[string]any:
		return m[name]
	case map[any]any:
		return m[name]
	}
	return nil
}

// asMap reads a mapping with its keys as text. nonString holds the text of the keys that are not
// strings, since a field's key is always a string and such a key can never be read.
func asMap(v any) (m map[string]any, nonString map[string]bool, isMap bool) {
	switch v := v.(type) {
	case map[string]any:
		return v, nil, true
	case map[any]any:
		m = make(map[string]any, len(v))
		for k, value := range v {
			if name, ok := k.(string); ok {
				m[name] = value
				continue
			}
			text := fmt.Sprint(k)
			m[text] = value
			if nonString == nil {
				nonString = map[string]bool{}
			}
			nonString[text] = true
		}
		return m, nonString, true
	}
	return nil, nil, false
}

// documentValue is the text of the document's value at key, empty when there is none. A mapping
// where a value is expected, a null and an empty list are none. valid is false when the value
// cannot be one of a field's: see documentText.
func documentValue(document map[string]any, key []string, list bool) (text string, valid bool) {
	var v any = document
	for _, segment := range key {
		v = member(v, segment)
	}
	return documentText(v, list)
}

// documentText is the text a variable would carry for v. list says the field is a slice: a list
// given to any other field is invalid, and so is a list item that is not a scalar or that holds a
// comma, which joining would split into two items unseen.
func documentText(v any, list bool) (text string, valid bool) {
	switch v := v.(type) {
	case nil, map[string]any, map[any]any:
		return "", true
	case []any:
		if len(v) == 0 {
			return "", true
		}
		if !list {
			return "", false
		}
		items := make([]string, len(v))
		for i, item := range v {
			switch item.(type) {
			case nil, map[string]any, map[any]any, []any:
				return "", false
			}
			if items[i] = scalarText(item); strings.Contains(items[i], ",") {
				return "", false
			}
		}
		return strings.Join(items, ","), true
	}
	return scalarText(v), true
}

// scalarText is a scalar as a variable would carry it. A decoder gives every JSON number as a
// float64, which fmt would print as 1e+06 and no integer reads.
func scalarText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case time.Time:
		return v.Format(time.RFC3339Nano)
	}
	return fmt.Sprint(v)
}

// keyTree holds every field's key path with each of its prefixes; a node with children is a
// section.
type keyTree map[string]keyTree

func newKeyTree(fields []field) keyTree {
	root := keyTree{}
	for _, f := range fields {
		node := root
		for _, segment := range f.key {
			if node[segment] == nil {
				node[segment] = keyTree{}
			}
			node = node[segment]
		}
	}
	return root
}

// checkDocument refuses the first key, in sorted order, that no field reads: one outside the
// fields' keys, one below a field's key, and a section that holds anything but a mapping or null
// (every field under it would otherwise keep its default unseen).
func checkDocument(document map[string]any, fields []field) error {
	return checkSection(document, nil, newKeyTree(fields), nil)
}

// checkSection walks section's keys in sorted order, non-string ones among them, so the first
// failure is the same wherever a decoder put a key.
func checkSection(section map[string]any, nonString map[string]bool, known keyTree, parent []string) error {
	for _, name := range slices.Sorted(maps.Keys(section)) {
		key := append(slices.Clone(parent), name)
		if nonString[name] {
			return fault.New(ErrInvalidValue, "key", strings.Join(key, "."), "source", sourceDocument)
		}
		node, ok := known[name]
		if !ok {
			return fault.New(ErrUnknownKey, "key", strings.Join(key, "."))
		}
		value := section[name]
		if len(node) == 0 {
			// A mapping under a leaf would be unset without a word: its keys are nobody's.
			if below, _, isMap := asMap(value); isMap && len(below) > 0 {
				key = append(key, slices.Sorted(maps.Keys(below))[0])
				return fault.New(ErrUnknownKey, "key", strings.Join(key, "."))
			}
			continue
		}
		if value == nil {
			continue
		}
		below, belowNonString, isMap := asMap(value)
		if !isMap {
			return fault.New(ErrUnknownKey, "key", strings.Join(key, "."))
		}
		if err := checkSection(below, belowNonString, node, key); err != nil {
			return err
		}
	}
	return nil
}

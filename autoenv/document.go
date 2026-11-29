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

// documentValue is the text of the document's value at key, empty when there is none. A map where
// a section is expected is empty too: whatever sits above the key cannot give it.
func documentValue(document map[string]any, key []string) string {
	var v any = document
	for _, segment := range key {
		section, ok := v.(map[string]any)
		if !ok {
			return ""
		}
		v = section[segment]
	}
	return documentText(v)
}

// documentText is the text a variable would carry for v. A decoder gives every JSON number as a
// float64, which fmt would print as 1e+06 and no integer reads.
func documentText(v any) string {
	switch v := v.(type) {
	case nil, map[string]any:
		return ""
	case string:
		return v
	case []any:
		items := make([]string, len(v))
		for i, item := range v {
			items[i] = documentText(item)
		}
		return strings.Join(items, ",")
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case time.Time:
		return v.Format(time.RFC3339)
	default:
		return fmt.Sprint(v)
	}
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

// checkDocument refuses the first key, in sorted order, that no field reads, and a section that
// holds anything but a map or null: every field under it would otherwise keep its default unseen.
func checkDocument(document map[string]any, fields []field) error {
	return checkSection(document, newKeyTree(fields), nil)
}

func checkSection(section map[string]any, known keyTree, parent []string) error {
	for _, name := range slices.Sorted(maps.Keys(section)) {
		key := append(slices.Clone(parent), name)
		node, ok := known[name]
		if !ok {
			return fault.New(ErrUnknownKey, "key", strings.Join(key, "."))
		}
		if len(node) == 0 {
			continue
		}
		switch value := section[name].(type) {
		case nil:
		case map[string]any:
			if err := checkSection(value, node, key); err != nil {
				return err
			}
		default:
			return fault.New(ErrUnknownKey, "key", strings.Join(key, "."))
		}
	}
	return nil
}

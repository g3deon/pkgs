package qb

import (
	"fmt"
	"strings"
)

// M holds the values a statement's named parameters are bound from.
type M map[string]any

// Statement is SQL with named parameters. It is immutable, so one built at program start is shared by
// every goroutine.
type Statement struct {
	// segments is the text around the placeholders: always one more than names, so SQL joins them
	// without scanning text at run time.
	segments []string
	names    []string
	size     int
}

// SQL renders the statement with placeholder(n) for the n-th parameter, counting from 1 in order of
// appearance.
func (s *Statement) SQL(placeholder func(n int) string) string {
	var b strings.Builder
	b.Grow(s.size + len(s.names)*2)
	b.WriteString(s.segments[0])
	for i := range s.names {
		b.WriteString(placeholder(i + 1))
		b.WriteString(s.segments[i+1])
	}
	return b.String()
}

// Names returns the parameter names, one per placeholder, in order. The slice is shared: never modify it.
func (s *Statement) Names() []string { return s.names }

// builder assembles a statement from text and parameters.
type builder struct {
	segments []string
	names    []string
	text     strings.Builder
}

func (b *builder) write(s string) *builder {
	b.text.WriteString(s)
	return b
}

func (b *builder) param(name string) *builder {
	b.segments = append(b.segments, b.text.String())
	b.text.Reset()
	b.names = append(b.names, name)
	return b
}

func (b *builder) statement() *Statement {
	b.segments = append(b.segments, b.text.String())
	size := 0
	for _, s := range b.segments {
		size += len(s)
	}
	return &Statement{segments: b.segments, names: b.names, size: size}
}

// Raw makes a statement from hand-written SQL whose parameters are written :name
// ([A-Za-z_][A-Za-z0-9_]*) and may repeat. Text inside '...' literals (a doubled quote stays inside) and the "::"
// cast are left as written, so '10:30' and x::text are not parameters. It panics on an empty
// statement or an unterminated literal.
func Raw(sql string) *Statement {
	if sql == "" {
		panic("qb: Raw of an empty statement")
	}
	var b builder
	start := 0 // text not yet written
	for i := 0; i < len(sql); {
		switch c := sql[i]; {
		case c == '\'':
			end := literalEnd(sql, i)
			if end < 0 {
				panic(fmt.Sprintf("qb: Raw has an unterminated ' literal at byte %d: %s", i, sql))
			}
			i = end
		case c == ':' && i+1 < len(sql) && sql[i+1] == ':':
			i += 2
		case c == ':' && i+1 < len(sql) && isNameStart(sql[i+1]):
			end := i + 2
			for end < len(sql) && isNameByte(sql[end]) {
				end++
			}
			b.write(sql[start:i]).param(sql[i+1 : end])
			start, i = end, end
		default:
			i++
		}
	}
	b.write(sql[start:])
	return b.statement()
}

// literalEnd returns the index after the literal that opens at sql[open], or -1 when it never closes.
func literalEnd(sql string, open int) int {
	for i := open + 1; i < len(sql); i++ {
		if sql[i] != '\'' {
			continue
		}
		if i+1 < len(sql) && sql[i+1] == '\'' {
			i++ // a doubled quote stays inside the literal
			continue
		}
		return i + 1
	}
	return -1
}

func isNameStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isNameByte(c byte) bool { return isNameStart(c) || c >= '0' && c <= '9' }

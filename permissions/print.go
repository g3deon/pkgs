package permissions

import (
	"fmt"
	"io"
	"log/slog"
	"strconv"
)

// A resource ID is not a secret, but it is not for a log either: no fault carries one, and no value
// of this package prints one. Set, Grant, Requirement and Coverage print how many resources they
// hold, never which, through every fmt verb (Format) and through log/slog (LogValue). Format writes
// the same text for every verb and every flag, so %v, %+v, %#v, %s, %q, %x and Sprintln all give it,
// and a width or precision is ignored; LogValue is that text as a string. Set.MarshalJSON is the
// document and is unchanged.
//
// What a method cannot reach stays with the caller, and doc.go says so: fmt cannot call a method
// through an unexported field, and slog's JSON handler writes a Set nested in a value as its document.

// describe is what a Set prints: how many grants it holds.
func (s Set) describe() string {
	return "permissions.Set{grants: " + strconv.Itoa(len(s.grants)) + "}"
}

// describe is what a Grant prints: its permission and, for a limited scope, how many resources it covers.
func (g Grant) describe() string {
	switch {
	case g.permission.text == "":
		return "permissions.Grant{}"
	case len(g.resources) == 0:
		return "permissions.Grant{" + g.permission.text + "}"
	}
	return "permissions.Grant{" + g.permission.text + ", resources: " + strconv.Itoa(len(g.resources)) + "}"
}

// describe is what a Requirement prints: its permission and whether it is for one resource.
func (r Requirement) describe() string {
	switch {
	case r.text == "":
		return "permissions.Requirement{}"
	case r.resource != "":
		return "permissions.Requirement{" + r.text + ", on one resource}"
	}
	return "permissions.Requirement{" + r.text + "}"
}

// describe is what a Coverage prints: its extent and, for some, how many resources it lists.
func (c Coverage) describe() string {
	if c.extent == ExtentSome {
		return "permissions.Coverage{some, resources: " + strconv.Itoa(len(c.resources)) + "}"
	}
	return "permissions.Coverage{" + c.extent.String() + "}"
}

// Format writes the set's text for every verb and flag: how many grants it holds, never which.
func (s Set) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, s.describe()) }

// LogValue is the set's text, for log/slog.
func (s Set) LogValue() slog.Value { return slog.StringValue(s.describe()) }

// Format writes the grant's text for every verb and flag: its permission and how many resources it
// covers, never which.
func (g Grant) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, g.describe()) }

// LogValue is the grant's text, for log/slog.
func (g Grant) LogValue() slog.Value { return slog.StringValue(g.describe()) }

// Format writes the requirement's text for every verb and flag: its permission and whether it is on
// one resource, never which.
func (r Requirement) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, r.describe()) }

// LogValue is the requirement's text, for log/slog.
func (r Requirement) LogValue() slog.Value { return slog.StringValue(r.describe()) }

// Format writes the coverage's text for every verb and flag: its extent and how many resources it
// lists, never which.
func (c Coverage) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, c.describe()) }

// LogValue is the coverage's text, for log/slog.
func (c Coverage) LogValue() slog.Value { return slog.StringValue(c.describe()) }

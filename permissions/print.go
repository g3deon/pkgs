package permissions

import (
	"fmt"
	"io"
	"log/slog"
	"strconv"
)

// A resource ID is not a secret, but it is not for a log either: no fault carries one, and no value
// of this package prints one. Set, Grant, Requirement, Coverage and Denied print how many resources they
// hold, never which, through every fmt verb (Format) and through log/slog (LogValue). Format writes
// the same text for every verb and every flag, so %v, %+v, %#v, %s, %q, %x and Sprintln all give it,
// and a width or precision is ignored; LogValue is that text as a string. Set.MarshalJSON is the
// document and is unchanged.
//
// What a method cannot reach stays with the caller, and doc.go says so: fmt cannot call a method
// through an unexported field, and slog's JSON handler writes a Set nested in a value as its document.

// describe is what a Set prints: how many grants it holds and, when it holds a denial, how many denials.
func (s Set) describe() string {
	text := "permissions.Set{grants: " + strconv.Itoa(len(s.grants))
	if len(s.denials) > 0 {
		text += ", denials: " + strconv.Itoa(len(s.denials))
	}
	return text + "}"
}

// describe is what a Grant prints: "deny" for a denial, its permission and, for a list, how many
// resources it covers.
func (g Grant) describe() string {
	if g.permission.text == "" {
		return "permissions.Grant{}"
	}
	text := "permissions.Grant{"
	if g.deny {
		text += "deny "
	}
	text += g.permission.text
	if len(g.resources) > 0 {
		text += ", resources: " + strconv.Itoa(len(g.resources))
	}
	return text + "}"
}

// describe is what a Requirement prints: its permission, whether it is for one resource and, then,
// whether the resource is owned.
func (r Requirement) describe() string {
	switch {
	case r.text == "":
		return "permissions.Requirement{}"
	case r.resource != "" && r.owned:
		return "permissions.Requirement{" + r.text + ", on one resource, owned}"
	case r.resource != "":
		return "permissions.Requirement{" + r.text + ", on one resource}"
	}
	return "permissions.Requirement{" + r.text + "}"
}

// describe is what a Coverage prints: its extent and, when it has them, how many resources it lists and
// how many it excepts. It counts the lists it holds (Coverage sets them only for the extents that have
// them) and never copies them: Resources and Except clone, and a huge coverage would cost megabytes to print.
func (c Coverage) describe() string {
	text := "permissions.Coverage{" + c.extent.String()
	if n := len(c.listed); n > 0 {
		text += ", resources: " + strconv.Itoa(n)
	}
	if n := len(c.except); n > 0 {
		text += ", except: " + strconv.Itoa(n)
	}
	return text + "}"
}

// describe is what a Denied prints: all, the number of IDs it holds, or none.
func (d Denied) describe() string {
	switch {
	case d.d.all:
		return "permissions.Denied{all}"
	case len(d.d.ids) > 0:
		return "permissions.Denied{resources: " + strconv.Itoa(len(d.d.ids)) + "}"
	}
	return "permissions.Denied{none}"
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

// Format writes the denied's text for every verb and flag: all, how many IDs it holds, or none, never which.
func (d Denied) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, d.describe()) }

// LogValue is the denied's text, for log/slog.
func (d Denied) LogValue() slog.Value { return slog.StringValue(d.describe()) }

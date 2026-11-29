package autoenv

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

// The layers a value can come from, as they appear in a failure's pairs.
const (
	sourceEnvironment = "environment"
	sourceVariables   = "variables"
	sourceDocument    = "document"
	sourceDefault     = "default"
)

// Load fills the struct target points to, from the environment, the variables given with
// WithVariables, the document given with WithDocument and the fields' default tags, in that order:
// the first non-empty value wins. A field no layer gives keeps the value it had. A target may be
// partly filled when Load fails.
func Load(target any, opts ...Option) error {
	rv := reflect.ValueOf(target)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return fault.New(ErrInvalidTarget, "type", fmt.Sprintf("%T", target))
	}

	var o options
	for _, opt := range opts {
		opt(&o)
	}
	fields, err := collect(rv.Elem().Type(), &o)
	if err != nil {
		return err
	}
	environment := o.environment
	if !o.hasEnvironment {
		environment = processEnvironment()
	}

	for _, f := range fields {
		text, source, valid := lookup(f, environment, &o)
		if !valid {
			return fault.New(ErrInvalidValue, f.pairs("source", source, "type", f.typ.String())...)
		}
		if text == "" {
			if f.tag.Get("required") == "true" {
				return fault.New(ErrMissing, f.pairs()...)
			}
			continue
		}
		if options, ok := f.tag.Lookup("options"); ok && !isOneOf(f, text, options) {
			return fault.New(ErrNotAnOption, f.pairs("source", source, "options", options)...)
		}
		if !setValue(fieldValue(rv.Elem(), f.index), text) {
			return fault.New(ErrInvalidValue, f.pairs("source", source, "type", f.typ.String())...)
		}
	}
	if o.strict {
		return checkDocument(o.document, fields)
	}
	return nil
}

// isOneOf reports whether text, or each trimmed item of it for a list, is among the comma-separated
// options, which are trimmed too.
func isOneOf(f field, text, options string) bool {
	allowed := strings.Split(options, ",")
	for i := range allowed {
		allowed[i] = strings.TrimSpace(allowed[i])
	}
	if !isList(indirect(f.typ)) {
		return slices.Contains(allowed, text)
	}
	for item := range strings.SplitSeq(text, ",") {
		if !slices.Contains(allowed, strings.TrimSpace(item)) {
			return false
		}
	}
	return true
}

// lookup returns the first non-empty value for f and the layer it came from. An empty value is
// unset because platforms often set a variable to "" to mean "not set".
func lookup(f field, environment map[string]string, o *options) (text, source string, valid bool) {
	if f.variable != "" {
		if text = environment[f.variable]; text != "" {
			return text, sourceEnvironment, true
		}
		for i := len(o.variables) - 1; i >= 0; i-- {
			if text = o.variables[i][f.variable]; text != "" {
				return text, sourceVariables, true
			}
		}
	}
	if f.key != nil {
		text, valid = documentValue(o.document, f.key, isList(indirect(f.typ)))
		if !valid || text != "" {
			return text, sourceDocument, valid
		}
	}
	return f.tag.Get("default"), sourceDefault, true
}

// processEnvironment is read once per Load so a variable changed halfway cannot give two fields
// a different view.
func processEnvironment() map[string]string {
	entries := os.Environ()
	environment := make(map[string]string, len(entries))
	for _, entry := range entries {
		if name, value, ok := strings.Cut(entry, "="); ok && name != "" {
			environment[name] = value
		}
	}
	return environment
}

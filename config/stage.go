package config

import (
	"reflect"

	"go.g3deon.com/pkgs/fault"
)

// Stage is the stage a program runs in, the value of APP_ENV that chose its settings file.
type Stage string

// The stages APP_ENV accepts. There is no default one.
const (
	Development Stage = "development"
	Test        Stage = "test"
	Production  Stage = "production"
)

// IsDevelopment reports whether s is Development.
func (s Stage) IsDevelopment() bool { return s == Development }

// IsTest reports whether s is Test.
func (s Stage) IsTest() bool { return s == Test }

// IsProduction reports whether s is Production.
func (s Stage) IsProduction() bool { return s == Production }

var stageType = reflect.TypeFor[Stage]()

// setStage gives every exported field of type Stage in target, and in a struct it embeds, the stage:
// autoenv fills an embedded struct's fields as the target's own, so cfg.Stage reads the same either
// way. It runs after autoenv, so no variable, tag or file key can change what the program sees as its
// stage. checkStageFields has already refused every other Stage the target's type can hold, so
// following the embedded structs is enough.
func setStage(target any, stage Stage) {
	v := reflect.ValueOf(target)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return
	}
	setStageIn(v.Elem(), stage)
}

func setStageIn(v reflect.Value, stage Stage) {
	for i := range v.NumField() {
		f, sf := v.Field(i), v.Type().Field(i)
		switch {
		case sf.Anonymous && f.Kind() == reflect.Struct:
			// An unexported embedded type's exported fields are settable through it, as autoenv's are.
			setStageIn(f, stage)
		case embedsPointer(sf) && reachesStage(f.Type().Elem()):
			// As autoenv does, a nil *struct is made when one of its fields gets a value: left nil,
			// cfg.Stage would panic instead of reading the stage. checkStageFields refuses a cycle of
			// these that holds a Stage, and reachesStage is false for one that does not, so this ends.
			if f.IsNil() {
				f.Set(reflect.New(f.Type().Elem()))
			}
			setStageIn(f.Elem(), stage)
		case sf.IsExported() && f.Type() == stageType:
			f.SetString(string(stage))
		}
	}
}

// embedsPointer reports whether sf is an exported embedded *struct, which setStage follows. An
// unexported one cannot be set through reflection.
func embedsPointer(sf reflect.StructField) bool {
	return sf.Anonymous && sf.IsExported() && sf.Type.Kind() == reflect.Pointer &&
		sf.Type.Elem().Kind() == reflect.Struct
}

// reachesStage reports whether a value of type t can hold a Stage anywhere: in a field, exported or
// not, or in the element or key of a pointer, slice, array, map or channel. An interface's dynamic
// value cannot be seen from its type. seen ends the walk on types that contain each other.
func reachesStage(t reflect.Type) bool { return reachesStageSeen(t, map[reflect.Type]bool{}) }

func reachesStageSeen(t reflect.Type, seen map[reflect.Type]bool) bool {
	if t == stageType {
		return true
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Chan:
		return reachesStageSeen(t.Elem(), seen)
	case reflect.Map:
		return reachesStageSeen(t.Key(), seen) || reachesStageSeen(t.Elem(), seen)
	case reflect.Struct:
		for i := range t.NumField() {
			if reachesStageSeen(t.Field(i).Type, seen) {
				return true
			}
		}
	}
	return false
}

// stageTags are the tags autoenv reads. A Stage field with one would be fed or checked by autoenv
// before setStage replaces it, so it is refused: the stage has one source. "-" for env or yaml only
// tells autoenv to skip the field, so it is allowed.
var stageTags = []string{"env", "yaml", "default", "required", "options"}

const stageWhere = "a Stage is set only as an exported field of the target or of a struct it embeds"

// checkStageFields refuses every config.Stage that target's type can hold and setStage would not set,
// and every tag on one it would. A Stage left empty reads as "not production", so a gate a program
// writes as !IsProduction() would open: Load fails instead of succeeding without the stage.
func checkStageFields(target any) error {
	t := reflect.TypeOf(target)
	if t == nil || t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		// autoenv refuses such a target with its own fault.
		return nil
	}
	w := stageWalk{done: map[stageKey]bool{}, embedding: map[reflect.Type]bool{}}
	return w.check(t.Elem(), "", true)
}

type stageKey struct {
	t   reflect.Type
	top bool
}

// stageWalk visits each (type, top) once, so the walk is linear in the types and ends on types that
// contain each other. embedding is the chain of embedded structs setStage follows from the target.
type stageWalk struct {
	done      map[stageKey]bool
	embedding map[reflect.Type]bool
}

// check walks t's fields; top is whether setStage reaches t's own fields (the target, or a struct it
// embeds by value or by exported pointer).
func (w stageWalk) check(t reflect.Type, path string, top bool) error {
	if top && w.embedding[t] {
		// A struct embedding itself through pointers: setStage would make one for ever.
		if reachesStage(t) {
			return fault.New(ErrInvalidCall, "field", path, "reason", "a struct that holds a Stage embeds itself")
		}
		return nil
	}
	key := stageKey{t, top}
	if w.done[key] {
		return nil
	}
	w.done[key] = true
	if top {
		w.embedding[t] = true
		defer delete(w.embedding, t)
	}
	for i := range t.NumField() {
		sf := t.Field(i)
		name := sf.Name
		if path != "" {
			name = path + "." + sf.Name
		}
		ft := sf.Type
		switch {
		case ft == stageType:
			if !top || !sf.IsExported() {
				return fault.New(ErrInvalidCall, "field", name, "reason", stageWhere)
			}
			for _, tag := range stageTags {
				if value, ok := sf.Tag.Lookup(tag); ok && !(value == "-" && (tag == "env" || tag == "yaml")) {
					return fault.New(ErrInvalidCall, "field", name, "reason", "a Stage field takes no "+tag+" tag")
				}
			}
		case top && sf.Anonymous && ft.Kind() == reflect.Struct:
			if err := w.check(ft, name, true); err != nil {
				return err
			}
		case top && embedsPointer(sf):
			if err := w.check(ft.Elem(), name, true); err != nil {
				return err
			}
		case ft.Kind() == reflect.Struct:
			// A section: walked to name the Stage inside it.
			if err := w.check(ft, name, false); err != nil {
				return err
			}
		case ft.Kind() == reflect.Pointer && ft.Elem().Kind() == reflect.Struct:
			if err := w.check(ft.Elem(), name, false); err != nil {
				return err
			}
		case reachesStage(ft):
			// A pointer, slice, array, map or channel that can hold a Stage, which nothing sets.
			return fault.New(ErrInvalidCall, "field", name, "reason", stageWhere)
		}
	}
	return nil
}

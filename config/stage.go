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

// setStage gives every exported top-level field of type Stage in target the stage, and those of an
// embedded struct or embedded *struct, which autoenv fills as the target's own (cfg.Stage reads the
// same either way). It runs after autoenv, so no variable, tag or file key can change what the
// program sees as its stage, and the value is the one that chose the settings file. A named nested
// struct is not searched: the stage is the program's, kept where it can be read, not scattered
// through its sections.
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
		case sf.Anonymous && sf.IsExported() && f.Kind() == reflect.Pointer &&
			f.Type().Elem().Kind() == reflect.Struct && holdsStage(f.Type().Elem()):
			// As autoenv does, a nil *struct is made when one of its fields gets a value: left nil,
			// cfg.Stage would panic instead of reading the stage. An unexported one cannot be set.
			if f.IsNil() {
				f.Set(reflect.New(f.Type().Elem()))
			}
			setStageIn(f.Elem(), stage)
		case sf.IsExported() && f.Type() == stageType:
			f.SetString(string(stage))
		}
	}
}

// holdsStage reports whether setStageIn would set a field in a struct of type t. It needs no guard
// against types that embed pointers to each other: autoenv refuses them before setStage runs.
func holdsStage(t reflect.Type) bool {
	for i := range t.NumField() {
		sf := t.Field(i)
		ft := sf.Type
		switch {
		case sf.Anonymous && ft.Kind() == reflect.Struct:
			if holdsStage(ft) {
				return true
			}
		case sf.Anonymous && sf.IsExported() && ft.Kind() == reflect.Pointer && ft.Elem().Kind() == reflect.Struct:
			if holdsStage(ft.Elem()) {
				return true
			}
		case sf.IsExported() && ft == stageType:
			return true
		}
	}
	return false
}

// stageTags are the tags autoenv reads. A Stage field with one would be fed or checked by autoenv
// before setStage replaces it, so it is refused: the stage has one source.
var stageTags = []string{"env", "yaml", "default", "required", "options"}

// checkStageFields refuses, before anything is loaded, every config.Stage that setStage would not
// set, and every tag on one it would. A Stage left empty reads as "not production", so a gate a
// program writes as !IsProduction() would open: Load fails instead of succeeding without the stage.
func checkStageFields(target any) error {
	t := reflect.TypeOf(target)
	if t == nil || t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		// autoenv refuses such a target with its own fault.
		return nil
	}
	return checkStageIn(t.Elem(), "", true, map[reflect.Type]bool{})
}

// checkStageIn walks t's fields; top is whether setStage reaches t's own fields (the target, or an
// embedded struct or exported embedded *struct of it). onPath stops types that contain each other.
func checkStageIn(t reflect.Type, path string, top bool, onPath map[reflect.Type]bool) error {
	if onPath[t] {
		return nil
	}
	onPath[t] = true
	defer delete(onPath, t)
	for i := range t.NumField() {
		sf := t.Field(i)
		name := sf.Name
		if path != "" {
			name = path + "." + sf.Name
		}
		ft := sf.Type
		if ft == stageType || holdsStageElem(ft) {
			if ft != stageType || !top || !sf.IsExported() {
				return fault.New(ErrInvalidCall, "field", name,
					"reason", "a Stage is set only as an exported field of the target or of a struct it embeds")
			}
			for _, tag := range stageTags {
				if _, ok := sf.Tag.Lookup(tag); ok {
					return fault.New(ErrInvalidCall, "field", name, "reason", "a Stage field takes no "+tag+" tag")
				}
			}
			continue
		}
		pointer := ft.Kind() == reflect.Pointer
		if pointer {
			ft = ft.Elem()
		}
		if ft.Kind() != reflect.Struct {
			continue
		}
		// What setStageIn follows keeps top; any other struct is a section setStage never reaches.
		inner := top && sf.Anonymous && (!pointer || sf.IsExported())
		if err := checkStageIn(ft, name, inner, onPath); err != nil {
			return err
		}
	}
	return nil
}

// holdsStageElem reports whether t is a pointer, slice, array or map whose element is a Stage.
func holdsStageElem(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
		return t.Elem() == stageType
	}
	return false
}

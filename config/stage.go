package config

import "reflect"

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
// embedded struct, which autoenv fills as the target's own (cfg.Stage reads the same either way). It
// runs after autoenv, so no variable, tag or file key can change what the program sees as its stage,
// and the value is the one that chose the settings file. A named nested struct is not searched: the
// stage is the program's, kept where it can be read, not scattered through its sections.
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
		case sf.IsExported() && f.Type() == stageType:
			f.SetString(string(stage))
		}
	}
}

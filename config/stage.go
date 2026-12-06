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

// setStage gives every exported top-level field of type Stage in target the stage. It runs after
// autoenv, so no variable, tag or file key can change what the program sees as its stage, and the
// value is the one that chose the settings file. A nested struct is not searched: the stage is
// the program's, kept where it can be read, not scattered through its sections.
func setStage(target any, stage Stage) {
	v := reflect.ValueOf(target)
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return
	}
	v = v.Elem()
	for i := range v.NumField() {
		if f := v.Field(i); v.Type().Field(i).IsExported() && f.Type() == stageType {
			f.SetString(string(stage))
		}
	}
}

package config

import (
	"fmt"
	"reflect"
	"strings"
)

// environmentFields are the config keys whose entries are variables and their values.
var environmentFields = map[string]bool{
	"environment": true, "env": true, "vars": true, "exports": true, "inputs": true, "set": true,
}

// VisitDeclaredEnvironment calls visit for every variable that the config declares with a value,
// wherever it is declared: root, CI steps and checks, OCI steps, commands, stack entries and
// their runners, plans, sites. It walks the config types by field name, so a new location that
// uses one of the environmentFields names is covered without a change here. Values are as
// declared, before interpolation, and the order is not defined.
func (c *Config) VisitDeclaredEnvironment(visit func(name, value string)) {
	visitEnvironment(reflect.ValueOf(c), false, visit)
}

// visitEnvironment walks v. variables is true when v is the value of an environmentFields key.
func visitEnvironment(v reflect.Value, variables bool, visit func(name, value string)) {
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			visitEnvironment(v.Elem(), variables, visit)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			// Unexported fields hold load state, such as the owner of an imported plan.
			if field := v.Type().Field(i); field.IsExported() {
				key, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
				visitEnvironment(v.Field(i), environmentFields[key], visit)
			}
		}
	case reflect.Map:
		for entries := v.MapRange(); entries.Next(); {
			name := fmt.Sprint(entries.Key().Interface())
			if value, ok := scalarText(entries.Value()); ok && variables {
				visit(name, value)
			} else {
				visitEnvironment(entries.Value(), environmentFields[name], visit)
			}
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			// The list form of a variable is NAME=value. A bare name declares no value.
			if text, ok := scalarText(v.Index(i)); ok {
				if name, value, found := strings.Cut(text, "="); found && variables {
					visit(name, value)
				}
				continue
			}
			visitEnvironment(v.Index(i), false, visit)
		}
	}
}

func scalarText(v reflect.Value) (string, bool) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return "", false
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.String, reflect.Bool, reflect.Float32, reflect.Float64,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return fmt.Sprint(v.Interface()), true
	}
	return "", false
}

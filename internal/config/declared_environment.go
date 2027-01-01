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

// argumentFields are the config keys whose entries are command arguments. Build arguments use
// the same keys with the map form of a variable.
var argumentFields = map[string]bool{"args": true, "default_args": true}

// entryKind says what the entries of a config value are.
type entryKind int

const (
	otherEntries entryKind = iota
	variableEntries
	argumentEntries
)

func entriesOf(key string) entryKind {
	switch {
	case environmentFields[key]:
		return variableEntries
	case argumentFields[key]:
		return argumentEntries
	}
	return otherEntries
}

// VisitDeclaredEnvironment calls visit for every variable that the config declares with a value,
// wherever it is declared: root, CI steps and checks, OCI steps, commands, stack entries and
// their runners, plans, sites. It walks the config types by field name, so a new location that
// uses one of the environmentFields or argumentFields names is covered without a change here.
// An argument counts as a variable in the forms NAME=value, --name=value and --name value, also
// inside another one (--env=NAME=value) and in a comma-separated list (--set=a=b,c=d). An
// argument with a URL is passed with an empty name. secret_targets is not read: it holds the
// names of targets, never a value. Values are as declared, before interpolation, and the order
// is not defined. Arguments are read in every way that visitCommand knows, and again after expand
// has replaced the references in them: a value can hold spaces that split it in a shell. The
// result is false when one of those readings could not be finished, so that a value can be missing.
//
// expand knows one scope, but a command, a stack entry and a plan each add variables of their own.
// A caller that needs the values of an execution visits that part with VisitDeclarations.
func (c *Config) VisitDeclaredEnvironment(expand func(string) string, visit func(name, value string)) bool {
	return VisitDeclarations(c, expand, visit)
}

// VisitDeclarations is VisitDeclaredEnvironment for one part of a config: a pointer to any config
// type.
func VisitDeclarations(part any, expand func(string) string, visit func(name, value string)) bool {
	return visitEnvironment(reflect.ValueOf(part), otherEntries, expand, visit)
}

// visitEnvironment walks v, whose entries are of the given kind. It returns false when the
// arguments of a command could not be read to the end.
func visitEnvironment(v reflect.Value, kind entryKind, expand func(string) string, visit func(name, value string)) bool {
	complete := true
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface:
		if !v.IsNil() {
			complete = visitEnvironment(v.Elem(), kind, expand, visit)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			// Unexported fields hold load state, such as the owner of an imported plan.
			if field := v.Type().Field(i); field.IsExported() {
				key, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
				complete = visitEnvironment(v.Field(i), entriesOf(key), expand, visit) && complete
			}
		}
	case reflect.String:
		if kind == argumentEntries {
			complete = visitCommand(v.String(), nil, expand, visit)
		}
	case reflect.Map:
		for entries := v.MapRange(); entries.Next(); {
			name := fmt.Sprint(entries.Key().Interface())
			if value, ok := scalarText(entries.Value()); ok && kind != otherEntries {
				visit(name, value)
				continue
			}
			if kind != otherEntries {
				// The long form of a variable: NAME: {value: x}.
				visitFields(entries.Value(), func(key, value string) {
					if valueFields[key] {
						visit(name, value)
					}
				})
			}
			complete = visitEnvironment(entries.Value(), entriesOf(name), expand, visit) && complete
		}
	case reflect.Slice, reflect.Array:
		var arguments []string
		for i := range v.Len() {
			// The list form of a variable is NAME=value. A bare name declares no value.
			if text, ok := scalarText(v.Index(i)); ok {
				if name, value, found := strings.Cut(text, "="); found && kind == variableEntries {
					visit(name, value)
				}
				arguments = append(arguments, text)
				continue
			}
			if kind == variableEntries {
				visitNamedEntry(v.Index(i), visit)
			}
			complete = visitEnvironment(v.Index(i), otherEntries, expand, visit) && complete
		}
		if kind == argumentEntries {
			complete = visitCommand(strings.Join(arguments, " "), arguments, expand, visit) && complete
		}
	}
	return complete
}

// valueFields are the keys that hold the value in the long form of a variable.
var valueFields = map[string]bool{"value": true, "default": true, "values": true}

// visitFields calls visit for every scalar field of a map or struct, and for every scalar item
// of a list field.
func visitFields(v reflect.Value, visit func(key, value string)) {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return
		}
		v = v.Elem()
	}
	field := func(key string, v reflect.Value) {
		for v.Kind() == reflect.Interface && !v.IsNil() {
			v = v.Elem()
		}
		if text, ok := scalarText(v); ok {
			visit(key, text)
		} else if v.Kind() == reflect.Slice {
			for i := range v.Len() {
				if text, ok := scalarText(v.Index(i)); ok {
					visit(key, text)
				}
			}
		}
	}
	switch v.Kind() {
	case reflect.Map:
		for entries := v.MapRange(); entries.Next(); {
			field(fmt.Sprint(entries.Key().Interface()), entries.Value())
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if f := v.Type().Field(i); f.IsExported() {
				key, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
				field(key, v.Field(i))
			}
		}
	}
}

// visitNamedEntry reads the list form {name: NAME, value: x}.
func visitNamedEntry(v reflect.Value, visit func(name, value string)) {
	name := ""
	var values []string
	visitFields(v, func(key, value string) {
		switch {
		case key == "name":
			name = value
		case valueFields[key]:
			values = append(values, value)
		}
	})
	for _, value := range values {
		visit(name, value)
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

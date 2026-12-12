package config

import (
	"reflect"
	"strings"
)

// EntryFields lists the dotted yaml fields an entry of list can have, by its
// type (a struct's fields, through structs and pointers to them), sorted as
// declared: what a search can find in a list that has no entries yet. None
// for a list whose entries are not structs.
func EntryFields(list string) []string {
	if _, ok := LookupEntryList(list); !ok {
		return nil
	}
	field, err := settingField(Defaults(), list, false)
	if err != nil {
		return nil
	}
	t := field.Type()
	if t.Kind() != reflect.Map && t.Kind() != reflect.Slice {
		return nil
	}
	return structFields(nil, "", t.Elem(), 0)
}

// structFields adds t's yaml fields under prefix to out, through structs
// and pointers to them, at most a few levels down.
func structFields(out []string, prefix string, t reflect.Type, depth int) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || depth > 4 {
		return out
	}
	for i := 0; i < t.NumField(); i++ {
		name := yamlName(t.Field(i))
		if name == "" {
			continue
		}
		path := strings.TrimPrefix(prefix+"."+name, ".")
		out = structFields(append(out, path), path, t.Field(i).Type, depth+1)
	}
	return out
}

// yamlName is a field's yaml name, "" for one yaml leaves out.
func yamlName(f reflect.StructField) string {
	name := strings.Split(f.Tag.Get("yaml"), ",")[0]
	if !f.IsExported() || name == "-" {
		return ""
	}
	return name
}

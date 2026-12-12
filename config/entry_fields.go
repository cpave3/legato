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
	var out []string
	var walk func(prefix string, t reflect.Type, depth int)
	walk = func(prefix string, t reflect.Type, depth int) {
		for t.Kind() == reflect.Pointer {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || depth > 4 {
			return
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name := strings.Split(f.Tag.Get("yaml"), ",")[0]
			if !f.IsExported() || name == "" || name == "-" {
				continue
			}
			path := name
			if prefix != "" {
				path = prefix + "." + name
			}
			out = append(out, path)
			walk(path, f.Type, depth+1)
		}
	}
	walk("", t.Elem(), 0)
	return out
}

package plugins

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Schema is a tool's input_schema: a subset of JSON Schema that Legato
// checks a call's input against itself. A manifest that names a keyword
// outside it does not load, so what an agent is shown is what is checked.
//
// Two keywords are Legato's own: x-legato-file marks a string that names a
// file in the agent's work tree, which Legato copies (only a store tool takes
// files), and x-legato-truncate cuts a string longer than its maxLength
// instead of refusing it, and says so in the record. x-legato-file is true
// (any type, DefaultFileBytes at most) or a FileRule.
type Schema struct {
	Type        string             `yaml:"type" json:"type,omitempty"`
	Title       string             `yaml:"title" json:"title,omitempty"`
	Description string             `yaml:"description" json:"description,omitempty"`
	Properties  map[string]*Schema `yaml:"properties" json:"properties,omitempty"`
	Required    []string           `yaml:"required" json:"required,omitempty"`
	// AdditionalProperties may only be false: an object takes its
	// properties and no others, and says so in what it writes.
	AdditionalProperties *bool     `yaml:"additionalProperties" json:"-"`
	Items                *Schema   `yaml:"items" json:"items,omitempty"`
	Enum                 []any     `yaml:"enum" json:"enum,omitempty"`
	Const                any       `yaml:"const" json:"const,omitempty"`
	OneOf                []*Schema `yaml:"oneOf" json:"oneOf,omitempty"`
	MinLength            *int      `yaml:"minLength" json:"minLength,omitempty"`
	MaxLength            *int      `yaml:"maxLength" json:"maxLength,omitempty"`
	Minimum              *float64  `yaml:"minimum" json:"minimum,omitempty"`
	Maximum              *float64  `yaml:"maximum" json:"maximum,omitempty"`
	MinItems             *int      `yaml:"minItems" json:"minItems,omitempty"`
	MaxItems             *int      `yaml:"maxItems" json:"maxItems,omitempty"`
	File                 *FileRule `yaml:"x-legato-file" json:"-"`
	Truncate             bool      `yaml:"x-legato-truncate" json:"x-legato-truncate,omitempty"`
}

// The bounds of a schema.
const (
	maxSchemaDepth = 8
	maxSchemaNodes = 256
	maxOneOf       = 16
)

var (
	propertyName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)
	schemaTypes  = []string{"object", "array", "string", "integer", "number", "boolean"}
)

// fileNote is added to what a file property says to the agent.
const fileNote = "A path to a file in your work tree, absolute or relative to its top; Legato keeps a copy."

// MarshalJSON writes the schema as JSON Schema: an object says it takes no
// other properties, and a file property says what it takes.
func (s *Schema) MarshalJSON() ([]byte, error) {
	type plain Schema
	out := struct {
		*plain
		Description          string `json:"description,omitempty"`
		AdditionalProperties *bool  `json:"additionalProperties,omitempty"`
		File                 bool   `json:"x-legato-file,omitempty"`
	}{plain: (*plain)(s), Description: s.Description, File: s.File != nil}
	if s.Type == "object" {
		closed := false
		out.AdditionalProperties = &closed
	}
	if s.File != nil {
		out.Description = strings.TrimSpace(s.Description + " " + fileNote + " " + s.File.note())
	}
	return json.Marshal(out)
}

// check says what is wrong with a schema as a tool's input_schema. files
// says whether it may name files.
func (s *Schema) check(files bool) error {
	if s.Type != "object" {
		return errors.New("the top must be type: object")
	}
	nodes := 0
	return s.checkNode("", 1, files, &nodes)
}

func (s *Schema) checkNode(path string, depth int, files bool, nodes *int) error {
	*nodes++
	where := func(msg string, args ...any) error {
		if path == "" {
			return fmt.Errorf(msg, args...)
		}
		return fmt.Errorf("%s: %s", path, fmt.Sprintf(msg, args...))
	}
	if err := s.checkBounds(where, depth, *nodes); err != nil {
		return err
	}
	if len(s.OneOf) > 0 {
		return s.checkOneOf(where, path, depth, files, nodes)
	}
	if s.Type == "" && s.Const == nil && s.Enum == nil {
		return where("give a type, a const, an enum or oneOf")
	}
	if err := s.checkKeywords(where, files); err != nil {
		return err
	}
	if s.File != nil {
		if err := s.File.check(); err != nil {
			return where("x-legato-file: %v", err)
		}
	}
	return s.checkChildren(where, path, depth, files, nodes)
}

// checkBounds checks the schema's place in the tree and its type.
func (s *Schema) checkBounds(where func(string, ...any) error, depth, nodes int) error {
	switch {
	case depth > maxSchemaDepth:
		return where("is deeper than %d levels", maxSchemaDepth)
	case nodes > maxSchemaNodes:
		return fmt.Errorf("has more than %d schemas in all", maxSchemaNodes)
	case s.Type != "" && !slices.Contains(schemaTypes, s.Type):
		return where("the type %q must be one of %s", s.Type, strings.Join(schemaTypes, ", "))
	case s.AdditionalProperties != nil && *s.AdditionalProperties:
		return where("additionalProperties may only be false: an object takes its properties and no others")
	}
	return nil
}

// checkOneOf checks a oneOf, which stands alone, and each of its forms.
func (s *Schema) checkOneOf(where func(string, ...any) error, path string, depth int, files bool, nodes *int) error {
	if s.hasOwnKeywords() {
		return where("oneOf stands alone: give each form its own type and keywords")
	}
	if len(s.OneOf) < 2 || len(s.OneOf) > maxOneOf {
		return where("oneOf takes 2 to %d forms", maxOneOf)
	}
	for i, form := range s.OneOf {
		if form == nil {
			return where("oneOf %d is empty", i)
		}
		if err := form.checkNode(fmt.Sprintf("%s/oneOf/%d", path, i), depth+1, files, nodes); err != nil {
			return err
		}
	}
	return nil
}

// hasOwnKeywords says whether the schema says anything of its own, beside
// a oneOf.
func (s *Schema) hasOwnKeywords() bool {
	return s.Type != "" || s.Properties != nil || s.Items != nil || s.Enum != nil || s.Const != nil || s.File != nil || s.Truncate
}

// checkChildren checks an object's properties and required, and an
// array's items.
func (s *Schema) checkChildren(where func(string, ...any) error, path string, depth int, files bool, nodes *int) error {
	for _, name := range slices.Sorted(maps.Keys(s.Properties)) {
		if !propertyName.MatchString(name) {
			return where("the property name %q must be letters, digits and underscores", name)
		}
		if s.Properties[name] == nil {
			return where("the property %s is empty", name)
		}
		if err := s.Properties[name].checkNode(path+"/"+name, depth+1, files, nodes); err != nil {
			return err
		}
	}
	for _, name := range s.Required {
		if _, ok := s.Properties[name]; !ok {
			return where("required names %s, which is not a property", name)
		}
	}
	if s.Items != nil {
		return s.Items.checkNode(path+"/items", depth+1, files, nodes)
	}
	return nil
}

// keywordRule is a keyword in a place it does not belong.
type keywordRule struct {
	wrong func(s *Schema, files bool) bool
	msg   string
}

func (s *Schema) is(types ...string) bool { return slices.Contains(types, s.Type) }

// keywordRules say which keyword belongs to which type, in the order they
// are checked.
var keywordRules = []keywordRule{
	{func(s *Schema, _ bool) bool {
		return (s.Properties != nil || s.Required != nil || s.AdditionalProperties != nil) && !s.is("object")
	}, "properties, required and additionalProperties are for an object"},
	{func(s *Schema, _ bool) bool { return s.Items == nil && s.is("array") }, "an array needs items"},
	{func(s *Schema, _ bool) bool {
		return (s.Items != nil || s.MinItems != nil || s.MaxItems != nil) && !s.is("array")
	}, "items, minItems and maxItems are for an array"},
	{func(s *Schema, _ bool) bool { return (s.MinLength != nil || s.MaxLength != nil) && !s.is("string") }, "minLength and maxLength are for a string"},
	{func(s *Schema, _ bool) bool {
		return (s.Minimum != nil || s.Maximum != nil) && !s.is("integer", "number")
	}, "minimum and maximum are for a number"},
	{func(s *Schema, _ bool) bool { return s.File != nil && !s.is("string") }, "x-legato-file is for a string"},
	{func(s *Schema, _ bool) bool { return s.File != nil && (s.Enum != nil || s.Const != nil) }, "x-legato-file takes no enum or const"},
	{func(s *Schema, files bool) bool { return s.File != nil && !files }, "x-legato-file: only a store tool takes files"},
	{func(s *Schema, _ bool) bool { return s.Truncate && (!s.is("string") || s.MaxLength == nil) }, "x-legato-truncate needs maxLength on a string"},
	{func(s *Schema, _ bool) bool {
		return slices.ContainsFunc([]*int{s.MinLength, s.MaxLength, s.MinItems, s.MaxItems}, func(v *int) bool { return v != nil && *v < 0 })
	}, "a length or a count is never below 0"},
	{func(s *Schema, _ bool) bool { return s.Enum != nil && len(s.Enum) == 0 }, "enum needs values"},
}

// checkKeywords checks that each keyword belongs to the type, and that a
// const and an enum's values are of it.
func (s *Schema) checkKeywords(where func(string, ...any) error, files bool) error {
	for _, rule := range keywordRules {
		if rule.wrong(s, files) {
			return where("%s", rule.msg)
		}
	}
	if s.Const != nil && !scalarOf(s.Type, s.Const) {
		return where("const must be a %s", typeName(s.Type))
	}
	if slices.ContainsFunc(s.Enum, func(v any) bool { return !scalarOf(s.Type, v) }) {
		return where("enum: every value must be a %s", typeName(s.Type))
	}
	return nil
}

func typeName(t string) string {
	if t == "" {
		return "string, number or boolean"
	}
	return t
}

// scalarOf says whether a value written in a schema fits a type; with no
// type, any string, number or boolean does.
func scalarOf(t string, value any) bool {
	switch v := value.(type) {
	case string:
		return t == "" || t == "string"
	case bool:
		return t == "" || t == "boolean"
	case int, int64, float64:
		n, _ := number(v)
		return t == "" || t == "number" || t == "integer" && n == math.Trunc(n)
	}
	return false
}

// ErrBadInput is a tool's input that does not fit its schema.
var ErrBadInput = errors.New("the input does not fit the tool's schema")

// DecodeInput reads a call's input as JSON, numbers as written.
func DecodeInput(raw json.RawMessage) (any, error) {
	if len(bytes.TrimSpace(raw)) == 0 {
		raw = json.RawMessage(`{}`)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return nil, fmt.Errorf("%w: not JSON: %v", ErrBadInput, err)
	}
	if decoder.More() {
		return nil, fmt.Errorf("%w: more than one JSON value", ErrBadInput)
	}
	return value, nil
}

// Checked is input that fits its schema.
type Checked struct {
	// Value is the input, its strings cut where the schema says to and each
	// file replaced by what the file function returned.
	Value any
	// Truncated are the JSON pointers of the strings that were cut.
	Truncated []string
}

// FileFunc is given each file a call names, with its JSON pointer and its
// property's rule, and returns what the input keeps in its place.
type FileFunc func(path, value string, rule FileRule) (any, error)

// Check checks a call's input, from DecodeInput, against the schema. An
// error from file is returned as it is.
func (s *Schema) Check(value any, file FileFunc) (Checked, error) {
	c := checker{file: file}
	out, err := c.value(s, "", value)
	if err != nil {
		var bad inputError
		if errors.As(err, &bad) {
			return Checked{}, fmt.Errorf("%w: %s", ErrBadInput, bad.msg)
		}
		return Checked{}, err
	}
	return Checked{Value: out, Truncated: c.truncated}, nil
}

type inputError struct{ msg string }

func (e inputError) Error() string { return e.msg }

func fail(path, msg string, args ...any) error {
	msg = fmt.Sprintf(msg, args...)
	if path == "" {
		return inputError{msg}
	}
	return inputError{path + ": " + msg}
}

type checker struct {
	file      FileFunc
	truncated []string
}

func (c *checker) value(s *Schema, path string, value any) (any, error) {
	if len(s.OneOf) > 0 {
		return c.oneOf(s, path, value)
	}
	if s.Const != nil && !sameScalar(s.Const, value) {
		return nil, fail(path, "must be %v", s.Const)
	}
	if s.Enum != nil && !slices.ContainsFunc(s.Enum, func(e any) bool { return sameScalar(e, value) }) {
		names := make([]string, 0, len(s.Enum))
		for _, e := range s.Enum {
			names = append(names, fmt.Sprint(e))
		}
		return nil, fail(path, "must be one of %s", strings.Join(names, ", "))
	}
	switch s.Type {
	case "object":
		return c.object(s, path, value)
	case "array":
		return c.array(s, path, value)
	case "string":
		return c.text(s, path, value)
	case "integer", "number":
		return c.number(s, path, value)
	case "boolean":
		if _, ok := value.(bool); !ok {
			return nil, fail(path, "must be true or false")
		}
	}
	return value, nil
}

func (c *checker) object(s *Schema, path string, value any) (any, error) {
	fields, ok := value.(map[string]any)
	if !ok {
		return nil, fail(path, "must be an object")
	}
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if _, ok := s.Properties[name]; !ok {
			return nil, fail(path, "has no property %s", name)
		}
	}
	for _, name := range s.Required {
		if v, ok := fields[name]; !ok || v == nil {
			return nil, fail(path, "%s is required", name)
		}
	}
	out := make(map[string]any, len(fields))
	for _, name := range slices.Sorted(maps.Keys(fields)) {
		if fields[name] == nil {
			// A null is the same as a property left out.
			continue
		}
		v, err := c.value(s.Properties[name], path+"/"+name, fields[name])
		if err != nil {
			return nil, err
		}
		out[name] = v
	}
	return out, nil
}

func (c *checker) array(s *Schema, path string, value any) (any, error) {
	items, ok := value.([]any)
	switch {
	case !ok:
		return nil, fail(path, "must be an array")
	case s.MinItems != nil && len(items) < *s.MinItems:
		return nil, fail(path, "needs at least %s", itemCount(*s.MinItems))
	case s.MaxItems != nil && len(items) > *s.MaxItems:
		return nil, fail(path, "takes at most %s", itemCount(*s.MaxItems))
	}
	out := make([]any, 0, len(items))
	for i, item := range items {
		v, err := c.value(s.Items, fmt.Sprintf("%s/%d", path, i), item)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

func (c *checker) text(s *Schema, path string, value any) (any, error) {
	text, ok := value.(string)
	if !ok {
		return nil, fail(path, "must be a string")
	}
	length := utf8.RuneCountInString(text)
	if s.MinLength != nil && length < *s.MinLength {
		return nil, fail(path, "at least %d characters", *s.MinLength)
	}
	if s.MaxLength != nil && length > *s.MaxLength {
		if !s.Truncate {
			return nil, fail(path, "at most %d characters", *s.MaxLength)
		}
		text = string([]rune(text)[:*s.MaxLength])
		c.truncated = append(c.truncated, path)
	}
	if s.File != nil {
		if strings.TrimSpace(text) == "" {
			return nil, fail(path, "names no file")
		}
		return c.file(path, text, *s.File)
	}
	return text, nil
}

func (c *checker) number(s *Schema, path string, value any) (any, error) {
	n, ok := number(value)
	switch {
	case !ok:
		return nil, fail(path, "must be a number")
	case s.Type == "integer" && n != math.Trunc(n):
		return nil, fail(path, "must be an integer")
	case s.Minimum != nil && n < *s.Minimum:
		return nil, fail(path, "at least %v", *s.Minimum)
	case s.Maximum != nil && n > *s.Maximum:
		return nil, fail(path, "at most %v", *s.Maximum)
	}
	return value, nil
}

// oneOf finds the one form a value fits. When none does, the error is that
// of the form whose const properties the value matches, if one does.
func (c *checker) oneOf(s *Schema, path string, value any) (any, error) {
	var fits []int
	for i, form := range s.OneOf {
		trial := checker{file: KeepFileNames}
		if _, err := trial.value(form, path, value); err == nil {
			fits = append(fits, i)
		}
	}
	switch len(fits) {
	case 1:
		return c.value(s.OneOf[fits[0]], path, value)
	case 0:
		for _, form := range s.OneOf {
			if label, ok := matchesConsts(form, value); ok {
				_, err := (&checker{file: KeepFileNames}).value(form, path, value)
				msg := strings.TrimPrefix(err.Error(), path+": ")
				return nil, inputError{fmt.Sprintf("%s (%s): %s", cmpPath(path), label, msg)}
			}
		}
		return nil, fail(path, "fits none of its %d forms", len(s.OneOf))
	}
	return nil, fail(path, "fits more than one of its forms")
}

func itemCount(n int) string {
	if n == 1 {
		return "1 item"
	}
	return fmt.Sprintf("%d items", n)
}

func cmpPath(path string) string {
	if path == "" {
		return "the input"
	}
	return path
}

// matchesConsts says whether an object's properties equal a form's const
// properties, and names them: "kind image".
func matchesConsts(form *Schema, value any) (string, bool) {
	fields, ok := value.(map[string]any)
	if !ok || form.Type != "object" {
		return "", false
	}
	var label []string
	for _, name := range slices.Sorted(maps.Keys(form.Properties)) {
		property := form.Properties[name]
		if property.Const == nil {
			continue
		}
		if !sameScalar(property.Const, fields[name]) {
			return "", false
		}
		label = append(label, fmt.Sprintf("%s %v", name, property.Const))
	}
	return strings.Join(label, ", "), len(label) > 0
}

func number(value any) (float64, bool) {
	switch v := value.(type) {
	case json.Number:
		n, err := strconv.ParseFloat(string(v), 64)
		return n, err == nil
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	}
	return 0, false
}

// sameScalar compares a value a schema names with one a call gave.
func sameScalar(a, b any) bool {
	if x, ok := number(a); ok {
		y, ok := number(b)
		return ok && x == y
	}
	return a == b
}

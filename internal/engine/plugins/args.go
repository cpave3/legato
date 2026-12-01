package plugins

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// The types of an action's argument.
const (
	// ArgCommit is a commit's full name, in hexadecimal.
	ArgCommit = "commit"
	ArgString = "string"
	ArgBool   = "bool"
	// ArgChoice is one of the argument's choices.
	ArgChoice = "choice"
)

// maxStringArg bounds a string argument, in bytes.
const maxStringArg = 4096

// Arg is an argument of an action.
type Arg struct {
	Type     string
	Required bool
	Choices  []string
}

var (
	argName    = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
	commitName = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
)

func args(raw map[string]rawArg) (map[string]Arg, error) {
	out := make(map[string]Arg, len(raw))
	for _, name := range sortedKeys(raw) {
		r := raw[name]
		if !argName.MatchString(name) {
			return nil, fmt.Errorf("args: the name %q must be lowercase letters, digits and underscores", name)
		}
		switch {
		case !slices.Contains([]string{ArgCommit, ArgString, ArgBool, ArgChoice}, r.Type):
			return nil, fmt.Errorf("args.%s: the type %q must be commit, string, bool or choice", name, r.Type)
		case r.Type == ArgChoice && len(r.Choices) == 0:
			return nil, fmt.Errorf("args.%s: a choice needs choices", name)
		case r.Type != ArgChoice && len(r.Choices) > 0:
			return nil, fmt.Errorf("args.%s: only a choice has choices", name)
		}
		out[name] = Arg(r)
	}
	return out, nil
}

// ErrBadArgs are arguments an action does not take.
var ErrBadArgs = errors.New("the action does not take these arguments")

// Check checks the arguments a page gave, and returns their values. An
// argument left out or null is not in them.
func (a Action) Check(given map[string]json.RawMessage) (map[string]any, error) {
	values := map[string]any{}
	for _, name := range sortedKeys(given) {
		arg, ok := a.Args[name]
		if !ok {
			return nil, fmt.Errorf("%w: it has no argument %q", ErrBadArgs, name)
		}
		if string(given[name]) == "null" {
			continue
		}
		value, err := arg.value(given[name])
		if err != nil {
			return nil, fmt.Errorf("%w: %s %v", ErrBadArgs, name, err)
		}
		values[name] = value
	}
	for _, name := range sortedKeys(a.Args) {
		if _, ok := values[name]; !ok && a.Args[name].Required {
			return nil, fmt.Errorf("%w: %s is required", ErrBadArgs, name)
		}
	}
	return values, nil
}

func (a Arg) value(raw json.RawMessage) (any, error) {
	if a.Type == ArgBool {
		var b bool
		if json.Unmarshal(raw, &b) != nil {
			return nil, errors.New("must be true or false")
		}
		return b, nil
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return nil, errors.New("must be a string")
	}
	switch {
	case a.Type == ArgCommit && !commitName.MatchString(s):
		return nil, errors.New("must be a commit's full name")
	case a.Type == ArgChoice && !slices.Contains(a.Choices, s):
		return nil, fmt.Errorf("must be one of %s", strings.Join(a.Choices, ", "))
	case len(s) > maxStringArg:
		return nil, fmt.Errorf("is longer than %d bytes", maxStringArg)
	}
	return s, nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

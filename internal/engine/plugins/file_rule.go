package plugins

import (
	"errors"
	"fmt"
	"maps"
	"mime"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// The bounds of a file a tool takes (LEG-1045).
const (
	// DefaultFileBytes is what a file property takes when it names no
	// max_bytes: what x-legato-file: true has always meant.
	DefaultFileBytes int64 = 10 << 20
	// MaxFileBytes is the most any file property may take.
	MaxFileBytes int64 = 512 << 20
	maxAccept          = 16
)

// FileRule is what one file property takes: x-legato-file: true is the zero
// rule (any type, DefaultFileBytes), and a mapping names accept (media types,
// a type/* wildcard allowed) and max_bytes (at most MaxFileBytes).
type FileRule struct {
	Accept   []string `yaml:"accept" json:"accept,omitempty"`
	MaxBytes int64    `yaml:"max_bytes" json:"max_bytes,omitempty"`
}

// A media type as a rule names it: lower case, no parameters; the subtype
// may be *.
var mediaRange = regexp.MustCompile(`^[a-z0-9][a-z0-9!#$&^_.+-]{0,63}/(\*|[a-z0-9][a-z0-9!#$&^_.+-]{0,63})$`)

// UnmarshalYAML reads x-legato-file: true, or a mapping of accept and
// max_bytes, which names no other key.
func (r *FileRule) UnmarshalYAML(node *yaml.Node) error {
	switch node.Kind {
	case yaml.ScalarNode:
		var on bool
		if err := node.Decode(&on); err != nil || !on {
			return errors.New("x-legato-file is true, or a mapping of accept and max_bytes")
		}
		*r = FileRule{}
		return nil
	case yaml.MappingNode:
		for i := 0; i < len(node.Content); i += 2 {
			if key := node.Content[i].Value; key != "accept" && key != "max_bytes" {
				return fmt.Errorf("x-legato-file: field %s not found: it takes accept and max_bytes", key)
			}
		}
		type plain FileRule
		var out plain
		if err := node.Decode(&out); err != nil {
			return fmt.Errorf("x-legato-file: %v", err)
		}
		*r = FileRule(out)
		return nil
	}
	return errors.New("x-legato-file is true, or a mapping of accept and max_bytes")
}

// check says what is wrong with a rule.
func (r FileRule) check() error {
	switch {
	case r.MaxBytes < 0:
		return errors.New("max_bytes is never below 0")
	case r.MaxBytes > MaxFileBytes:
		return fmt.Errorf("max_bytes is at most %d (%d MiB)", MaxFileBytes, MaxFileBytes>>20)
	case len(r.Accept) > maxAccept:
		return fmt.Errorf("accept names at most %d media types", maxAccept)
	}
	for _, t := range r.Accept {
		if !mediaRange.MatchString(t) {
			return fmt.Errorf("accept: %q is not a media type such as video/mp4 or image/*", t)
		}
	}
	return nil
}

// Limit is the most bytes a file of this property may have.
func (r FileRule) Limit() int64 {
	if r.MaxBytes > 0 {
		return r.MaxBytes
	}
	return DefaultFileBytes
}

// Accepts says whether a file of a media type, as sniffed (parameters
// allowed), fits the rule. A rule that names no types takes any.
func (r FileRule) Accepts(mediaType string) bool {
	if len(r.Accept) == 0 {
		return true
	}
	base, _, err := mime.ParseMediaType(mediaType)
	if err != nil {
		return false
	}
	top, _, _ := strings.Cut(base, "/")
	return slices.ContainsFunc(r.Accept, func(t string) bool { return t == base || t == top+"/*" })
}

// note says what the rule takes, for the agent.
func (r FileRule) note() string {
	size := fmt.Sprintf("at most %d MiB", r.Limit()>>20)
	if len(r.Accept) == 0 {
		return "Any type, " + size + "."
	}
	return "Takes " + strings.Join(r.Accept, ", ") + ", " + size + "."
}

// KeepFileNames is a FileFunc that keeps each file's name as given: for
// checking input with nothing copied.
func KeepFileNames(_, value string, _ FileRule) (any, error) { return value, nil }

// LargestFile is the most bytes any file property of a schema takes; 0
// when it takes no files.
func (s *Schema) LargestFile() int64 {
	if s == nil {
		return 0
	}
	var most int64
	if s.File != nil {
		most = s.File.Limit()
	}
	children := append(append([]*Schema{s.Items}, s.OneOf...), slices.Collect(maps.Values(s.Properties))...)
	for _, c := range children {
		most = max(most, c.LargestFile())
	}
	return most
}

// LargestFile is the most bytes any file one of the plugin's tools takes.
func (p Plugin) LargestFile() int64 {
	var most int64
	for _, t := range p.Tools {
		most = max(most, t.Input.LargestFile())
	}
	return most
}

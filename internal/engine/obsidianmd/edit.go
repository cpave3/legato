package obsidianmd

import (
	"bytes"
	"errors"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// ErrBrokenFrontmatter refuses an edit of frontmatter that cannot be read:
// it does not parse, is not a mapping, or repeats a key. A block that
// cannot be read is never rewritten.
var ErrBrokenFrontmatter = errors.New("frontmatter cannot be read")

// Field is one top-level frontmatter key to set.
type Field struct {
	Key string
	// Value is the key's new value; nil is refused (an edit never deletes
	// a key).
	Value *yaml.Node
	// OnlyIfMissing leaves a key that exists alone.
	OnlyIfMissing bool
}

// KV is one key of a [Map].
type KV struct {
	Key   string
	Value *yaml.Node
}

// Str is a string value; yaml.v3 quotes it when it would read as another
// type ("2026", "true").
func Str(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s}
}

// List is a block-style list of strings.
func List(items ...string) *yaml.Node {
	list := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, item := range items {
		list.Content = append(list.Content, Str(item))
	}
	return list
}

// Map is a block-style mapping with its keys in the order given.
func Map(pairs ...KV) *yaml.Node {
	mapping := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, pair := range pairs {
		mapping.Content = append(mapping.Content, Str(pair.Key), pair.Value)
	}
	return mapping
}

// EditFrontmatter sets top-level frontmatter keys and leaves every other
// key with its order, value and comments (see the package doc for what the
// re-encoding may lose). A key that exists keeps its place and its value's
// line comment; a new key goes at the end; when set names a key twice the
// last wins. A file with no frontmatter gets one at the top, after a BOM,
// with the file's line ending. The body is untouched, and an edit that
// changes nothing, or an empty set, returns src as it is.
func EditFrontmatter(src []byte, set []Field) ([]byte, error) {
	if len(set) == 0 {
		return src, nil
	}
	for _, field := range set {
		if field.Key == "" {
			return nil, errors.New("a frontmatter field has no key")
		}
		if field.Value == nil {
			return nil, fmt.Errorf("frontmatter field %q has no value", field.Key)
		}
	}
	fm := findBlock(src)
	document := &yaml.Node{Kind: yaml.DocumentNode}
	mapping := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	document.Content = []*yaml.Node{mapping}
	var kept []byte // a block of only comments, which yaml.v3 does not keep
	body, closing := src[fm.bom:], "\n"
	if fm.crlf {
		closing = "\r\n"
	}
	if fm.present {
		block := src[fm.start:fm.end]
		var err error
		document, mapping, err = readFrontmatter(block)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", ErrBrokenFrontmatter, err)
		}
		if len(mapping.Content) == 0 && len(bytes.TrimSpace(block)) > 0 {
			kept = block
		}
		closeLine := src[fm.end:fm.bodyStart]
		closing = string(closeLine[len(bytes.TrimRight(closeLine, "\r\n")):])
		body = src[fm.bodyStart:]
	}
	changed, dropped := setFields(mapping, set)
	if !changed {
		return src, nil
	}
	if err := (&aliasCopier{dropped: dropped, path: map[*yaml.Node]bool{}}).expand(mapping); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBrokenFrontmatter, err)
	}
	mapping.Style &^= yaml.FlowStyle
	var encoded bytes.Buffer
	encoder := yaml.NewEncoder(&encoded)
	encoder.SetIndent(2)
	if err := encoder.Encode(document); err != nil {
		return nil, fmt.Errorf("encode frontmatter: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("encode frontmatter: %w", err)
	}
	newline := "\n"
	if fm.crlf {
		newline = "\r\n"
	}
	var out bytes.Buffer
	out.Write(src[:fm.bom])
	out.WriteString("---" + newline)
	out.Write(kept)
	out.WriteString(strings.ReplaceAll(encoded.String(), "\n", newline))
	out.WriteString("---" + closing)
	out.Write(body)
	return out.Bytes(), nil
}

// setFields sets the fields in a mapping and reports whether any changed
// it, and the nodes of the values it replaced.
func setFields(mapping *yaml.Node, set []Field) (changed bool, dropped map[*yaml.Node]bool) {
	dropped = map[*yaml.Node]bool{}
	for _, field := range set {
		value := *field.Value
		index := -1
		for i := 0; i+1 < len(mapping.Content); i += 2 {
			if mapping.Content[i].Value == field.Key {
				index = i + 1
				break
			}
		}
		switch {
		case index < 0:
			mapping.Content = append(mapping.Content, Str(field.Key), &value)
		case field.OnlyIfMissing:
			continue
		default:
			if value.LineComment == "" {
				value.LineComment = mapping.Content[index].LineComment
			}
			markAll(mapping.Content[index], dropped)
			mapping.Content[index] = &value
		}
		changed = true
	}
	return changed, dropped
}

// markAll adds a node and every node under it to a set.
func markAll(n *yaml.Node, set map[*yaml.Node]bool) {
	set[n] = true
	for _, c := range n.Content {
		markAll(c, set)
	}
}

// maxCopied bounds how many nodes copying aliases may make, so aliases
// nested in aliases cannot grow a small block into a huge one.
const maxCopied = 10000

// Materialize is a copy of a node, to set as a field's value, with every
// alias in it replaced by a copy of what it refers to and no anchors, so
// it names no anchor of the block it came from. The node is not changed.
// An alias inside its own anchor, or a copy of over 10,000 nodes, is an
// error.
func Materialize(n *yaml.Node) (*yaml.Node, error) {
	holder := &yaml.Node{Content: []*yaml.Node{unanchored(n)}}
	if err := (&aliasCopier{all: true, path: map[*yaml.Node]bool{}}).expand(holder); err != nil {
		return nil, err
	}
	return holder.Content[0], nil
}

// aliasCopier replaces each alias to a node of a replaced value (or, with
// all, every alias) with a copy of that node without anchors, so the block
// never names an anchor it no longer has. An alias inside the node it
// refers to cannot be copied.
type aliasCopier struct {
	all     bool
	dropped map[*yaml.Node]bool
	path    map[*yaml.Node]bool // the targets being copied, outermost first
	copied  int
}

func (a *aliasCopier) expand(n *yaml.Node) error {
	for i, c := range n.Content {
		if c.Kind != yaml.AliasNode || !a.all && !a.dropped[c.Alias] {
			if err := a.expand(c); err != nil {
				return err
			}
			continue
		}
		if a.path[c.Alias] {
			return fmt.Errorf("the alias *%s is inside its own anchor", c.Value)
		}
		copied := unanchored(c.Alias)
		if a.copied += count(copied); a.copied > maxCopied {
			return fmt.Errorf("copying the aliases of a replaced value makes over %d nodes", maxCopied)
		}
		n.Content[i] = copied
		a.path[c.Alias] = true
		err := a.expand(copied)
		delete(a.path, c.Alias)
		if err != nil {
			return err
		}
	}
	return nil
}

// count is how many nodes a node is, with everything under it.
func count(n *yaml.Node) int {
	total := 1
	for _, c := range n.Content {
		total += count(c)
	}
	return total
}

// unanchored copies a node and everything under it, without anchors.
func unanchored(n *yaml.Node) *yaml.Node {
	c := *n
	c.Anchor = ""
	c.Content = make([]*yaml.Node, len(n.Content))
	for i, child := range n.Content {
		c.Content[i] = unanchored(child)
	}
	return &c
}

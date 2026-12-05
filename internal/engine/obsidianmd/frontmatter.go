package obsidianmd

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
	"gopkg.in/yaml.v3"
)

var bom = []byte("\ufeff")

// errNotMapping is the FrontmatterErr of a block that parses but is not a
// mapping (a scalar or a list).
var errNotMapping = errors.New("frontmatter is not a mapping")

// block is where a file's frontmatter is, when it has one.
type block struct {
	// bom is the length of a leading UTF-8 BOM: 0 or 3.
	bom int
	// present reports a frontmatter block: the first line, after the BOM,
	// is "---" and a later line is "---".
	present bool
	// start and end bound the YAML between the delimiter lines.
	start, end int
	// bodyStart is where the body begins: after the newline that ends the
	// closing delimiter, or the end of the file.
	bodyStart int
	// bodyLine is the 1-based line the body begins on.
	bodyLine int
	// crlf reports a first line that ends in CRLF.
	crlf bool
}

// findBlock applies Obsidian's frontmatter rule (Obsidian Help ›
// Properties): the first line, after an optional BOM, is exactly "---" and a
// later line is exactly "---". Trailing spaces or tabs and a CR on a
// delimiter line are allowed. Without a closing line the "---" is a
// thematic break and there is no frontmatter.
func findBlock(src []byte) block {
	b := block{bodyLine: 1}
	if bytes.HasPrefix(src, bom) {
		b.bom = len(bom)
	}
	b.bodyStart = b.bom
	firstEnd := bytes.IndexByte(src[b.bom:], '\n')
	if firstEnd < 0 {
		return b
	}
	firstEnd += b.bom
	b.crlf = firstEnd > b.bom && src[firstEnd-1] == '\r'
	if !isDelimiter(src[b.bom:firstEnd]) {
		return b
	}
	line := 2
	for at := firstEnd + 1; at < len(src); line++ {
		end := bytes.IndexByte(src[at:], '\n')
		next := len(src)
		if end >= 0 {
			end += at
			next = end + 1
		} else {
			end = len(src)
		}
		if isDelimiter(src[at:end]) {
			b.present = true
			b.start, b.end = firstEnd+1, at
			b.bodyStart = next
			b.bodyLine = line + 1
			return b
		}
		at = next
	}
	return b
}

func isDelimiter(line []byte) bool {
	return string(bytes.TrimRight(line, " \t\r")) == "---"
}

// HasFrontmatter reports whether body begins with a frontmatter block, by
// the same rule [Parse] applies, whether or not the block parses.
func HasFrontmatter(body string) bool {
	return findBlock([]byte(body)).present
}

// readFrontmatter reads a frontmatter block's YAML (JSON is a flow mapping
// to YAML) into its document and top-level mapping. An empty block, or one
// of only comments, is an empty document (Kind 0) with an empty mapping.
func readFrontmatter(src []byte) (document, mapping *yaml.Node, err error) {
	document = &yaml.Node{}
	if err := yaml.Unmarshal(src, document); err != nil {
		return nil, nil, err
	}
	if document.Kind == 0 || len(document.Content) == 0 {
		mapping = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		return &yaml.Node{Kind: yaml.DocumentNode, Content: []*yaml.Node{mapping}}, mapping, nil
	}
	mapping = document.Content[0]
	if mapping.Kind != yaml.MappingNode {
		return nil, nil, errNotMapping
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		key := mapping.Content[i].Value
		if seen[key] {
			return nil, nil, fmt.Errorf("duplicate key %q", key)
		}
		seen[key] = true
	}
	return document, mapping, nil
}

// lookup returns the value of a top-level key, matched case-sensitively.
func lookup(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return resolve(mapping.Content[i+1])
		}
	}
	return nil
}

func resolve(node *yaml.Node) *yaml.Node {
	if node != nil && node.Kind == yaml.AliasNode {
		return node.Alias
	}
	return node
}

// listItems reads a property that is a list or a scalar: a list gives its
// scalar items whole, a scalar is split with split. Null values, maps and
// nested lists give nothing.
func listItems(node *yaml.Node, split func(string) []string) []string {
	node = resolve(node)
	if node == nil {
		return nil
	}
	switch node.Kind {
	case yaml.SequenceNode:
		var items []string
		for _, item := range node.Content {
			item = resolve(item)
			if item != nil && item.Kind == yaml.ScalarNode && item.ShortTag() != "!!null" {
				items = append(items, item.Value)
			}
		}
		return items
	case yaml.ScalarNode:
		if node.ShortTag() == "!!null" {
			return nil
		}
		return split(node.Value)
	}
	return nil
}

// frontmatterTags reads the tags property (Obsidian Help › Properties,
// Tags): a list gives one tag per item, a scalar is split on commas and
// white space. A leading # is stripped; tags that break the inline rules
// are dropped.
func frontmatterTags(mapping *yaml.Node, tags *tagSet) {
	items := listItems(lookup(mapping, "tags"), func(s string) []string {
		return strings.FieldsFunc(s, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
	})
	for _, item := range items {
		if tag, ok := validTag(strings.TrimPrefix(item, "#")); ok {
			tags.add(tag)
		}
	}
}

// frontmatterAliases reads the aliases property (Obsidian Help ›
// Properties): a list, or a comma-separated scalar. Each is trimmed and
// NFC-normalised; empty items and repeats are dropped.
func frontmatterAliases(mapping *yaml.Node) []string {
	items := listItems(lookup(mapping, "aliases"), func(s string) []string {
		return strings.Split(s, ",")
	})
	var aliases []string
	seen := map[string]bool{}
	for _, item := range items {
		alias := norm.NFC.String(strings.TrimSpace(item))
		if alias == "" || seen[alias] {
			continue
		}
		seen[alias] = true
		aliases = append(aliases, alias)
	}
	return aliases
}

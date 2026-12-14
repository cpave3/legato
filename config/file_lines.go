package config

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// fileLines maps each dotted path config.yaml gives a value to the line of
// its key, and each mapping in a list to the line it starts on, by
// path[field=value] for every scalar field it has (the value lower-cased).
// It is best effort: a file that does not parse has none.
func fileLines(data []byte) map[string]int {
	lines := map[string]int{}
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return lines
	}
	walkLines(lines, "", doc.Content[0])
	return lines
}

// keep records key's line unless an earlier one is kept.
func keepLine(lines map[string]int, key string, line int) {
	if _, seen := lines[key]; !seen {
		lines[key] = line
	}
}

func walkLines(lines map[string]int, prefix string, n *yaml.Node) {
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key := n.Content[i].Value
			if prefix != "" {
				key = prefix + "." + key
			}
			keepLine(lines, key, n.Content[i].Line)
			walkLines(lines, key, n.Content[i+1])
		}
	case yaml.SequenceNode:
		for _, item := range n.Content {
			itemLines(lines, prefix, item)
		}
	}
}

// itemLines records a list item that is a mapping by each of its scalar
// fields: path[field=value].
func itemLines(lines map[string]int, prefix string, item *yaml.Node) {
	if item.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(item.Content); i += 2 {
		if v := item.Content[i+1]; v.Kind == yaml.ScalarNode {
			keepLine(lines, prefix+"["+item.Content[i].Value+"="+strings.ToLower(v.Value)+"]", item.Line)
		}
	}
}

// FileLine is the line of config.yaml that gives key, or the nearest key
// above it that does (a list, a section given as a whole); 0 when the file
// gives none.
func (c *Config) FileLine(key string) int {
	for k := key; k != ""; {
		if line := c.lines[k]; line > 0 {
			return line
		}
		i := strings.LastIndex(k, ".")
		if i < 0 {
			break
		}
		k = k[:i]
	}
	return 0
}

// FileEntryLine is the line of config.yaml an entry of list starts on, by
// its name; 0 when the file has none.
func (c *Config) FileEntryLine(list, name string) int {
	l, ok := LookupEntryList(list)
	if !ok {
		return 0
	}
	if l.NameField == "" {
		return c.lines[list+"."+name]
	}
	return c.lines[list+"["+l.NameField+"="+strings.ToLower(name)+"]"]
}

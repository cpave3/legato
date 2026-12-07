package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/obsidianmd"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"gopkg.in/yaml.v3"
)

// A knowledge page on disk is its frontmatter block, one blank line, then
// the body, ending in a newline. See docs/ai/knowledge.md § The page.

// defaultKnowledgeFolder holds a page created with no folder.
const defaultKnowledgeFolder = "general"

// obsidianDateTime is Obsidian's own date-and-time property form: local
// time with no offset.
const obsidianDateTime = "2006-01-02T15:04:05"

// newPagePath is Folder/Name.md and the page's name: Name defaults to
// Title (see pageName), with one .md (any case) dropped; Folder defaults to
// the actor's repository, else general.
func newPagePath(actor KnowledgeActor, in CreatePage) (path, name string, err error) {
	if strings.TrimSpace(trimMD(in.Name)) == "" && strings.TrimSpace(trimMD(in.Title)) == "" {
		return "", "", knowledgeErr(KnowledgeInvalidInput, "a page needs a title or a name")
	}
	name, err = pageName(in)
	if err != nil {
		return "", "", err
	}
	folder := strings.TrimSuffix(in.Folder, "/")
	if folder == "" {
		folder = defaultPageFolder(actor)
	}
	return folder + "/" + name + ".md", name, nil
}

// trimMD drops one .md, in any case.
func trimMD(name string) string {
	if len(name) >= 3 && strings.EqualFold(name[len(name)-3:], ".md") {
		return name[:len(name)-3]
	}
	return name
}

// pageTags strips each tag's leading #, refuses one that is empty or that
// Obsidian would not read as a tag, and drops repeats by folded form,
// keeping the first spelling.
func pageTags(in []string) ([]string, error) {
	tags := []string{}
	seen := map[string]bool{}
	for _, raw := range in {
		tag := strings.TrimPrefix(strings.TrimSpace(raw), "#")
		if tag == "" || !isObsidianTag(tag) {
			return nil, knowledgeErr(KnowledgeInvalidInput, fmt.Sprintf("%q is not a tag Obsidian reads: use letters, numbers, _, - and /, with at least one letter", raw))
		}
		key := obsidianvault.Fold(tag)
		if seen[key] {
			continue
		}
		seen[key] = true
		tags = append(tags, tag)
	}
	return tags, nil
}

// isObsidianTag says obsidianmd reads tag, as written, as a tag of a page
// whose tags property lists it: its rules are the one place they live.
func isObsidianTag(tag string) bool {
	src, err := obsidianmd.EditFrontmatter(nil, []obsidianmd.Field{{Key: "tags", Value: obsidianmd.List(tag)}})
	if err != nil {
		return false
	}
	doc := obsidianmd.Parse(src)
	return len(doc.Tags) == 1 && doc.Tags[0].Display == tag
}

// composePage is a new page: Legato's frontmatter, a blank line, the body.
// created_by and updated_by are both the writer's; aliases is left out
// when there are none.
func composePage(now time.Time, attribution func() []obsidianmd.KV, tags, aliases []string, body string) ([]byte, error) {
	stamp := updatedStamp(now)
	fields := []obsidianmd.Field{
		{Key: "created", Value: stamp},
		{Key: "updated", Value: stamp},
		{Key: "tags", Value: obsidianmd.List(tags...)},
	}
	if len(aliases) > 0 {
		fields = append(fields, obsidianmd.Field{Key: "aliases", Value: obsidianmd.List(aliases...)})
	}
	fields = append(fields, obsidianmd.Field{Key: "legato", Value: obsidianmd.Map(
		obsidianmd.KV{Key: "created_by", Value: obsidianmd.Map(attribution()...)},
		obsidianmd.KV{Key: "updated_by", Value: obsidianmd.Map(attribution()...)},
	)})
	front, err := obsidianmd.EditFrontmatter(nil, fields)
	if err != nil {
		return nil, err
	}
	content := append(front, '\n')
	if body != "" {
		content = append(content, body...)
		if !strings.HasSuffix(body, "\n") {
			content = append(content, '\n')
		}
	}
	return content, nil
}

// plainScalar is a scalar written as it is, unquoted.
func plainScalar(s string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Value: s}
}

// viewOf is what Read returns of a page.
func viewOf(file KnowledgeFile) KnowledgePageView {
	doc := obsidianmd.Parse(file.Bytes)
	view := KnowledgePageView{
		Path:    file.Path,
		Version: file.Version,
		Title:   trimMD(path.Base(file.Path)),
		Tags:    []string{},
		Body:    pageBody(doc, file.Bytes),
	}
	for _, tag := range doc.Tags {
		view.Tags = append(view.Tags, tag.Display)
	}
	view.Frontmatter, view.FrontmatterError = frontmatterOf(doc)
	return view
}

// frontmatterOf is a page's frontmatter as JSON-able values, or why it
// cannot be read: its block does not parse, or its aliases loop or
// multiply. A page with no frontmatter gives neither.
func frontmatterOf(doc obsidianmd.Doc) (map[string]any, string) {
	if doc.FrontmatterErr != nil {
		return nil, doc.FrontmatterErr.Error()
	}
	if doc.Frontmatter == nil {
		return nil, ""
	}
	v, err := frontmatterJSON(doc.Frontmatter)
	if err != nil {
		return nil, err.Error()
	}
	m, _ := v.(map[string]any)
	return m, ""
}

// pageBody is the text after the frontmatter, with the one blank line a
// write puts after it removed; the whole file when it has none.
func pageBody(doc obsidianmd.Doc, src []byte) string {
	if !obsidianmd.HasFrontmatter(string(src)) {
		return doc.Body
	}
	if rest, ok := strings.CutPrefix(doc.Body, "\r\n"); ok {
		return rest
	}
	return strings.TrimPrefix(doc.Body, "\n")
}

// maxFrontmatterNodes bounds how many nodes frontmatterJSON makes, so
// aliases nested in aliases cannot grow a small block into a huge value.
const maxFrontmatterNodes = 10000

// Frontmatter frontmatterJSON refuses to expand.
var (
	errFrontmatterCycle   = errors.New("frontmatter: an alias refers to the value that holds it")
	errFrontmatterTooMany = fmt.Errorf("frontmatter: aliases expand to more than %d values", maxFrontmatterNodes)
)

// frontmatterJSON turns YAML into JSON-able values: scalars tagged !!int,
// !!float, !!bool or !!null become numbers, booleans and null; every
// other scalar, timestamps included, is the string as written. An alias
// is expanded, unless it refers to a value that holds it or the aliases
// expand past maxFrontmatterNodes.
func frontmatterJSON(n *yaml.Node) (any, error) {
	c := frontmatterConverter{holding: map[*yaml.Node]bool{}}
	return c.value(n)
}

type frontmatterConverter struct {
	holding map[*yaml.Node]bool // the alias targets being expanded
	made    int
}

func (c *frontmatterConverter) value(n *yaml.Node) (any, error) {
	if c.made++; c.made > maxFrontmatterNodes {
		return nil, errFrontmatterTooMany
	}
	switch n.Kind {
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return c.value(n.Content[0])
	case yaml.AliasNode:
		return c.alias(n.Alias)
	case yaml.MappingNode:
		return c.mapping(n)
	case yaml.SequenceNode:
		return c.sequence(n)
	}
	return scalarValue(n), nil
}

func (c *frontmatterConverter) alias(target *yaml.Node) (any, error) {
	if c.holding[target] {
		return nil, errFrontmatterCycle
	}
	c.holding[target] = true
	defer delete(c.holding, target)
	return c.value(target)
}

func (c *frontmatterConverter) mapping(n *yaml.Node) (any, error) {
	m := make(map[string]any, len(n.Content)/2)
	for i := 0; i+1 < len(n.Content); i += 2 {
		v, err := c.value(n.Content[i+1])
		if err != nil {
			return nil, err
		}
		m[n.Content[i].Value] = v
	}
	return m, nil
}

func (c *frontmatterConverter) sequence(n *yaml.Node) (any, error) {
	list := make([]any, 0, len(n.Content))
	for _, item := range n.Content {
		v, err := c.value(item)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, nil
}

func scalarValue(n *yaml.Node) any {
	switch n.ShortTag() {
	case "!!null":
		return nil
	case "!!bool":
		var b bool
		if n.Decode(&b) == nil {
			return b
		}
	case "!!int":
		var i int64
		if n.Decode(&i) == nil {
			return i
		}
	case "!!float":
		var f float64
		if n.Decode(&f) == nil && !math.IsInf(f, 0) && !math.IsNaN(f) {
			return f
		}
	}
	return n.Value
}

// URLFor is the obsidian:// link of a page at path under the knowledge
// root as configured now, "" when there is no usable root.
func (s *KnowledgeService) URLFor(ctx context.Context, path string) string {
	root, err := s.root(ctx)
	if err != nil {
		return ""
	}
	return root.pageURL(path)
}

// pageURL opens a page in Obsidian: the vault folder's name, and the path
// from the vault's top without .md, each encoded as JavaScript's
// encodeURIComponent does.
func (r knowledgeRoot) pageURL(pagePath string) string {
	file := trimMD(pagePath)
	if r.folder != "" {
		file = r.folder + "/" + file
	}
	return "obsidian://open?vault=" + encodeURIComponent(r.vaultName) + "&file=" + encodeURIComponent(file)
}

// encodeURIComponent escapes every byte but A–Z a–z 0–9 - _ . ! ~ * ' ( ).
func encodeURIComponent(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || strings.IndexByte("-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		b.WriteString("%" + strings.ToUpper(strconv.FormatInt(int64(c)|0x100, 16)[1:]))
	}
	return b.String()
}

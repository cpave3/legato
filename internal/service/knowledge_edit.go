package service

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/cpave3/legato/internal/engine/obsidianmd"
	"gopkg.in/yaml.v3"
)

// Edits and appends (LEG-837): an agent rewrites the body of a page it
// read, at the version it read, or adds a dated section to its end. Both
// refresh updated and legato.updated_by and keep every other property. See
// docs/ai/knowledge.md § Editing and appending.

// KnowledgeFrontmatterInvalid refuses a write to a page whose frontmatter
// cannot be read: Legato never rewrites a block it cannot read.
const KnowledgeFrontmatterInvalid = "frontmatter_invalid"

// Messages of a version_conflict.
const (
	editConflictMessage   = "the page changed since you read it"
	appendConflictMessage = "the page kept changing while appending; try again"
)

// EditPage replaces a page's body. Version is the one the page was read
// at. Tags, when not nil, replaces the tags list (an empty list clears it).
// Kind is the write's kind in knowledge_writes: edit when empty, replace
// for the knowledge.write step's (LEG-845).
type EditPage struct {
	Path, Version, Body string
	Tags                *[]string
	Kind                string
}

// AppendPage adds a section to the end of a page. Marker, when given, ends
// the section's heading line (the knowledge.write step's).
type AppendPage struct {
	Path, Text, Marker string
}

// Edit replaces the body of a page that is still the version given. A page
// that changed is version_conflict with its version and body now, and is
// left as it is.
func (s *KnowledgeService) Edit(ctx context.Context, actor KnowledgeActor, in EditPage) (WrittenPage, error) {
	root, err := s.root(ctx)
	if err != nil {
		return WrittenPage{}, err
	}
	if in.Version == "" {
		return WrittenPage{}, knowledgeErr(KnowledgeInvalidInput, "version is empty: read the page first")
	}
	var tags *[]string
	if in.Tags != nil {
		given, err := pageTags(withoutEmptyTags(*in.Tags))
		if err != nil {
			return WrittenPage{}, err
		}
		tags = &given
	}
	if err := checkBody(in.Body); err != nil {
		return WrittenPage{}, err
	}
	unlock, err := s.lockWrites()
	if err != nil {
		return WrittenPage{}, err
	}
	defer unlock()
	file, err := readSteady(root.driver, in.Path)
	if err != nil {
		return WrittenPage{}, namedAsAsked(err, in.Path)
	}
	if file.Version != in.Version {
		return WrittenPage{}, &KnowledgeError{
			Code: KnowledgeVersionConflict, Message: editConflictMessage,
			Path: file.Path, Version: file.Version, Body: pageBody(obsidianmd.Parse(file.Bytes), file.Bytes),
		}
	}
	content, err := s.editedPage(file.Bytes, actor, tags, in.Body)
	if err != nil {
		return WrittenPage{}, err
	}
	if err := checkPageSize(content); err != nil {
		return WrittenPage{}, err
	}
	written, err := root.driver.Replace(file.Path, content, file.Version)
	var kerr *KnowledgeError
	if errors.As(err, &kerr) && kerr.Code == KnowledgeVersionConflict {
		// Obsidian, which does not take Legato's lock, saved in between.
		kerr.Message, kerr.Path = editConflictMessage, file.Path
	}
	if err != nil {
		return WrittenPage{}, err
	}
	written.Bytes = content
	return s.recordWrite(ctx, root, actor, cmp.Or(in.Kind, "edit"), file.Version, written)
}

// editedPage is a page with its frontmatter refreshed and its body
// replaced: the frontmatter, one blank line, then the body ending in a
// newline, in the file's line ending.
func (s *KnowledgeService) editedPage(src []byte, actor KnowledgeActor, tags *[]string, body string) ([]byte, error) {
	refreshed, oldBody, err := s.refreshFrontmatter(src, actor, tags)
	if err != nil {
		return nil, err
	}
	nl := lineEnding(src)
	out := refreshed[:len(refreshed)-len(oldBody)]
	if !bytes.HasSuffix(out, []byte("\n")) {
		out = append(out, nl...)
	}
	out = append(out, nl...)
	if body != "" {
		out = append(out, withLineEnding(body, nl)...)
		if !bytes.HasSuffix(out, []byte("\n")) {
			out = append(out, nl...)
		}
	}
	return out, nil
}

// refreshFrontmatter sets updated and legato.updated_by (and tags, when
// given), keeping every other property; a page with no frontmatter gets a
// block of those alone. It returns the page with the body untouched, and
// that body. A block that cannot be read is frontmatter_invalid.
func (s *KnowledgeService) refreshFrontmatter(src []byte, actor KnowledgeActor, tags *[]string) (page []byte, body string, err error) {
	doc := obsidianmd.Parse(src)
	if doc.FrontmatterErr != nil {
		return nil, "", frontmatterInvalid(doc.FrontmatterErr)
	}
	legato, err := legatoUpdatedBy(doc.Frontmatter, obsidianmd.Map(s.attribution(actor)...))
	if err != nil {
		return nil, "", err
	}
	fields := []obsidianmd.Field{
		{Key: "updated", Value: updatedStamp(s.opts.Now())},
		{Key: "legato", Value: legato},
	}
	if tags != nil {
		// A tags key the page lacks goes after Legato's.
		fields = append(fields, obsidianmd.Field{Key: "tags", Value: obsidianmd.List(*tags...)})
	}
	page, err = obsidianmd.EditFrontmatter(src, fields)
	if errors.Is(err, obsidianmd.ErrBrokenFrontmatter) {
		return nil, "", frontmatterInvalid(err)
	}
	return page, doc.Body, err
}

func frontmatterInvalid(err error) error {
	return knowledgeErr(KnowledgeFrontmatterInvalid, "the page's frontmatter cannot be read, so Legato will not rewrite it: "+err.Error())
}

// updatedStamp is the updated property: local time, Obsidian's form.
func updatedStamp(now time.Time) *yaml.Node {
	return plainScalar(now.Local().Format(obsidianDateTime))
}

// legatoUpdatedBy is the page's legato block with updated_by replaced as a
// whole, its other keys (created_by among them) kept. A legato value that
// is not a mapping is replaced by one holding updated_by alone. The block
// is materialized: its aliases become copies of what they said, since the
// values they refer to (updated_by, updated, tags) may be the ones this
// write replaces, and EditFrontmatter repairs only aliases into the old
// block. One it cannot materialize is frontmatter_invalid.
func legatoUpdatedBy(front *yaml.Node, updatedBy *yaml.Node) (*yaml.Node, error) {
	block := obsidianmd.Map()
	if old := mappingValue(front, "legato"); old != nil && old.Kind == yaml.MappingNode {
		copied, err := obsidianmd.Materialize(old)
		if err != nil {
			return nil, frontmatterInvalid(err)
		}
		block = copied
	}
	if i := mappingIndex(block, "updated_by"); i >= 0 {
		block.Content[i+1] = updatedBy
	} else {
		block.Content = append(block.Content, obsidianmd.Str("updated_by"), updatedBy)
	}
	return block, nil
}

// mappingIndex is the index of a key's node in a mapping, -1 when absent.
func mappingIndex(mapping *yaml.Node, key string) int {
	if mapping == nil {
		return -1
	}
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return i
		}
	}
	return -1
}

// mappingValue is a key's value in a mapping, nil when absent.
func mappingValue(mapping *yaml.Node, key string) *yaml.Node {
	if i := mappingIndex(mapping, key); i >= 0 {
		return mapping.Content[i+1]
	}
	return nil
}

// lineEnding is "\r\n" for a file whose first line ends in CRLF, else "\n".
func lineEnding(src []byte) string {
	if i := bytes.IndexByte(src, '\n'); i > 0 && src[i-1] == '\r' {
		return "\r\n"
	}
	return "\n"
}

// withLineEnding writes text's line breaks, CRLF or LF, as nl.
func withLineEnding(text, nl string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if nl == "\n" {
		return text
	}
	return strings.ReplaceAll(text, "\n", nl)
}

// withoutEmptyTags drops tags that are empty once trimmed of spaces and #.
func withoutEmptyTags(tags []string) []string {
	var out []string
	for _, tag := range tags {
		if strings.TrimPrefix(strings.TrimSpace(tag), "#") != "" {
			out = append(out, tag)
		}
	}
	return out
}

// namedAsAsked names a page that is not there as it was asked for, so a
// refusal can say which.
func namedAsAsked(err error, path string) error {
	var kerr *KnowledgeError
	if errors.As(err, &kerr) && kerr.Code == KnowledgePageNotFound && kerr.Path == "" {
		kerr.Path = path
	}
	return err
}

// recordWrite indexes a page Legato just wrote and records the write.
func (s *KnowledgeService) recordWrite(ctx context.Context, root knowledgeRoot, actor KnowledgeActor, kind, before string, file KnowledgeFile) (WrittenPage, error) {
	write := s.writeRecord(actor, kind, before, file.Version)
	if err := s.indexPage(ctx, root, file, &write); err != nil {
		return WrittenPage{}, err
	}
	return WrittenPage{Path: file.Path, Version: file.Version, URL: root.pageURL(file.Path)}, nil
}

// Append adds a section to the end of a page: its heading names when and
// who (the task, or a workflow's run), then the text. A page that keeps
// changing while it is appended to is version_conflict with no body.
func (s *KnowledgeService) Append(ctx context.Context, actor KnowledgeActor, in AppendPage) (WrittenPage, error) {
	root, err := s.root(ctx)
	if err != nil {
		return WrittenPage{}, err
	}
	if strings.TrimSpace(in.Text) == "" {
		return WrittenPage{}, knowledgeErr(KnowledgeInvalidInput, "text is empty")
	}
	heading := "## " + s.opts.Now().Format("2006-01-02 15:04") + " · " + actor.who()
	if in.Marker != "" {
		heading += " " + in.Marker
	}
	text := strings.TrimRight(in.Text, "\r\n")
	unlock, err := s.lockWrites()
	if err != nil {
		return WrittenPage{}, err
	}
	defer unlock()
	var content []byte
	before, written, err := root.driver.Update(in.Path, func(current []byte) ([]byte, error) {
		page, _, err := s.refreshFrontmatter(current, actor, nil)
		if err != nil {
			return nil, err
		}
		nl := lineEnding(current)
		if !bytes.HasSuffix(page, []byte("\n")) {
			page = append(page, nl...)
		}
		content = append(page, withLineEnding("\n"+heading+"\n\n"+text+"\n", nl)...)
		return content, checkPageSize(content)
	})
	var kerr *KnowledgeError
	if errors.Is(err, ErrKnowledgeUnstable) || errors.As(err, &kerr) && kerr.Code == KnowledgeVersionConflict {
		return WrittenPage{}, knowledgeErr(KnowledgeVersionConflict, appendConflictMessage)
	}
	if err != nil {
		return WrittenPage{}, namedAsAsked(err, in.Path)
	}
	written.Bytes = content
	return s.recordWrite(ctx, root, actor, "append", before, written)
}

// who names the actor in an appended section's heading: its task, or a
// workflow step's run.
func (a KnowledgeActor) who() string {
	if a.Run != "" {
		return a.Run
	}
	return a.Task
}

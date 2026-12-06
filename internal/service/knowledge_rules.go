package service

import (
	"errors"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/obsidianmd"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"golang.org/x/text/unicode/norm"
)

// The rules every write applies (LEG-840), in this order: invalid_input,
// the title and name rules (invalid_path, name_too_long), then
// body_has_frontmatter, then page_too_large. See docs/ai/knowledge.md §
// Page rules.

// KnowledgeBodyHasFrontmatter refuses a create or edit body that opens
// with a frontmatter block: Legato writes the frontmatter.
const KnowledgeBodyHasFrontmatter = "body_has_frontmatter"

// titleUnsafe are the characters a title may not hold to be a file name.
const titleUnsafe = `:?/\*"<>|`

// pageName is a new page's name (without .md, in NFC): the name given, or
// the title. A title that cannot be a file name asks for a name; it is
// quoted as written, a " in it included.
func pageName(in CreatePage) (string, error) {
	if in.Name != "" {
		name := norm.NFC.String(trimMD(in.Name))
		return name, nameRuleError(obsidianvault.CheckPageName(name), "")
	}
	if bad := unsafeTitleChars(in.Title); bad != "" {
		return "", knowledgeErr(KnowledgeInvalidPath, fmt.Sprintf(`title "%s" has %s; give a name that has none`, in.Title, bad))
	}
	name := norm.NFC.String(trimMD(in.Title))
	return name, nameRuleError(obsidianvault.CheckPageName(name), "; give a name that has none")
}

// unsafeTitleChars lists the characters of titleUnsafe a title holds, in
// the order they appear, each once and in backticks.
func unsafeTitleChars(title string) string {
	var bad []string
	seen := map[rune]bool{}
	for _, r := range title {
		if strings.ContainsRune(titleUnsafe, r) && !seen[r] {
			seen[r] = true
			bad = append(bad, "`"+string(r)+"`")
		}
	}
	return strings.Join(bad, ", ")
}

// nameRuleError is the vault engine's name refusal as a knowledge error,
// its message followed by suffix.
func nameRuleError(err error, suffix string) error {
	var name *obsidianvault.NameError
	if errors.As(err, &name) {
		return knowledgeErr(name.Rule, name.Detail+suffix)
	}
	return err
}

// pageAliases is the aliases a new page gets: its title, when a name was
// given that is not the title (compared exactly, in NFC).
func pageAliases(in CreatePage, name string) []string {
	title := norm.NFC.String(in.Title)
	if in.Name == "" || title == "" || title == name {
		return nil
	}
	return []string{title}
}

// checkBody refuses a create or edit body that starts with frontmatter.
func checkBody(body string) error {
	if obsidianmd.HasFrontmatter(body) {
		return knowledgeErr(KnowledgeBodyHasFrontmatter, "the body starts with frontmatter (a line --- … ---); remove the first ---, or give tags as the tags argument")
	}
	return nil
}

// checkPageSize refuses a page, frontmatter included, over knowledgeMaxBytes.
func checkPageSize(content []byte) error {
	if len(content) > knowledgeMaxBytes {
		return knowledgeErr(KnowledgePageTooLarge, fmt.Sprintf("page would be %d bytes; the limit is %d", len(content), knowledgeMaxBytes))
	}
	return nil
}

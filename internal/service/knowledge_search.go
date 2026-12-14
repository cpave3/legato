package service

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"github.com/cpave3/legato/internal/engine/store"
)

// Searching the knowledge base (LEG-838). See docs/ai/knowledge.md § Search.

// Search limits: the default and the most one search returns.
const (
	knowledgeSearchLimit    = 10
	knowledgeSearchMaxLimit = 50
	// knowledgeHeadRunes is the length of a snippet taken from the body's
	// start, when the body did not match.
	knowledgeHeadRunes = 200
)

// SearchQuery is a search of the knowledge base. Every word of Query is
// matched as a prefix, stemmed; Folder and Tags narrow it. Limit is 10 when
// 0 or less, and at most 50.
type SearchQuery struct {
	Query, Folder string
	Tags          []string
	Limit         int
	// Recent lists the newest pages when there are no words or filters.
	Recent bool
}

// SearchResult is one page a search found. Updated is RFC 3339;
// Conflicted says the page is an Obsidian Sync conflicted copy.
type SearchResult struct {
	Path       string   `json:"path"`
	Title      string   `json:"title"`
	Tags       []string `json:"tags"`
	Snippet    string   `json:"snippet"`
	Updated    string   `json:"updated"`
	Version    string   `json:"version"`
	Conflicted bool     `json:"conflicted"`
}

// Search finds pages of the current root, from the index, scanning first
// when the last scan is stale (preScan). With no words
// to match, the filters alone list pages, newest first; with no filters
// either, it finds none, or the newest pages when Recent is set.
func (s *KnowledgeService) Search(ctx context.Context, q SearchQuery) ([]SearchResult, error) {
	h := s.Health(ctx)
	switch h.State {
	case "ok":
	case "off":
		return nil, knowledgeErr(KnowledgeOff, "no knowledge base is set")
	default:
		return nil, knowledgeErr(KnowledgeUnavailable, h.Detail)
	}
	if err := s.preScan(ctx, h.Root); err != nil {
		return nil, err
	}
	folder, err := searchFolder(q.Folder)
	if err != nil {
		return nil, err
	}
	search := store.KnowledgeSearch{
		Root:   h.Root,
		Match:  knowledgeMatch(q.Query),
		Folder: folder,
		Tags:   searchTags(q.Tags),
		Limit:  knowledgeLimit(q.Limit),
	}
	results := []SearchResult{}
	if search.Match == "" && search.Folder == "" && len(search.Tags) == 0 && !q.Recent {
		return results, nil
	}
	hits, err := s.db.SearchKnowledge(ctx, search)
	if err != nil {
		return nil, fmt.Errorf("search the knowledge index: %w", err)
	}
	for _, hit := range hits {
		snippet := hit.Snippet
		if snippet == "" {
			snippet = bodyHead(hit.Head)
		}
		results = append(results, SearchResult{
			Path: hit.Path, Title: hit.Title, Tags: hit.Tags, Snippet: strings.TrimSpace(snippet),
			Updated: hit.ChangedAt, Version: hit.Version, Conflicted: hit.ConflictOf.Valid,
		})
	}
	return results, nil
}

// knowledgeMatch is the FTS5 expression of a typed query: each word with a
// letter or digit as a quoted prefix phrase, as the session history's
// search makes them; "" when no word has one.
func knowledgeMatch(query string) string {
	var words []string
	for _, word := range strings.Fields(query) {
		if strings.IndexFunc(word, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) >= 0 {
			words = append(words, word)
		}
	}
	return sessionSearch(strings.Join(words, " "))
}

// searchFolder is the folded folder a search is narrowed to, with / trimmed
// from both ends; "" for none. A . or .. segment or a backslash is
// invalid_path.
func searchFolder(folder string) (string, error) {
	folder = strings.Trim(folder, "/")
	if folder == "" {
		return "", nil
	}
	if strings.Contains(folder, `\`) {
		return "", knowledgeErr(KnowledgeInvalidPath, "a folder is written with /, not \\")
	}
	for _, segment := range strings.Split(folder, "/") {
		if segment == "." || segment == ".." {
			return "", knowledgeErr(KnowledgeInvalidPath, "a folder may not name . or ..")
		}
	}
	return obsidianvault.Fold(folder), nil
}

// searchTags are the folded tags a search requires, each without a leading
// # or trailing /; one left empty is dropped.
func searchTags(tags []string) []string {
	var keys []string
	for _, tag := range tags {
		tag = strings.TrimRight(strings.TrimPrefix(strings.TrimSpace(tag), "#"), "/")
		if tag != "" {
			keys = append(keys, obsidianvault.Fold(tag))
		}
	}
	return keys
}

func knowledgeLimit(limit int) int {
	switch {
	case limit <= 0:
		return knowledgeSearchLimit
	case limit > knowledgeSearchMaxLimit:
		return knowledgeSearchMaxLimit
	}
	return limit
}

// bodyHead is the body's first 200 runes, ending in … when it was cut.
// head is the body's first 201 runes, so a cut shows.
func bodyHead(head string) string {
	runes := []rune(head)
	if len(runes) <= knowledgeHeadRunes {
		return head
	}
	return string(runes[:knowledgeHeadRunes]) + "…"
}

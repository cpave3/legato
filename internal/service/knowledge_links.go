package service

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/cpave3/legato/internal/engine/obsidianmd"
	"github.com/cpave3/legato/internal/engine/obsidianvault"
	"github.com/cpave3/legato/internal/engine/store"
)

// A page's links and backlinks (LEG-839): which page each link names, by
// Legato's own rule, since Obsidian's resolution order is not documented.
// See docs/ai/knowledge.md § Links.

// knowledgeBacklinkLimit is the most backlinks a read gives.
const knowledgeBacklinkLimit = 200

// KnowledgeLinkView is one link of a page as a read gives it. Target is
// the link's path as written; Path the page it resolves to, relative to
// the knowledge root, nil when unresolved.
type KnowledgeLinkView struct {
	Kind     string  `json:"kind"`
	Raw      string  `json:"raw"`
	Target   string  `json:"target"`
	Subpath  string  `json:"subpath"`
	Display  string  `json:"display"`
	Line     int     `json:"line"`
	Path     *string `json:"path"`
	Resolved bool    `json:"resolved"`
}

// KnowledgeBacklink is a link to a page: the linking page's path, the
// link's line and its source text.
type KnowledgeBacklink struct {
	Path string `json:"path"`
	Line int    `json:"line"`
	Raw  string `json:"raw"`
}

// pageLinks is what the index keeps of a page's links, in the page's
// order.
func pageLinks(doc obsidianmd.Doc) []store.KnowledgeLink {
	links := make([]store.KnowledgeLink, 0, len(doc.Links))
	for _, l := range doc.Links {
		links = append(links, store.KnowledgeLink{
			Kind: string(l.Kind), Raw: l.Raw, LinkPath: l.Path, Subpath: l.Subpath, Display: l.Display,
			Line: l.Line, BaseKey: linkBaseKey(l.Path),
		})
	}
	return links
}

// linkForm is how a link names its page, which decides the steps that
// resolve it.
type linkForm int

const (
	linkBare     linkForm = iota // Note: by suffix only
	linkNested                   // sub/Note: from the vault, relative, then by suffix
	linkAbsolute                 // /sub/Note: from the vault only
	linkRelative                 // ./Note, ../Note: relative only
)

// linkTarget is a link's path cleaned: its form, and the page's path with
// .md (from the vault for an absolute link, else as written).
type linkTarget struct {
	form linkForm
	name string
}

// parseLinkPath cleans a link's path: a trailing / dropped, then
// path.Clean (a backslash is part of a name), then classified, then .md
// added unless it ends in .md. It is false for a path that names no page.
func parseLinkPath(p string) (linkTarget, bool) {
	absolute := strings.HasPrefix(p, "/")
	dotted := strings.HasPrefix(p, "./")
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return linkTarget{}, false
	}
	clean := path.Clean(p)
	var form linkForm
	switch {
	case absolute:
		clean, form = strings.TrimPrefix(clean, "/"), linkAbsolute
	case dotted || clean == ".." || strings.HasPrefix(clean, "../"):
		form = linkRelative
	case strings.Contains(clean, "/"):
		form = linkNested
	default:
		form = linkBare
	}
	if base := path.Base(clean); clean == "" || base == "." || base == ".." {
		return linkTarget{}, false
	}
	if trimMD(clean) == clean {
		clean += ".md"
	}
	return linkTarget{form: form, name: clean}, true
}

// linkBaseKey is the folded name, without .md, of the page a link's path
// names: what knowledge_pages.base_key holds for that page.
func linkBaseKey(p string) string {
	t, ok := parseLinkPath(p)
	if !ok {
		return ""
	}
	return obsidianvault.Fold(trimMD(path.Base(t.name)))
}

// resolver resolves a link of a page under this root to a page of it.
// The steps, the first that finds a page winning: from the vault root,
// relative to the source page's folder, then by suffix. A bare name tries
// only the suffix, an absolute link only the vault, a ./ or ../ link only
// the relative step. A path that lands in the vault outside the knowledge
// root on a file, or on anything Legato cannot tell is absent, is
// unresolved there and then.
func (r knowledgeRoot) resolver() store.KnowledgeResolver {
	return func(lookup store.KnowledgeLookup, source string, link store.KnowledgeLink) (int64, error) {
		t, ok := parseLinkPath(link.LinkPath)
		if !ok {
			return 0, nil
		}
		if t.form == linkAbsolute || t.form == linkNested {
			if id, stop, err := r.resolveAt(lookup, t.name); err != nil || stop || t.form == linkAbsolute {
				return id, err
			}
		}
		if t.form == linkRelative || t.form == linkNested {
			from := path.Join(r.folder, path.Dir(source))
			if id, stop, err := r.resolveAt(lookup, path.Join(from, t.name)); err != nil || stop || t.form == linkRelative {
				return id, err
			}
		}
		return bySuffix(lookup, source, t.name)
	}
}

// resolveAt is the page at a cleaned path from the vault root. stop is
// true when it found one, or when the path lies in the vault outside the
// knowledge root and something is there or cannot be ruled out.
func (r knowledgeRoot) resolveAt(lookup store.KnowledgeLookup, vaultPath string) (id int64, stop bool, err error) {
	if vaultPath == ".." || strings.HasPrefix(vaultPath, "../") {
		return 0, false, nil
	}
	key, folder := obsidianvault.Fold(vaultPath), obsidianvault.Fold(r.folder)
	if folder == "" || strings.HasPrefix(key, folder+"/") {
		if folder != "" {
			key = key[len(folder)+1:]
		}
		page, found, err := lookup.PageAt(key)
		return page.ID, found, err
	}
	return 0, r.outsideRootTaken(vaultPath), nil
}

// outsideRootTaken says something is at a path of the vault outside the
// knowledge root, by a plain, case-sensitive stat: a regular file, a
// folder, or a path the stat cannot read (refused, or escaping the vault
// through a link). Only a path that does not exist is free.
func (r knowledgeRoot) outsideRootTaken(vaultPath string) bool {
	vault, err := os.OpenRoot(r.vault)
	if err != nil {
		return !errors.Is(err, fs.ErrNotExist)
	}
	defer func() { _ = vault.Close() }()
	_, err = vault.Stat(filepath.FromSlash(vaultPath))
	return !errors.Is(err, fs.ErrNotExist)
}

// bySuffix is the one page whose folded path is the link's or ends with
// / and it; of several, the one in the source page's own folder, else the
// shortest path in runes; a tie is unresolved.
func bySuffix(lookup store.KnowledgeLookup, source, name string) (int64, error) {
	key := obsidianvault.Fold(name)
	named, err := lookup.PagesNamed(obsidianvault.Fold(trimMD(path.Base(name))))
	if err != nil {
		return 0, err
	}
	var matches []store.KnowledgeCandidate
	for _, c := range named {
		if c.PathKey == key || strings.HasSuffix(c.PathKey, "/"+key) {
			matches = append(matches, c)
		}
	}
	if len(matches) == 1 {
		return matches[0].ID, nil
	}
	sourceDir := path.Dir(obsidianvault.Fold(source))
	for _, c := range matches {
		if path.Dir(c.PathKey) == sourceDir {
			return c.ID, nil
		}
	}
	var best int64
	shortest, tied := -1, false
	for _, c := range matches {
		switch n := utf8.RuneCountInString(c.Path); {
		case shortest < 0 || n < shortest:
			best, shortest, tied = c.ID, n, false
		case n == shortest:
			tied = true
		}
	}
	if tied {
		return 0, nil
	}
	return best, nil
}

// withLinks adds to a read's view the page's links and backlinks from the
// index.
func withLinks(view KnowledgePageView, links store.KnowledgePageLinks) KnowledgePageView {
	view.Links = make([]KnowledgeLinkView, 0, len(links.Links))
	for _, l := range links.Links {
		out := KnowledgeLinkView{
			Kind: l.Kind, Raw: l.Raw, Target: l.LinkPath, Subpath: l.Subpath, Display: l.Display, Line: l.Line,
			Resolved: l.TargetPath.Valid,
		}
		if l.TargetPath.Valid {
			p := l.TargetPath.String
			out.Path = &p
		}
		view.Links = append(view.Links, out)
	}
	view.Backlinks = make([]KnowledgeBacklink, 0, len(links.Backlinks))
	for _, b := range links.Backlinks {
		view.Backlinks = append(view.Backlinks, KnowledgeBacklink{Path: b.Path, Line: b.Line, Raw: b.Raw})
	}
	view.BacklinksTotal = links.BacklinksTotal
	view.BacklinksTruncated = links.BacklinksTotal > len(view.Backlinks)
	return view
}

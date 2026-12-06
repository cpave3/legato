// Package obsidianmd reads and edits Markdown notes the way Obsidian does,
// knowing nothing of Legato: a note's frontmatter (Obsidian's properties),
// its tags, aliases, headings and links to other notes, and edits to the
// top-level keys of its frontmatter.
//
// Block structure, code and raw HTML come from goldmark; wikilinks, embeds,
// tags, %% comments and $ math, which goldmark does not know, are read by
// hand in the text goldmark leaves. The rules follow Obsidian Help
// (Properties, Tags, Internal links, Embed files, Basic and Advanced
// formatting syntax); where Obsidian does not document its behaviour, the
// rules of LEG-833 apply.
//
// [EditFrontmatter] re-encodes the frontmatter through yaml.v3 with a
// two-space indent rather than splicing text. Keys keep their order, scalars
// keep their written form (tag and style: a date stays as written, a quoted
// string stays quoted), and head, line and foot comments stay with their
// keys. What may be lost: blank lines between keys, the original
// indentation, a document-level comment's exact position, the line wrapping
// of long plain scalars, and JSON: frontmatter written as JSON comes back as
// YAML once edited. The body after the frontmatter is never touched.
package obsidianmd

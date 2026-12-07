package workflow

// The knowledge base's steps (LEG-844): a page read into a run, and a
// search of the pages. Both are registered on every instance; whether a
// knowledge base is set is checked when the step runs.
const (
	KnowledgeReadStepType   = "knowledge.read"
	KnowledgeSearchStepType = "knowledge.search"
)

var knowledgeReadSpec = ExecutorSpec{
	Type: KnowledgeReadStepType, Group: "Knowledge", Title: "Read a knowledge page",
	Description: "Read a page of the knowledge base into the run: its Markdown without frontmatter, its title, tags and version, so a later step can put it in an agent's prompt. The path is relative to the knowledge root, in any case, with or without .md. A missing page fails the step with page_not_found, unless optional; with no knowledge base set it fails with knowledge_off, optional or not.",
	With: []Field{
		{Name: "path", Kind: KindString, Label: "Page", Description: "The page's path under the knowledge root, such as ops/Deploys; any case, with or without .md", Required: true, Essential: true, Order: 1},
		literalFalse("optional", "Carry on when there is no page", "A missing page gives empty outputs and the step succeeds, instead of failing with page_not_found; knowledge_off and knowledge_unavailable still fail").at(2, false),
	},
	Summary: []string{"path"},
	Outputs: []OutputSpec{
		{Name: "markdown", Type: "string", Description: "The page's Markdown without its frontmatter; empty when optional and there is no page"},
		{Name: "title", Type: "string", Description: "The page's file name without .md"},
		{Name: "tags", Type: "json", Description: "The page's tags, a list of strings; [] when it has none"},
		{Name: "version", Type: "string", Description: "The page's version, sha256: and its hash"},
		{Name: "path", Type: "string", Description: "The page's real path under the knowledge root, with .md; not a file the run keeps"},
	},
}

var knowledgeSearchSpec = ExecutorSpec{
	Type: KnowledgeSearchStepType, Group: "Knowledge", Title: "Search the knowledge base",
	Description: "Search the pages of the knowledge base, best first, as an agent's knowledge_search does: words of the query, narrowed by a folder and tags. The query may be empty when a folder or tags are given. With no knowledge base set the step fails with knowledge_off; a limit outside 1 to 50, or nothing to search by, fails it with invalid_input.",
	With: []Field{
		{Name: "query", Kind: KindString, Label: "Search for", Description: "Words to find, each matched as the start of a word; may be empty with a folder or tags", Essential: true, Order: 1},
		{Name: "folder", Kind: KindString, Label: "In the folder", Description: "Only pages in this folder under the knowledge root, or below it", Order: 2},
		{Name: "tags", Kind: KindJSON, Label: "With the tags", Description: "Only pages carrying every one of these tags: a list of strings", Checked: true, Invalid: "must be a list of tags", Order: 3},
		{Name: "limit", Kind: KindInteger, Label: "Most results", Description: "The most pages to return, from 1 to 50", Default: 5, Checked: true, Invalid: "must be a whole number", Order: 4},
	},
	Summary: []string{"query", "folder"},
	Outputs: []OutputSpec{
		{Name: "results", Type: "json", Description: "The pages found, best first: each {path, title, tags, snippet, updated, version, conflicted}"},
		{Name: "count", Type: "integer", Description: "How many pages were found"},
	},
}

// KnowledgeWriteStepType adds or updates a page without an agent (LEG-845):
// a retried attempt never refuses or repeats its own write.
const KnowledgeWriteStepType = "knowledge.write"

var knowledgeWriteSpec = ExecutorSpec{
	Type: KnowledgeWriteStepType, Group: "Knowledge", Title: "Write a knowledge page",
	Description: "Write a page of the knowledge base without an agent: create a new page, append a dated section to one, or replace one's body at the version read. The page names the run and step that wrote it, and a retried step never repeats or refuses its own write. With no knowledge base set it fails with knowledge_off; inputs that do not fit the mode fail it with invalid_input.",
	With: []Field{
		{Name: "mode", Kind: KindString, Label: "Mode", Description: "create (the default), append or replace", Enum: []string{"create", "append", "replace"}, Checked: true, Invalid: "must be create, append or replace", Essential: true, Order: 1},
		{Name: "title", Kind: KindString, Label: "Title", Description: "create: the new page's title, which names it; required unless path is given", Essential: true, Order: 2},
		{Name: "path", Kind: KindString, Label: "Path", Description: "The page's path under the knowledge root, with or without .md; required for append and replace. For create it gives the folder and name", Essential: true, Order: 3},
		{Name: "folder", Kind: KindString, Label: "Folder", Description: "create with title: the folder under the knowledge root; the run's repository as <owner>/<name>, else general, when empty", Order: 4},
		{Name: "body", Kind: KindText, Label: "Body", Description: "The page's Markdown, without frontmatter; for append, the section's text under the heading Legato writes", Essential: true, Order: 5},
		{Name: "body_path", Kind: KindPath, Label: "Body file", Description: "In place of body: an earlier step's file output, ${{ steps.<id>.outputs.<file>.path }}; never a path in an agent's checkout", Order: 6},
		{Name: "tags", Kind: KindJSON, Label: "Tags", Description: "create and replace: the page's tags, a list of strings; replace keeps the page's tags when not given", Checked: true, Invalid: "must be a list of tags", Order: 7},
		{Name: "version", Kind: KindString, Label: "Version", Description: "replace only: the version the page was read at, such as a knowledge.read step's version output", Order: 8},
	},
	Constraints: []Constraint{{Kind: Excludes, Fields: []string{"body", "body_path"}, Checked: true}},
	Summary:     []string{"path", "title"},
	Outputs: []OutputSpec{
		{Name: "path", Type: "string", Description: "The page's real path under the knowledge root, with .md"},
		{Name: "version", Type: "string", Description: "The page's version after the write, sha256: and its hash"},
		{Name: "url", Type: "string", Description: "A link that opens the page in Obsidian (obsidian://)"},
	},
}

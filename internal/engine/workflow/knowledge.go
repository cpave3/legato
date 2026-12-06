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

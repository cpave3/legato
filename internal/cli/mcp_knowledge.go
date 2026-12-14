package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// The knowledge base's tools (LEG-836): an agent creates and reads pages of
// the knowledge base this instance is configured with. See
// docs/ai/knowledge.md and docs/ai/agent-mcp.md.

// MCPKnowledge is the part of the knowledge service the tools use;
// service.KnowledgeService is one.
type MCPKnowledge interface {
	// Configured is read on every listing, so a knowledge base set while
	// Legato runs is offered to the next agent that starts.
	Configured(ctx context.Context) bool
	Create(ctx context.Context, actor service.KnowledgeActor, in service.CreatePage) (service.WrittenPage, error)
	Read(ctx context.Context, path string) (service.KnowledgePageView, error)
	Search(ctx context.Context, q service.SearchQuery) ([]service.SearchResult, error)
	Edit(ctx context.Context, actor service.KnowledgeActor, in service.EditPage) (service.WrittenPage, error)
	Append(ctx context.Context, actor service.KnowledgeActor, in service.AppendPage) (service.WrittenPage, error)
}

// IPCKnowledgeChanged tells running Legatos that a task wrote a page.
const IPCKnowledgeChanged = "knowledge_changed"

// KnowledgeGuidance tells an agent to use the knowledge base (LEG-841). It
// is added to the server's instructions whenever the session is offered the
// knowledge tools, and to the launch prompt of an agent tool that does not
// pass those instructions on (service.KnowledgePromptAdapter). It names the
// tools, never a page: pages are not pushed into prompts.
const KnowledgeGuidance = `## Knowledge

This Legato has a knowledge base: pages shared with other agents and the operator, who reads them in Obsidian. Before you start, search it with knowledge_search for what is already written about your work, and read a page with knowledge_read. When you work out something worth keeping (how a part of the system fits together, how an outside API behaves, why an option was rejected), write it up with knowledge_create, or add to an existing page with knowledge_edit or knowledge_append. To work on a page together with the operator (a plan, a PRD, a write-up to refine), show it with show_knowledge_page: they open it in a live room with you. Pages are internal-public: never put secrets, tokens or credentials in them.`

// KnowledgeGuidanceFor is KnowledgeGuidance while k has a knowledge base
// configured, else "": what a spawn adds to a launch prompt, read again at
// each spawn.
func KnowledgeGuidanceFor(ctx context.Context, k interface{ Configured(context.Context) bool }) string {
	if k == nil || !k.Configured(ctx) {
		return ""
	}
	return KnowledgeGuidance
}

// knowledgeOffered says whether the session is offered the knowledge tools:
// a knowledge base is configured and the session is not blind. The tools
// and the guidance in the server's instructions both follow it, so the
// guidance never names tools the session lacks.
func (m *mcpTools) knowledgeOffered() bool {
	return m.opts.Knowledge != nil && !m.blindSession() && m.opts.Knowledge.Configured(context.Background())
}

// knowledgeTools are offered while a knowledge base is configured, even
// one that cannot be reached now: a call then says why.
func (m *mcpTools) knowledgeTools() []mcpserver.Tool {
	if !m.knowledgeOffered() {
		return nil
	}
	return []mcpserver.Tool{m.knowledgeCreate(), m.knowledgeRead(), m.knowledgeSearch(), m.knowledgeEdit(), m.knowledgeAppend()}
}

type knowledgeCreateInput struct {
	Title  string   `json:"title" jsonschema:"the page's title; also its file name unless name is given. A title with any of : ? / \\ * \" < > | cannot be a file name: give a name as well"`
	Body   string   `json:"body" jsonschema:"the page's content, as Markdown, without frontmatter: Legato writes that, and a body that opens with a --- … --- block is refused"`
	Folder string   `json:"folder,omitempty" jsonschema:"the folder for the page, relative to the knowledge root (which already includes any folder the operator set inside the vault); it may nest, such as projects/legato. Default: <owner>/<name> of the repository you work in, else general"`
	Name   string   `json:"name,omitempty" jsonschema:"the file name, one segment without .md (a .md given is stripped); default: the title, as typed. When it differs from the title, the title is kept as the page's alias, which Obsidian and knowledge_search find it by"`
	Tags   []string `json:"tags,omitempty" jsonschema:"tags for the page, without # (a leading # is stripped)"`
}

// knowledgeWritten is the data of knowledge_create, knowledge_edit and
// knowledge_append. Version is a string (sha256:<hex>).
type knowledgeWritten struct {
	Path    string `json:"path"`
	Version string `json:"version"`
	URL     string `json:"url,omitempty"`
}

func (m *mcpTools) knowledgeCreate() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "knowledge_create",
		Title: "Create a knowledge page",
		Description: "Creates a new page in the knowledge base this Legato is configured with (an Obsidian vault the operator and other agents share): what should outlast this task and help later work, such as how something works, a decision and why, or a procedure. " +
			"Search first with knowledge_search, and read a page that may already say it. A create never overwrites: on a path that exists, in any case, it fails with page_exists and that page's path and version. " +
			"Then add to that page with knowledge_edit or knowledge_append, or choose another name. " +
			"The page is Markdown at <folder>/<name>.md; Legato writes its frontmatter (dates, tags, aliases, and who wrote it). A page is at most 1 MiB, frontmatter included. The result gives its path, its version and a link that opens it in Obsidian.",
		Normalize: func(args map[string]any) {
			if tag, ok := args["tags"].(string); ok {
				args["tags"] = []any{tag}
			}
		},
	}, func(ctx context.Context, in knowledgeCreateInput) (mcpserver.Result, error) {
		if err := requireKnowledgeInputs(knowledgeInput{"title", in.Title}, knowledgeInput{"body", in.Body}); err != nil {
			return mcpserver.Result{}, err
		}
		written, err := m.opts.Knowledge.Create(ctx, m.knowledgeActor(ctx), service.CreatePage{
			Title: in.Title, Body: in.Body, Folder: in.Folder, Name: in.Name, Tags: in.Tags,
		})
		return m.knowledgeWrote("Created", written, err)
	})
}

type knowledgeEditInput struct {
	Path    string    `json:"path" jsonschema:"the page's path from the knowledge root, as knowledge_read gave it; with or without .md, in any case"`
	Version string    `json:"version" jsonschema:"the version knowledge_read returned for the page: the edit is refused if the page has changed since"`
	Body    string    `json:"body" jsonschema:"the page's whole new body, as Markdown, without frontmatter: it replaces the body; the frontmatter is kept and Legato updates its own keys"`
	Tags    *[]string `json:"tags,omitempty" jsonschema:"when given, replaces the page's tags (an empty list clears them); left out, the tags stay as they are"`
}

func (m *mcpTools) knowledgeEdit() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "knowledge_edit",
		Title: "Edit a knowledge page",
		Description: "Rewrites the body of a page of the knowledge base, at the version knowledge_read gave you. " +
			"Read the page first, change its body, and send the whole new body with that version. If the page changed since (the operator or another agent wrote it), the edit is refused with version_conflict and the page's current version and body: apply your change to that body and edit again with that version. " +
			"The page's frontmatter is kept, every property the operator added included; Legato updates its own keys. tags, when given, replaces the page's tags. " +
			"To add to a log-like page without rewriting it, use knowledge_append.",
		Normalize: func(args map[string]any) {
			if tag, ok := args["tags"].(string); ok {
				args["tags"] = []any{tag}
			}
		},
	}, func(ctx context.Context, in knowledgeEditInput) (mcpserver.Result, error) {
		if err := requireKnowledgeInputs(knowledgeInput{"path", in.Path}, knowledgeInput{"version", in.Version}); err != nil {
			return mcpserver.Result{}, err
		}
		written, err := m.opts.Knowledge.Edit(ctx, m.knowledgeActor(ctx), service.EditPage{
			Path: in.Path, Version: in.Version, Body: in.Body, Tags: in.Tags,
		})
		return m.knowledgeWrote("Updated", written, err)
	})
}

type knowledgeAppendInput struct {
	Path string `json:"path" jsonschema:"the page's path from the knowledge root; with or without .md, in any case"`
	Text string `json:"text" jsonschema:"the Markdown to add, under a heading Legato writes with the date, time and your task"`
}

func (m *mcpTools) knowledgeAppend() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "knowledge_append",
		Title: "Append to a knowledge page",
		Description: "Adds a section to the end of a page of the knowledge base that exists, such as an entry in a log or a decision record, without rewriting what is there and without needing its version. " +
			"Legato writes the section's heading (## <date> <time> · <your task>) and then your text. It never creates a page: a missing one is page_not_found; use knowledge_create for that.",
	}, func(ctx context.Context, in knowledgeAppendInput) (mcpserver.Result, error) {
		if err := requireKnowledgeInputs(knowledgeInput{"path", in.Path}, knowledgeInput{"text", in.Text}); err != nil {
			return mcpserver.Result{}, err
		}
		written, err := m.opts.Knowledge.Append(ctx, m.knowledgeActor(ctx), service.AppendPage{Path: in.Path, Text: in.Text})
		return m.knowledgeWrote("Appended to", written, err)
	})
}

// knowledgeWrote is a write's answer: what it did (verb), where the page is
// now and a link to it, with running Legatos told of the page; or the
// write's refusal.
func (m *mcpTools) knowledgeWrote(verb string, written service.WrittenPage, err error) (mcpserver.Result, error) {
	if err != nil {
		return mcpserver.Result{}, knowledgeRefusal(err)
	}
	ipc.Broadcast(ipc.Message{Type: IPCKnowledgeChanged, TaskID: m.opts.TaskID})
	text := fmt.Sprintf("%s %s (version %s).", verb, written.Path, written.Version)
	if written.URL != "" {
		text += " Open in Obsidian: " + written.URL
	}
	return mcpserver.Result{Text: text, Data: knowledgeWritten{Path: written.Path, Version: written.Version, URL: written.URL}}, nil
}

type knowledgeReadInput struct {
	Path string `json:"path" jsonschema:"the page's path from the knowledge root, such as general/Deploys; with or without .md, in any case"`
}

// knowledgePage is knowledge_read's data. Links are in line order;
// backlinks by the linking page's path then line, at most 200 of
// backlinks_total (LEG-839).
type knowledgePage struct {
	Path               string                      `json:"path"`
	Version            string                      `json:"version"`
	Title              string                      `json:"title"`
	Tags               []string                    `json:"tags"`
	Frontmatter        map[string]any              `json:"frontmatter"`
	FrontmatterError   string                      `json:"frontmatter_error,omitempty"`
	Body               string                      `json:"body"`
	Links              []service.KnowledgeLinkView `json:"links"`
	Backlinks          []service.KnowledgeBacklink `json:"backlinks"`
	BacklinksTotal     int                         `json:"backlinks_total"`
	BacklinksTruncated bool                        `json:"backlinks_truncated"`
}

func (m *mcpTools) knowledgeRead() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "knowledge_read",
		Title: "Read a knowledge page",
		Description: "Reads a page of the knowledge base this Legato is configured with: its real path, its version (which knowledge_edit needs), its title, tags and frontmatter, and its body without the frontmatter. " +
			"It also gives the page's links, each with the path of the page it resolves to (read that page with knowledge_read), or unresolved when no page of the knowledge base matches; and its backlinks, the pages that link to it, at most 200. " +
			"The path is matched in any case, with or without .md. Find pages with knowledge_search.",
		ReadOnly: true,
	}, func(ctx context.Context, in knowledgeReadInput) (mcpserver.Result, error) {
		if err := requireKnowledgeInputs(knowledgeInput{"path", in.Path}); err != nil {
			return mcpserver.Result{}, err
		}
		page, err := m.opts.Knowledge.Read(ctx, in.Path)
		if err != nil {
			return mcpserver.Result{}, knowledgeRefusal(err)
		}
		return mcpserver.Result{
			Text: fmt.Sprintf("%s\nversion: %s\n\n%s", page.Path, page.Version, page.Body) + linksText(page),
			Data: knowledgePage{
				Path: page.Path, Version: page.Version, Title: page.Title, Tags: page.Tags,
				Frontmatter: page.Frontmatter, FrontmatterError: page.FrontmatterError, Body: page.Body,
				Links: page.Links, Backlinks: page.Backlinks, BacklinksTotal: page.BacklinksTotal, BacklinksTruncated: page.BacklinksTruncated,
			},
		}, nil
	})
}

// linksText is what follows a read page's body: a Links: section and a
// Backlinks: section, a line each, (none) when empty, and how many more
// backlinks there are when they were cut.
func linksText(page service.KnowledgePageView) string {
	var text strings.Builder
	if !strings.HasSuffix(page.Body, "\n") {
		text.WriteString("\n")
	}
	text.WriteString("\nLinks:")
	if len(page.Links) == 0 {
		text.WriteString("\n(none)")
	}
	for _, link := range page.Links {
		target := "unresolved"
		if link.Path != nil {
			target = *link.Path
		}
		fmt.Fprintf(&text, "\n- %s (line %d) → %s", link.Raw, link.Line, target)
	}
	text.WriteString("\nBacklinks:")
	if len(page.Backlinks) == 0 {
		text.WriteString("\n(none)")
	}
	for _, back := range page.Backlinks {
		fmt.Fprintf(&text, "\n- %s:%d", back.Path, back.Line)
	}
	if more := page.BacklinksTotal - len(page.Backlinks); more > 0 {
		fmt.Fprintf(&text, "\n… and %d more", more)
	}
	return text.String()
}

type knowledgeSearchInput struct {
	Query  string   `json:"query,omitempty" jsonschema:"words to find; each matches as a prefix, in any form of the word (rolling finds rolled), without accents; every word must match. Search syntax is read as plain words. Empty: list pages by folder and tags alone, newest first"`
	Folder string   `json:"folder,omitempty" jsonschema:"only pages under this folder of the knowledge root, at any depth, such as projects or projects/legato"`
	Tags   []string `json:"tags,omitempty" jsonschema:"only pages with every one of these tags, without # (a leading # is stripped); a tag also matches the tags nested under it, so inbox matches inbox/to-read"`
	Limit  int      `json:"limit,omitempty" jsonschema:"the most pages to return; default 10, at most 50"`
}

// knowledgeSearchResults is knowledge_search's data.
type knowledgeSearchResults struct {
	Results []service.SearchResult `json:"results"`
	Count   int                    `json:"count"`
}

func (m *mcpTools) knowledgeSearch() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "knowledge_search",
		Title: "Search the knowledge base",
		Description: "Searches the pages of the knowledge base this Legato is configured with (an Obsidian vault the operator and other agents share). " +
			"Search before you start work, to find what is already written about it, and before knowledge_create, to add to a page rather than write a second one. " +
			"Matches in a page's title rank first, then its aliases, tags, headings, path and body. Each result gives the page's path (for knowledge_read), title, tags, when it last changed, its version and a snippet of its body.",
		ReadOnly: true,
	}, func(ctx context.Context, in knowledgeSearchInput) (mcpserver.Result, error) {
		results, err := m.opts.Knowledge.Search(ctx, service.SearchQuery{Query: in.Query, Folder: in.Folder, Tags: in.Tags, Limit: in.Limit})
		if err != nil {
			return mcpserver.Result{}, knowledgeRefusal(err)
		}
		return mcpserver.Result{Text: searchText(results), Data: knowledgeSearchResults{Results: results, Count: len(results)}}, nil
	})
}

// searchText is knowledge_search's results as the model reads them: one
// numbered block per page, a blank line apart.
func searchText(results []service.SearchResult) string {
	if len(results) == 0 {
		return "No pages match."
	}
	blocks := make([]string, len(results))
	for i, r := range results {
		var facts []string
		if len(r.Tags) > 0 {
			facts = append(facts, "tags: "+strings.Join(r.Tags, ", "))
		}
		facts = append(facts, "updated "+r.Updated, "version "+r.Version)
		if r.Conflicted {
			facts = append(facts, "conflicted copy")
		}
		block := fmt.Sprintf("%d. %s — %s\n   %s", i+1, r.Path, r.Title, strings.Join(facts, " · "))
		if r.Snippet != "" {
			block += "\n   " + strings.ReplaceAll(r.Snippet, "\n", "\n   ")
		}
		blocks[i] = block
	}
	return strings.Join(blocks, "\n\n")
}

// knowledgeActor is who the caller is, from its own session (its broker
// token, or the pane it was started in), never from its input: its task
// and execution, the agent tool its execution runs (else its session's),
// and the repository it works in: the job clone at its directory, else its
// task's, else its swarm parent's, else its directory's origin remote. A
// repository that cannot name a folder is passed over for the next.
func (m *mcpTools) knowledgeActor(ctx context.Context) service.KnowledgeActor {
	actor := service.KnowledgeActor{Task: m.opts.TaskID, Execution: m.opts.ExecutionID}
	var execution *store.Execution
	if m.opts.ExecutionID != "" {
		// codeeval-ignore lost-errors/error-to-success: attribution is best effort; an execution that cannot be read leaves its keys out of the page.
		execution, _ = m.opts.Store.GetExecution(ctx, m.opts.ExecutionID)
	}
	// codeeval-ignore lost-errors/error-to-success: the session only fills what the execution lacks; without it those keys are left out.
	session, _ := m.opts.Store.GetRunningAgentSession(ctx, m.opts.TaskID, m.opts.ExecutionID)
	var sources []func() string
	if execution != nil {
		actor.AgentTool = execution.AgentKind
		if dir := execution.WorkingDir; dir != "" {
			sources = append(sources, func() string {
				// codeeval-ignore lost-errors/error-to-success: no live clone at the folder (or none readable) passes to the next source of the repository.
				if clone, err := m.opts.Store.JobCloneByPath(ctx, dir); err == nil {
					return clone.Repo
				}
				return ""
			})
		}
	}
	if actor.AgentTool == "" && session != nil {
		actor.AgentTool = session.AgentKind
	}
	sources = append(sources, func() string { return taskRepo(ctx, m.opts.Store, m.opts.TaskID) })
	if session != nil && session.ParentTaskID != nil {
		parent := *session.ParentTaskID
		sources = append(sources, func() string { return taskRepo(ctx, m.opts.Store, parent) })
	}
	if execution != nil && execution.WorkingDir != "" {
		sources = append(sources, func() string { return service.RepoFromWorkDir(execution.WorkingDir) })
	}
	for _, source := range sources {
		if repo := source(); service.SafeKnowledgeRepo(repo) {
			actor.Repo = repo
			break
		}
	}
	return actor
}

// taskRepo is a task's code-context repository, "" when it has none.
func taskRepo(ctx context.Context, db *store.Store, taskID string) string {
	if taskID == "" {
		return ""
	}
	task, err := db.GetTask(ctx, taskID)
	if err != nil {
		return ""
	}
	code, err := store.ParseCodeContext(task.CodeContext)
	if err != nil || code == nil {
		return ""
	}
	return code.Repo
}

// knowledgeInput is a required input of a knowledge tool: its name and
// the value given.
type knowledgeInput struct{ name, value string }

// requireKnowledgeInputs refuses the first of the required inputs that is
// empty or only white space.
func requireKnowledgeInputs(inputs ...knowledgeInput) error {
	for _, in := range inputs {
		if strings.TrimSpace(in.value) == "" {
			return toolError(fmt.Sprintf("%s: %s is empty\nfield: %s", service.KnowledgeInvalidInput, in.name, in.name))
		}
	}
	return nil
}

// knowledgeRefusal is a knowledge error as the model reads it: its code and
// message, then a line for each fact it carries, and for a version
// conflict the page's current body, so the agent can apply its change to
// it. Any other error is internal_error.
func knowledgeRefusal(err error) error {
	var kerr *service.KnowledgeError
	if !errors.As(err, &kerr) {
		return toolError("internal_error: " + err.Error())
	}
	var text strings.Builder
	text.WriteString(kerr.Code + ": " + kerr.Message)
	if kerr.Path != "" {
		text.WriteString("\npath: " + kerr.Path)
	}
	if kerr.Version != "" {
		text.WriteString("\nversion: " + kerr.Version)
	}
	if kerr.Code == service.KnowledgeVersionConflict && kerr.Body != "" {
		text.WriteString("\n\nCurrent body:\n" + kerr.Body)
	}
	return toolError(text.String())
}

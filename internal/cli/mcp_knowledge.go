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
}

// IPCKnowledgeChanged tells running Legatos that a task wrote a page.
const IPCKnowledgeChanged = "knowledge_changed"

// knowledgeTools are offered while a knowledge base is configured, even
// one that cannot be reached now: a call then says why.
func (m *mcpTools) knowledgeTools() []mcpserver.Tool {
	if m.opts.Knowledge == nil || !m.opts.Knowledge.Configured(context.Background()) {
		return nil
	}
	return []mcpserver.Tool{m.knowledgeCreate(), m.knowledgeRead(), m.knowledgeSearch()}
}

type knowledgeCreateInput struct {
	Title  string   `json:"title" jsonschema:"the page's title; also its file name unless name is given"`
	Body   string   `json:"body" jsonschema:"the page's content, as Markdown, without frontmatter: Legato writes that"`
	Folder string   `json:"folder,omitempty" jsonschema:"the folder for the page, relative to the knowledge root (which already includes any folder the operator set inside the vault); it may nest, such as projects/legato. Default: general"`
	Name   string   `json:"name,omitempty" jsonschema:"the file name without .md (a .md given is stripped); default: the title, as typed"`
	Tags   []string `json:"tags,omitempty" jsonschema:"tags for the page, without # (a leading # is stripped)"`
}

// knowledgeWritten is knowledge_create's data. Version is a string
// (sha256:<hex>).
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
			"The page is Markdown at <folder>/<name>.md; Legato writes its frontmatter (dates, tags, and who wrote it). The result gives its path, its version and a link that opens it in Obsidian.",
		Normalize: func(args map[string]any) {
			if tag, ok := args["tags"].(string); ok {
				args["tags"] = []any{tag}
			}
		},
	}, func(ctx context.Context, in knowledgeCreateInput) (mcpserver.Result, error) {
		for _, field := range []struct{ name, value string }{{"title", in.Title}, {"body", in.Body}} {
			if strings.TrimSpace(field.value) == "" {
				return mcpserver.Result{}, invalidKnowledgeInput(field.name)
			}
		}
		written, err := m.opts.Knowledge.Create(ctx, m.knowledgeActor(ctx), service.CreatePage{
			Title: in.Title, Body: in.Body, Folder: in.Folder, Name: in.Name, Tags: in.Tags,
		})
		if err != nil {
			return mcpserver.Result{}, knowledgeRefusal(err)
		}
		ipc.Broadcast(ipc.Message{Type: IPCKnowledgeChanged, TaskID: m.opts.TaskID})
		text := fmt.Sprintf("Created %s (version %s).", written.Path, written.Version)
		if written.URL != "" {
			text += " Open in Obsidian: " + written.URL
		}
		return mcpserver.Result{Text: text, Data: knowledgeWritten{Path: written.Path, Version: written.Version, URL: written.URL}}, nil
	})
}

type knowledgeReadInput struct {
	Path string `json:"path" jsonschema:"the page's path from the knowledge root, such as general/Deploys; with or without .md, in any case"`
}

// knowledgePage is knowledge_read's data.
type knowledgePage struct {
	Path             string         `json:"path"`
	Version          string         `json:"version"`
	Title            string         `json:"title"`
	Tags             []string       `json:"tags"`
	Frontmatter      map[string]any `json:"frontmatter"`
	FrontmatterError string         `json:"frontmatter_error,omitempty"`
	Body             string         `json:"body"`
}

func (m *mcpTools) knowledgeRead() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "knowledge_read",
		Title: "Read a knowledge page",
		Description: "Reads a page of the knowledge base this Legato is configured with: its real path, its version (which knowledge_edit needs), its title, tags and frontmatter, and its body without the frontmatter. " +
			"The path is matched in any case, with or without .md. Find pages with knowledge_search.",
		ReadOnly: true,
	}, func(ctx context.Context, in knowledgeReadInput) (mcpserver.Result, error) {
		if strings.TrimSpace(in.Path) == "" {
			return mcpserver.Result{}, invalidKnowledgeInput("path")
		}
		page, err := m.opts.Knowledge.Read(ctx, in.Path)
		if err != nil {
			return mcpserver.Result{}, knowledgeRefusal(err)
		}
		return mcpserver.Result{
			Text: fmt.Sprintf("%s\nversion: %s\n\n%s", page.Path, page.Version, page.Body),
			Data: knowledgePage{
				Path: page.Path, Version: page.Version, Title: page.Title, Tags: page.Tags,
				Frontmatter: page.Frontmatter, FrontmatterError: page.FrontmatterError, Body: page.Body,
			},
		}, nil
	})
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
			"Matches in a page's title rank first, then its tags, headings, path and body. Each result gives the page's path (for knowledge_read), title, tags, when it last changed, its version and a snippet of its body.",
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
// task's, else its swarm parent's.
func (m *mcpTools) knowledgeActor(ctx context.Context) service.KnowledgeActor {
	actor := service.KnowledgeActor{Task: m.opts.TaskID, Execution: m.opts.ExecutionID}
	var execution *store.Execution
	if m.opts.ExecutionID != "" {
		// codeeval-ignore lost-errors/error-to-success: attribution is best effort; an execution that cannot be read leaves its keys out of the page.
		execution, _ = m.opts.Store.GetExecution(ctx, m.opts.ExecutionID)
	}
	// codeeval-ignore lost-errors/error-to-success: the session only fills what the execution lacks; without it those keys are left out.
	session, _ := m.opts.Store.GetRunningAgentSession(ctx, m.opts.TaskID, m.opts.ExecutionID)
	if execution != nil {
		actor.AgentTool = execution.AgentKind
		if execution.WorkingDir != "" {
			if clone, err := m.opts.Store.JobCloneByPath(ctx, execution.WorkingDir); err == nil {
				actor.Repo = clone.Repo
			}
		}
	}
	if actor.AgentTool == "" && session != nil {
		actor.AgentTool = session.AgentKind
	}
	if actor.Repo == "" {
		actor.Repo = taskRepo(ctx, m.opts.Store, m.opts.TaskID)
	}
	if actor.Repo == "" && session != nil && session.ParentTaskID != nil {
		actor.Repo = taskRepo(ctx, m.opts.Store, *session.ParentTaskID)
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

// invalidKnowledgeInput refuses a required input given empty.
func invalidKnowledgeInput(field string) error {
	return toolError(fmt.Sprintf("%s: %s is empty\nfield: %s", service.KnowledgeInvalidInput, field, field))
}

// knowledgeRefusal is a knowledge error as the model reads it: its code and
// message, then a line for each fact it carries. Any other error is
// internal_error.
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
		text.WriteString("\n\n" + kerr.Body)
	}
	return toolError(text.String())
}

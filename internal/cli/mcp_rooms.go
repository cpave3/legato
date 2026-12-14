package cli

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/cpave3/legato/internal/engine/mcpserver"
	"github.com/cpave3/legato/internal/service"
)

// MCPRooms is what the room tools ask of the knowledge rooms
// (service.KnowledgeRooms, LEG-1048).
type MCPRooms interface {
	AgentRead(ctx context.Context, caller service.RoomCaller, path string) (service.RoomRead, error)
	AgentEdit(ctx context.Context, caller service.RoomCaller, path string, edit service.RoomEdit) (service.RoomEdited, error)
}

// KnowledgePageMarker ends show_knowledge_page's text: the web UI finds the
// page in it and draws the card. The path is query-escaped.
const KnowledgePageMarker = "[legato-page:%s]"

// roomTools are offered while the knowledge tools are and the rooms are
// served, to an agent a room can pair with: not a reviewer's or a
// briefer's slot, which read untrusted changes, and not the Reeve.
func (m *mcpTools) roomTools() []mcpserver.Tool {
	if !m.knowledgeOffered() || m.opts.Rooms == nil || m.reviewerSession() || m.brieferSession() || m.isReeve() {
		return nil
	}
	return []mcpserver.Tool{m.showKnowledgePage(), m.roomRead(), m.roomReplace(), m.roomReplaceSection(), m.roomInsert(), m.roomDelete()}
}

type showKnowledgePageInput struct {
	Path string `json:"path" jsonschema:"the page's path from the knowledge root, as knowledge_create or knowledge_search gave it"`
	Note string `json:"note,omitempty" jsonschema:"one short line for the operator on the card, such as what you want to work on together"`
}

func (m *mcpTools) showKnowledgePage() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "show_knowledge_page",
		Title: "Show a knowledge page to work on together",
		Description: "Puts a card for a page of the knowledge base in your conversation, which the operator opens to edit the page live with you in a room: they see the page and each of your edits as you make it, and can type or talk to you. " +
			"Use it after knowledge_create when the page is to be refined with the operator, and whenever you want the operator to look at or work on a page with you. " +
			"You are told with a [legato room] message when they open it, and how to edit it then.",
		ReadOnly: true,
	}, func(ctx context.Context, in showKnowledgePageInput) (mcpserver.Result, error) {
		if err := requireKnowledgeInputs(knowledgeInput{"path", in.Path}); err != nil {
			return mcpserver.Result{}, err
		}
		if _, err := m.session(ctx); err != nil {
			return mcpserver.Result{}, err
		}
		page, err := m.opts.Knowledge.Read(ctx, in.Path)
		if err != nil {
			return mcpserver.Result{}, knowledgeRefusal(err)
		}
		text := fmt.Sprintf("Shown %s to the operator as a card in this conversation; it opens the page in a live room with you. ", page.Path) +
			fmt.Sprintf(KnowledgePageMarker, url.QueryEscape(page.Path))
		// Text only: Claude Code shows structured content in place of the
		// text, which would lose the marker the card is drawn from.
		return mcpserver.Result{Text: text}, nil
	})
}

type roomReadInput struct {
	Path string `json:"path" jsonschema:"the page's path, as the [legato room] message named it"`
}

func (m *mcpTools) roomRead() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "room_read",
		Title: "Read the room's page",
		Description: "Reads the page of the live room you are paired with, as it is now with every edit the operator made: its text, its headings with their line numbers, its version, and the text the operator has selected, which is often what they mean by \"this\". " +
			"Only for a room you are paired with; other pages are read with knowledge_read.",
		ReadOnly: true,
	}, func(ctx context.Context, in roomReadInput) (mcpserver.Result, error) {
		if err := requireKnowledgeInputs(knowledgeInput{"path", in.Path}); err != nil {
			return mcpserver.Result{}, err
		}
		read, err := m.opts.Rooms.AgentRead(ctx, m.roomCaller(), in.Path)
		if err != nil {
			return mcpserver.Result{}, roomRefusal(err)
		}
		var text strings.Builder
		fmt.Fprintf(&text, "%s, version %d.\n\nHeadings:\n", read.Path, read.Version)
		for _, h := range read.Outline {
			fmt.Fprintf(&text, "- %s (line %d)\n", h.Path, h.Line)
		}
		if len(read.Outline) == 0 {
			text.WriteString("(none)\n")
		}
		if read.Selected != "" {
			text.WriteString("\nThe operator has selected:\n" + read.Selected + "\n")
		}
		text.WriteString("\n" + read.Text)
		return mcpserver.Result{Text: text.String(), Data: read}, nil
	})
}

type roomReplaceInput struct {
	Path       string `json:"path" jsonschema:"the page's path, as the [legato room] message named it"`
	Find       string `json:"find" jsonschema:"the exact text to replace, as it is in the page now; give enough of it to be found once"`
	Replace    string `json:"replace" jsonschema:"the text to put in its place"`
	Occurrence int    `json:"occurrence,omitempty" jsonschema:"which match to replace, from 1, when find occurs more than once"`
}

func (m *mcpTools) roomReplace() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "room_replace",
		Title: "Replace text in the room's page",
		Description: "Replaces exact text in the page of the live room you are paired with; the operator sees it change at once. " +
			"find is matched as it is in the page now, whatever the operator typed meanwhile: a find that is gone is not_found, one that occurs more than once is ambiguous (give more of the text, or occurrence). " +
			"Change a sentence or a paragraph per call.",
	}, func(ctx context.Context, in roomReplaceInput) (mcpserver.Result, error) {
		return m.roomEdit(ctx, in.Path, service.RoomEdit{Op: "replace", Find: in.Find, Replace: in.Replace, Occurrence: in.Occurrence})
	})
}

type roomReplaceSectionInput struct {
	Path    string `json:"path" jsonschema:"the page's path, as the [legato room] message named it"`
	Heading string `json:"heading" jsonschema:"the section's heading, by name (Goals) or by its path from the top (Scope > Out of scope), without #"`
	Body    string `json:"body" jsonschema:"the section's new text under its heading, as Markdown; its sub-sections are part of it"`
}

func (m *mcpTools) roomReplaceSection() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "room_replace_section",
		Title: "Rewrite a section of the room's page",
		Description: "Replaces the text under a heading of the page of the live room you are paired with, up to the next heading of the same level or above; the heading stays. " +
			"Use it to rewrite a whole section; for a sentence, room_replace changes less.",
	}, func(ctx context.Context, in roomReplaceSectionInput) (mcpserver.Result, error) {
		return m.roomEdit(ctx, in.Path, service.RoomEdit{Op: "replace_section", Heading: in.Heading, Body: in.Body})
	})
}

type roomInsertInput struct {
	Path         string `json:"path" jsonschema:"the page's path, as the [legato room] message named it"`
	Text         string `json:"text" jsonschema:"the Markdown to add"`
	AfterHeading string `json:"after_heading,omitempty" jsonschema:"add text as a paragraph at the end of the section under this heading (a name or a path such as Scope > Risks)"`
	AfterText    string `json:"after_text,omitempty" jsonschema:"add text right after this exact text"`
	BeforeText   string `json:"before_text,omitempty" jsonschema:"add text right before this exact text"`
	At           string `json:"at,omitempty" jsonschema:"start or end: add text as a paragraph at the start or end of the page"`
	Occurrence   int    `json:"occurrence,omitempty" jsonschema:"which match of after_text or before_text, from 1"`
}

func (m *mcpTools) roomInsert() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:  "room_insert",
		Title: "Add text to the room's page",
		Description: "Adds text to the page of the live room you are paired with: at the end of a section (after_heading), next to exact text (after_text, before_text), or at the start or end of the page (at). Give exactly one of them. " +
			"after_heading and at add the text as a paragraph of its own; after_text and before_text add it exactly as given.",
	}, func(ctx context.Context, in roomInsertInput) (mcpserver.Result, error) {
		return m.roomEdit(ctx, in.Path, service.RoomEdit{Op: "insert", Text: in.Text, AfterHeading: in.AfterHeading, AfterText: in.AfterText, BeforeText: in.BeforeText, At: in.At, Occurrence: in.Occurrence})
	})
}

type roomDeleteInput struct {
	Path       string `json:"path" jsonschema:"the page's path, as the [legato room] message named it"`
	Find       string `json:"find" jsonschema:"the exact text to delete, as it is in the page now"`
	Occurrence int    `json:"occurrence,omitempty" jsonschema:"which match to delete, from 1, when find occurs more than once"`
}

func (m *mcpTools) roomDelete() mcpserver.Tool {
	return mcpserver.NewTool(mcpserver.Definition{
		Name:        "room_delete",
		Title:       "Delete text from the room's page",
		Description: "Deletes exact text from the page of the live room you are paired with, matched as room_replace matches find.",
	}, func(ctx context.Context, in roomDeleteInput) (mcpserver.Result, error) {
		return m.roomEdit(ctx, in.Path, service.RoomEdit{Op: "delete", Find: in.Find, Occurrence: in.Occurrence})
	})
}

func (m *mcpTools) roomEdit(ctx context.Context, path string, edit service.RoomEdit) (mcpserver.Result, error) {
	if err := requireKnowledgeInputs(knowledgeInput{"path", path}); err != nil {
		return mcpserver.Result{}, err
	}
	done, err := m.opts.Rooms.AgentEdit(ctx, m.roomCaller(), path, edit)
	if err != nil {
		return mcpserver.Result{}, roomRefusal(err)
	}
	return mcpserver.Result{Text: fmt.Sprintf("Done: %s is at version %d.\n\n%s", done.Path, done.Version, done.Excerpt), Data: done}, nil
}

// roomCaller is this session as a room knows it: the task and execution
// its broker token names, which the room checks against the task's running
// main-slot agent.
func (m *mcpTools) roomCaller() service.RoomCaller {
	return service.RoomCaller{Task: m.opts.TaskID, Execution: m.opts.ExecutionID}
}

// roomRefusal is a room tool's refusal: the code and message, then the
// lines that matched, one per line.
func roomRefusal(err error) error {
	var rerr *service.RoomEditError
	if !errors.As(err, &rerr) {
		return knowledgeRefusal(err)
	}
	text := rerr.Code + ": " + rerr.Message
	if len(rerr.Matches) > 0 {
		text += "\n- " + strings.Join(rerr.Matches, "\n- ")
	}
	return toolError(text)
}

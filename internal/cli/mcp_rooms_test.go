package cli_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/cli"
	"github.com/cpave3/legato/internal/service"
)

// roomHost is a knowledgeHost whose agents also get the room tools.
func roomHost(t *testing.T) (*knowledgeHost, *service.KnowledgeRooms) {
	t.Helper()
	k := newKnowledgeHost(t)
	knowledge := service.NewKnowledgeService(k.s, k.settings, service.KnowledgeOptions{DataDir: t.TempDir(), InstanceID: "inst-1"})
	rooms := service.NewKnowledgeRooms(k.s, knowledge, service.KnowledgeRoomOptions{})
	ops := cli.MCPBrokerOps(func(caller cli.BrokerCaller) cli.MCPOptions {
		return cli.MCPOptions{Store: k.s, Knowledge: knowledge, Rooms: rooms}
	})
	k.h = cli.NewBrokerHandler(k.s, cli.BrokerDeps{Ops: ops})
	k.configure()
	if err := os.WriteFile(filepath.Join(k.vault, "PRD.md"), []byte("# PRD\n\n## Goals\n\nShip rooms.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return k, rooms
}

func TestTheRoomToolsAreOfferedWithTheKnowledgeToolsAndNamedAlways(t *testing.T) {
	t.Parallel()
	k, _ := roomHost(t)
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)
	names := k.listed(t, token)
	for _, tool := range []string{"show_knowledge_page", "room_read", "room_replace", "room_replace_section", "room_insert", "room_delete"} {
		if !names[tool] {
			t.Fatalf("%s is not listed: %v", tool, names)
		}
		found := false
		for _, name := range cli.MCPToolNames() {
			found = found || name == tool
		}
		if !found {
			t.Fatalf("%s is not in MCPToolNames", tool)
		}
	}
}

func TestShowingAKnowledgePageMarksItForTheConversationsCard(t *testing.T) {
	t.Parallel()
	k, _ := roomHost(t)
	_, token := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)
	got := k.call(t, token, "show_knowledge_page", map[string]any{"path": "prd", "note": "Let's tighten the goals"})
	if got.IsError || !strings.HasSuffix(got.Text, "[legato-page:PRD.md]") || got.Data != nil {
		t.Fatalf("show_knowledge_page = %+v (text only: Claude Code shows data in place of the text)", got)
	}
	if missing := k.call(t, token, "show_knowledge_page", map[string]any{"path": "Nothing"}); !missing.IsError || !strings.HasPrefix(missing.Text, "page_not_found") {
		t.Fatalf("a missing page = %+v", missing)
	}
}

func TestOnlyThePairedAgentEditsTheRoom(t *testing.T) {
	t.Parallel()
	k, rooms := roomHost(t)
	_, paired := k.agent(t, "abc123", "claude-code", "claude-code", "", nil)
	_, other := k.agent(t, "def456", "claude-code", "claude-code", "", nil)
	ctx := context.Background()
	room, err := rooms.Open(ctx, "PRD.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := rooms.Pair(ctx, room.ID, "abc123"); err != nil {
		t.Fatal(err)
	}
	refused := k.call(t, other, "room_replace", map[string]any{"path": "PRD.md", "find": "Ship rooms.", "replace": "x"})
	if !refused.IsError || !strings.HasPrefix(refused.Text, "not_paired: ") || !strings.Contains(refused.Text, "knowledge_edit") {
		t.Fatalf("another agent's edit = %+v", refused)
	}
	done := k.call(t, paired, "room_replace", map[string]any{"path": "PRD.md", "find": "Ship rooms.", "replace": "Ship rooms by Friday."})
	if done.IsError || !strings.Contains(done.Text, "version 1") || !strings.Contains(done.Text, "Ship rooms by Friday.") {
		t.Fatalf("the paired agent's edit = %+v", done)
	}
	ambiguous := k.call(t, paired, "room_insert", map[string]any{"path": "PRD.md", "text": "x", "after_text": "o"})
	if !ambiguous.IsError || !strings.HasPrefix(ambiguous.Text, "ambiguous: ") || !strings.Contains(ambiguous.Text, "\n- occurrence 1, line ") {
		t.Fatalf("an ambiguous anchor = %+v", ambiguous)
	}
	read := k.call(t, paired, "room_read", map[string]any{"path": "PRD.md"})
	if read.IsError || !strings.Contains(read.Text, "- PRD > Goals (line 3)") || !strings.Contains(read.Text, "by Friday") {
		t.Fatalf("room_read = %+v", read)
	}
}

// idleRooms is a room service with no room open.
type idleRooms struct{}

func (idleRooms) AgentRead(context.Context, service.RoomCaller, string) (service.RoomRead, error) {
	return service.RoomRead{}, &service.RoomEditError{Code: "not_paired", Message: "no room"}
}

func (idleRooms) AgentEdit(context.Context, service.RoomCaller, string, service.RoomEdit) (service.RoomEdited, error) {
	return service.RoomEdited{}, &service.RoomEditError{Code: "not_paired", Message: "no room"}
}

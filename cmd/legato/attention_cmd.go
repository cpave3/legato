package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/cpave3/legato/config"
	"github.com/cpave3/legato/internal/engine/events"
	"github.com/cpave3/legato/internal/engine/ipc"
	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

func runAttentionCmd(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: legato attention list [--producer <name>] [--category <cat>] [--urgency <level>] [--json]")
		return 1
	}
	verb := args[0]
	if verb != "list" {
		fmt.Fprintf(os.Stderr, "unknown attention command: %s\n", verb)
		return 1
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config: %v\n", err)
		return 1
	}
	db, err := openStore(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "database: %v\n", err)
		return 1
	}
	defer db.Close()

	_, flags, _, parseErr := parseReviewArgs(args[1:])
	if parseErr != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", parseErr)
		return exitUsage
	}
	_, jsonMode := flags["json"]

	items, err := attentionItems(context.Background(), cfg, db, service.AttentionFilter{Producer: flags["producer"], Category: flags["category"], Urgency: flags["urgency"]})
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}

	if jsonMode {
		out, _ := json.MarshalIndent(items, "", "  ")
		fmt.Println(string(out))
		return 0
	}

	if len(items) == 0 {
		fmt.Println("No items need attention.")
		return 0
	}

	fmt.Printf("%d item%s need attention:\n\n", len(items), plural(len(items)))
	for _, item := range items {
		fmt.Printf("  %s — %s [%s/%s] %s\n", item.Title, item.Reason, item.Producer, item.Urgency, relativeAge(item.UpdatedAt))
		if d := item.Decision; d != nil {
			fmt.Printf("    %s: %s%s\n", item.TaskKey, d.Verb, map[bool]string{true: " (last known)"}[d.LastKnown])
		}
		for _, action := range item.Actions {
			if action.Kind == "execute" {
				fmt.Printf("    action: %s\n", action.Label)
			}
		}
	}
	return 0
}

// attentionItems is the list as the running Legato has it, as its web UI does;
// with none running, or in an agent's session, as this process reads it from
// the database.
func attentionItems(ctx context.Context, cfg *config.Config, db *store.Store, filter service.AttentionFilter) ([]service.AttentionItem, error) {
	if !inAgentSession() {
		if items, ok := servedAttention(ctx, localAPIWithin(cfg, workAnswerMax, workAnswerWait), filter); ok {
			return items, nil
		}
	}
	bus := events.New()
	changes, unsubscribe := bus.SubscribeInvalidations(events.EventAttentionChanged)
	defer unsubscribe()
	defer func() {
		select {
		case <-changes:
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			ipc.BroadcastContext(ctx, ipc.Message{Type: "mqtt_changed"})
		default:
		}
	}()
	attention := service.NewAttentionService(db, bus)
	if err := attention.Retire(ctx); err != nil {
		return nil, err
	}
	// What the database alone says: the work as the running Legato last left
	// it, a main's workers (the running Legato notifies the phone), and what
	// agents ask.
	work := newWorkConditions(cfg, db, nil, nil)
	attention.SetWork(work)
	decided := service.NewWorkAttentionAdapter(work, db)
	decided.ReeveWakes = cfg.Reeve.Watch.Wake
	for _, producer := range []service.AttentionProducer{
		decided,
		service.NewHandoffAttentionAdapter(db, service.HandoffAttentionOptions{}),
		service.NewOperatorItemsAttentionAdapter(db),
		service.NewApprovalAttentionAdapter(service.NewApprovalService(db, service.ApprovalServiceOptions{})),
	} {
		if err := attention.RegisterProducer(producer); err != nil {
			return nil, err
		}
	}
	if err := attention.ReconcileAll(ctx); err != nil {
		return nil, err
	}
	return attention.List(ctx, filter)
}

// servedAttention is what the running Legato's API lists; false for none.
func servedAttention(ctx context.Context, get service.CallRunner, filter service.AttentionFilter) ([]service.AttentionItem, bool) {
	query := url.Values{"producer": {filter.Producer}, "category": {filter.Category}, "urgency": {filter.Urgency}}
	status, body, err := get(ctx, http.MethodGet, "/api/attention?"+query.Encode(), nil)
	if err != nil || status != http.StatusOK {
		return nil, false
	}
	var list struct {
		Items []service.AttentionItem `json:"items"`
	}
	if json.Unmarshal([]byte(body), &list) != nil {
		return nil, false
	}
	return list.Items, true
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

func relativeAge(iso string) string {
	t, err := time.Parse("2006-01-02 15:04:05", iso)
	if err != nil {
		t, err = time.Parse(time.RFC3339, iso)
		if err != nil {
			return "?"
		}
	}
	d := time.Since(t)
	switch {
	case d >= 24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case d >= time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d >= time.Minute:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	default:
		return "just now"
	}
}

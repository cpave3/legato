package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/cpave3/legato/internal/engine/burnlite"
	"github.com/cpave3/legato/internal/engine/store"
)

type TicketRequest struct {
	Provider       string   `json:"provider" jsonschema:"burnlite"`
	Project        string   `json:"project" jsonschema:"configured project key"`
	Action         string   `json:"action" jsonschema:"search, read, create, claim, update or link"`
	Key            string   `json:"key,omitempty"`
	Query          string   `json:"query,omitempty"`
	Offset         int      `json:"offset,omitempty"`
	Name           string   `json:"name,omitempty"`
	Kind           string   `json:"kind,omitempty" jsonschema:"work or meta on create"`
	Size           string   `json:"size,omitempty"`
	Uncertainty    string   `json:"uncertainty,omitempty"`
	Description    *string  `json:"description,omitempty"`
	Plan           *string  `json:"plan,omitempty"`
	AddLabels      []string `json:"add_labels,omitempty"`
	RemoveLabels   []string `json:"remove_labels,omitempty"`
	Milestone      string   `json:"milestone,omitempty"`
	AddBlockers    []string `json:"add_blockers,omitempty"`
	RemoveBlockers []string `json:"remove_blockers,omitempty"`
	Revision       *int     `json:"expected_revision,omitempty" jsonschema:"required on update and link, including revision zero"`
	Holder         string   `json:"holder,omitempty"`
	RequestID      string   `json:"request_id,omitempty" jsonschema:"unique per write, reuse unchanged on retries"`
	Reason         string   `json:"reason,omitempty"`
}

type ticketProvider interface {
	GetTask(context.Context, string) (*burnlite.Task, error)
	CreateTask(context.Context, burnlite.TaskDraft) (burnlite.CreatedTask, error)
	UpdateTask(context.Context, burnlite.TaskEdit) error
	ClaimTask(context.Context, string, string) error
}

var ticketNumber = regexp.MustCompile(`^[1-9][0-9]*$`)

func (q TicketRequest) validKey(k string) bool {
	p, n, _ := strings.Cut(k, "-")
	return p == q.Project && ticketNumber.MatchString(n)
}
func (q TicketRequest) ReadOnly() bool { return q.Action == "search" || q.Action == "read" }

func (q TicketRequest) Validate() error {
	if q.Provider != "burnlite" || !burnliteProjectKey.MatchString(q.Project) {
		return errors.New("specify provider burnlite and a project key")
	}
	if !slices.Contains([]string{"read", "search", "create", "update", "claim", "link"}, q.Action) {
		return errors.New("unsupported Burnlite action")
	}
	if q.Action != "create" && q.Action != "search" && !q.validKey(q.Key) {
		return errors.New("give a canonical task key in this project")
	}
	if q.Action != "search" && (q.Query != "" || q.Offset != 0) || q.Offset < 0 {
		return errors.New("only search accepts query and a nonnegative offset")
	}
	if q.Action != "create" && q.Kind != "" {
		return errors.New("only create accepts kind")
	}
	edit := q.Name != "" || q.Description != nil || q.Plan != nil || q.Size != "" || q.Uncertainty != "" || len(q.AddLabels)+len(q.RemoveLabels) > 0
	link := q.Milestone != "" || len(q.AddBlockers)+len(q.RemoveBlockers) > 0
	if q.ReadOnly() {
		if edit || link || q.Action == "search" && q.Key != "" || q.Revision != nil || q.Holder+q.Reason+q.RequestID != "" {
			return errors.New("unexpected fields on read or search")
		}
		return nil
	}
	if strings.TrimSpace(q.Holder) == "" || len(q.Holder) > 100 || strings.TrimSpace(q.Reason) == "" || strings.TrimSpace(q.RequestID) == "" || len(q.RequestID) > 120 {
		return errors.New("writes require holder, reason and request_id")
	}
	if q.Size != "" && !slices.Contains([]string{"Small", "Medium", "Large", "X-Large"}, q.Size) || q.Uncertainty != "" && !slices.Contains([]string{"Low", "Medium", "High", "Extreme"}, q.Uncertainty) {
		return errors.New("invalid Burnlite size or uncertainty")
	}
	if q.Milestone != "" && !q.validKey(q.Milestone) {
		return errors.New("give a milestone key in this project")
	}
	for _, key := range append(slices.Clone(q.AddBlockers), q.RemoveBlockers...) {
		if !q.validKey(key) || key == q.Key || slices.Contains(q.AddBlockers, key) && slices.Contains(q.RemoveBlockers, key) {
			return errors.New("invalid blocker relationship")
		}
	}
	switch q.Action {
	case "create":
		if q.Key != "" || q.Revision != nil || strings.TrimSpace(q.Name) == "" || len(q.RemoveBlockers)+len(q.RemoveLabels) > 0 || !(q.Kind == "meta" && q.Size+q.Uncertainty == "" || q.Kind == "work" && q.Size != "" && q.Uncertainty != "") {
			return errors.New("create needs a new name, kind work with size and uncertainty or meta without estimates")
		}
	case "claim":
		if edit || link || q.Revision != nil {
			return errors.New("claim accepts no edits")
		}
	case "update", "link":
		if q.Revision == nil || *q.Revision < 0 || q.Action == "link" && (edit || !link) || q.Action == "update" && !edit && !link {
			return errors.New("give expected_revision and edits, link takes only milestone or blockers")
		}
	default:
		return errors.New("unsupported Burnlite action")
	}
	return nil
}

type ticketReceipt struct {
	Key      string `json:"key"`
	Revision int    `json:"revision"`
	Digest   string `json:"digest"`
}

var errUncertainTicket = errors.New("write uncertain, read Burnlite before any further change")

// Only positive evidence that Burnlite refused the write lets us
// release its request ID. A new provider error may arrive after commit.
func ticketWriteRefused(err error) bool {
	if errors.Is(err, burnlite.ErrUnauthorized) {
		return true
	}
	var provider *burnlite.Error
	if errors.As(err, &provider) {
		switch provider.Code {
		case "validation", "stale_write", "already_claimed", "cycle", "not_found":
			return true
		}
	}
	return false
}

func ticketError(err error) error {
	var provider *burnlite.Error
	if errors.Is(err, burnlite.ErrUnauthorized) {
		return errors.New("Burnlite refused access, check the connection and granted scopes")
	}
	if errors.As(err, &provider) && provider.Code != "unknown" {
		return fmt.Errorf("Burnlite %s: %s", provider.Code, clipRunes(RedactReeveText(provider.Message), 300))
	}
	return errors.New("Burnlite read failed, check the connection and key")
}

func (q TicketRequest) apply(ctx context.Context, db *store.Store, c ticketProvider) (ticketReceipt, error) {
	var result ticketReceipt
	if err := q.Validate(); err != nil {
		return result, err
	}
	if q.ReadOnly() {
		return result, errors.New("expected a write")
	}
	key := "reeve.ticket." + q.Project + "." + q.RequestID
	raw, _ := json.Marshal(q)
	digest := fmt.Sprintf("%x", sha256.Sum256(raw))
	previous, err := db.GetInstanceValue(ctx, key)
	if err != nil {
		return result, err
	}
	if previous != "" {
		if json.Unmarshal([]byte(previous), &result) != nil || result.Key == "" {
			return result, errUncertainTicket
		}
		if result.Digest != digest {
			return ticketReceipt{}, errors.New("request_id already used for a different change")
		}
		return result, nil
	}
	if q.Action != "create" {
		t, err := c.GetTask(ctx, q.Key)
		if err != nil {
			return result, ticketError(err)
		}
		if t.Key != q.Key || t.State == "closed" {
			return result, errors.New("wrong key or closed task")
		}
		if t.ClaimHolder != "" && t.ClaimHolder != q.Holder {
			return result, errors.New("claimed by another holder")
		}
		if t.Revision == nil {
			return result, errors.New("Burnlite did not supply a revision, cannot verify the change")
		}
		if q.Revision != nil && *q.Revision != *t.Revision {
			return result, errors.New("stale revision, read again")
		}
	}
	// Reserve before sending. A lost reply or a crash must never repeat a create.
	claimed, err := db.ClaimInstanceValue(ctx, key, "pending")
	if err != nil {
		return result, err
	}
	if !claimed {
		return result, errUncertainTicket
	}
	target := q.Key
	switch q.Action {
	case "create":
		draft := burnlite.TaskDraft{Project: q.Project, Name: q.Name, Labels: q.AddLabels, Size: q.Size, Uncertainty: q.Uncertainty, Milestone: q.Milestone, Blockers: q.AddBlockers, Kind: q.Kind, Holder: q.Holder}
		if q.Description != nil {
			draft.Description = *q.Description
		}
		if q.Plan != nil {
			draft.Plan = *q.Plan
		}
		var created burnlite.CreatedTask
		created, err = c.CreateTask(ctx, draft)
		target = created.Key
	case "claim":
		err = c.ClaimTask(ctx, target, q.Holder)
	case "link", "update":
		err = c.UpdateTask(ctx, burnlite.TaskEdit{Key: target, Holder: q.Holder, Name: q.Name, Description: q.Description, Plan: q.Plan, Revision: *q.Revision, Milestone: q.Milestone, Size: q.Size, Uncertainty: q.Uncertainty, AddLabels: q.AddLabels, RemoveLabels: q.RemoveLabels, AddBlockers: q.AddBlockers, RemoveBlockers: q.RemoveBlockers})
	}
	if err != nil {
		if !ticketWriteRefused(err) {
			return result, errUncertainTicket
		}
		refusal := ticketError(err)
		if releaseErr := db.DeleteInstanceValue(context.WithoutCancel(ctx), key); releaseErr != nil {
			return result, fmt.Errorf("%w (could not release request_id: %w)", refusal, releaseErr)
		}
		return result, refusal
	}
	if !q.validKey(target) {
		return result, errUncertainTicket
	}
	t, err := c.GetTask(ctx, target)
	if err != nil || t.Key != target || t.Revision == nil {
		return result, errUncertainTicket
	}
	result = ticketReceipt{Key: t.Key, Revision: *t.Revision, Digest: digest}
	receipt, _ := json.Marshal(result)
	if err := db.SetInstanceValue(ctx, key, string(receipt)); err != nil {
		return result, errUncertainTicket
	}
	return result, nil
}

// ManageTicket uses only the board's shared connection. A read route must
// never dispatch a write, even for a caller outside MCP.
func (b *BurnliteSettings) ManageTicket(ctx context.Context, q TicketRequest, read bool) (any, error) {
	if err := q.Validate(); err != nil {
		return nil, err
	}
	if read != q.ReadOnly() {
		return nil, errors.New("wrong ticket route for action")
	}
	if b.opts.Connections == nil {
		return nil, errBurnliteNotConnected
	}
	projects := BurnliteProjects(ctx, b.db, b.opts.ConfiguredProjects)
	if len(projects) > 0 && !slices.Contains(projects, q.Project) {
		return nil, errors.New("project outside configured Burnlite projects")
	}
	client, _, err := openBurnlite(ctx, b.opts.Connections, nil)
	if err != nil {
		return nil, errBurnliteNotConnected
	}
	defer client.Close()
	if !read {
		return q.apply(ctx, b.db, client)
	}
	if q.Action == "read" {
		t, err := client.GetTask(ctx, q.Key)
		if err != nil {
			return nil, ticketError(err)
		}
		if t.Key != q.Key {
			return nil, errors.New("provider returned a different task")
		}
		for i := range t.Blockers {
			t.Blockers[i].Name = RedactReeveText(t.Blockers[i].Name)
		}
		for i := range t.Labels {
			t.Labels[i] = RedactReeveText(t.Labels[i])
		}
		return map[string]any{"key": t.Key, "revision": t.Revision, "name": RedactReeveText(t.Name), "description": RedactReeveText(t.Description), "plan": RedactReeveText(t.Plan), "holder": RedactReeveText(t.ClaimHolder), "blockers": t.Blockers, "labels": t.Labels, "size": t.Size, "uncertainty": t.Uncertainty, "state": t.State, "milestone_id": t.MilestoneID}, nil
	}
	rows, err := client.ListTasks(ctx, q.Project, "any")
	if err != nil {
		return nil, ticketError(err)
	}
	matches := []any{}
	for _, r := range rows {
		if !q.validKey(r.Key) || !strings.Contains(strings.ToLower(r.Key+" "+r.Name), strings.ToLower(q.Query)) {
			continue
		}
		matches = append(matches, map[string]any{"key": r.Key, "name": clipRunes(RedactReeveText(r.Name), 200), "milestone": r.MilestoneKey, "holder": RedactReeveText(r.ClaimHolder), "state": r.State})
	}
	if q.Offset > len(matches) {
		return nil, errors.New("offset out of range")
	}
	end := q.Offset + min(len(matches)-q.Offset, 30)
	out := map[string]any{"tasks": matches[q.Offset:end]}
	if end < len(matches) {
		out["next_offset"] = end
	}
	return out, nil
}

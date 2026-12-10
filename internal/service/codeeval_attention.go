package service

import (
	"context"
	"fmt"
)

// CodeEvalAttentionProducer is the producer of CodeEval's items.
const CodeEvalAttentionProducer = "codeeval"

// CodeEvalAttentionAdapter shows in Attention a CodeEval release waiting for
// the operator (ask mode), and an install that failed (a download, the
// checksum, or the smoke check), with an action that installs it.
type CodeEvalAttentionAdapter struct {
	codeeval *CodeEvalService
}

func NewCodeEvalAttentionAdapter(codeeval *CodeEvalService) *CodeEvalAttentionAdapter {
	return &CodeEvalAttentionAdapter{codeeval: codeeval}
}

func (a *CodeEvalAttentionAdapter) Producer() string { return CodeEvalAttentionProducer }

func (a *CodeEvalAttentionAdapter) Snapshot(ctx context.Context) ([]AttentionInput, error) {
	return codeEvalItems(a.codeeval.Status(ctx)), nil
}

// codeEvalItems are the items of a status: a failed install, else a
// release offered in ask mode.
func codeEvalItems(st CodeEvalStatus) []AttentionInput {
	item := AttentionInput{
		SignalKind: AttentionSignalUpdateAvailable, SourceKey: "codeeval-update",
		Category: "maintenance", Urgency: "normal",
		Navigation: AttentionNavigation{Kind: "settings", Target: "codeeval"},
	}
	running := "This machine has no CodeEval"
	if st.Version != "" {
		running = "This machine runs CodeEval " + st.Version
	}
	switch {
	case st.Error != "" && st.ErrorVersion != "" && (st.State == CodeEvalManaged || st.State == CodeEvalMissing):
		item.SourceRevision = st.ErrorVersion + ":failed:" + st.ErrorAt.UTC().Format("20060102T150405")
		item.Title = fmt.Sprintf("Installing CodeEval %s failed", st.ErrorVersion)
		item.Reason = running
		if st.Version != "" {
			item.Reason += ", which agents' hooks keep using"
		}
		item.Detail = st.Error
		item.Urgency = "high"
		item.Actions = []AttentionAction{{ID: AttentionActionUpdate, Label: "Try again", Kind: "execute", Intent: "primary"}}
	case st.Available && st.State == CodeEvalManaged && st.Mode == UpdateModeAsk:
		item.SourceRevision = st.Latest
		item.Title = fmt.Sprintf("CodeEval %s is available", st.Latest)
		item.Reason = running
		item.Detail = "Updating installs the release beside the one in use, checks it, then switches the binary, the managed hook, the plugin and the skill together. Agents already running keep the version they started with."
		item.Actions = []AttentionAction{{ID: AttentionActionUpdate, Label: "Update CodeEval", Kind: "execute", Intent: "primary"}}
	default:
		return nil
	}
	item.Actions = append(item.Actions, AttentionAction{ID: "open", Label: "Open CodeEval settings", Kind: "navigate"})
	return []AttentionInput{item}
}

// Execute starts an install of the latest release: the update action.
// It runs on in the background, so leaving the page does not cancel it.
func (a *CodeEvalAttentionAdapter) Execute(ctx context.Context, req AttentionActionRequest) error {
	if req.ActionID != AttentionActionUpdate {
		return fmt.Errorf("unknown CodeEval action %q", req.ActionID)
	}
	_, err := a.codeeval.Start(ctx, "", false)
	return err
}

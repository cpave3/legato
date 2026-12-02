package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	"github.com/cpave3/legato/internal/engine/store"
)

// A refinement publishes its artifact as a plan on its card (LEG-766): one
// plan per refinement, of kind spec and needing no approval, with a
// revision for each round's text, and the critic's findings as comments on
// the revision they were raised against, each with how the author
// resolved it. The card's Plans tab shows the revisions, a diff between any
// two, and the findings. The hooks here are called from refine.open,
// refine.draft, refine.critique and refine.answer; a plan that cannot be
// published is logged and never fails the refinement.

// refinePlans is what a refinement needs of Legato's plans.
type refinePlans interface {
	Publish(ctx context.Context, in PlanPublishInput) (*PlanPublished, error)
	Resolve(ctx context.Context, taskID, name string) (*store.Plan, error)
	AddCriticFindings(ctx context.Context, planID string, revision int, origin string, round int, findings []PlanCriticFinding) (int, error)
	ResolveCriticFinding(ctx context.Context, planID, origin string, round int, findingID, resolution, quote string) error
}

// SetPlans gives the refinements Legato's plans to publish their artifacts
// to. Without them a refinement publishes nothing.
func (r *RefineSteps) SetPlans(plans refinePlans) { r.plans = plans }

// refinePlanState is a refinement's plan, kept as plan.json in its folder.
type refinePlanState struct {
	Publish bool   `json:"publish"`
	PlanID  string `json:"plan_id,omitempty"`
	Name    string `json:"name,omitempty"`
	// Rounds is the revision each round's critic read, by round.
	Rounds map[int]int `json:"rounds,omitempty"`
}

const refinePlanFile = "plan.json"

func (r *RefineSteps) loadPlan(id string) refinePlanState {
	var state refinePlanState
	raw, err := os.ReadFile(filepath.Join(r.dir(id), refinePlanFile))
	if err == nil {
		_ = json.Unmarshal(raw, &state)
	}
	return state
}

func (r *RefineSteps) savePlan(id string, state refinePlanState) error {
	raw, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.dir(id), refinePlanFile), raw, 0o600)
}

// refinePlanName is the plan_name input, else the artifact's base name
// without its extension.
func refinePlanName(step ResolvedWorkflowStep, artifact string) string {
	if name, _ := workflowString(step.With, "plan_name", false); strings.TrimSpace(name) != "" {
		return strings.TrimSpace(name)
	}
	base := filepath.Base(artifact)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

// openPlan names the refinement's plan, and publishes the artifact as its
// first revision when an author wrote it already. It returns the plan's
// ID, "" when the refinement publishes none.
func (r *RefineSteps) openPlan(ctx context.Context, state *refineState, step ResolvedWorkflowStep) string {
	publish := r.plans != nil
	if value, ok := step.With["publish_plan"].(bool); ok && !value {
		publish = false
	}
	plan := refinePlanState{Publish: publish}
	if publish {
		plan.Name = refinePlanName(step, state.Artifact)
		plan.PlanID = "pl-" + state.TaskID + "-" + plan.Name
		if existing, err := r.plans.Resolve(ctx, state.TaskID, plan.Name); err == nil {
			plan.PlanID = existing.ID
		}
	}
	if err := r.savePlan(state.ID, plan); err != nil {
		log.Printf("refine %s: keeping its plan: %v", state.ID, err)
		return ""
	}
	if publish && !state.NewAuthor {
		r.publishPlan(ctx, state)
	}
	return plan.PlanID
}

// publishPlan publishes the artifact as it is now as the plan's next
// revision (none when its text is the latest's already), and returns the
// revision that holds it, 0 when none does.
func (r *RefineSteps) publishPlan(ctx context.Context, state *refineState) int {
	plan := r.loadPlan(state.ID)
	if !plan.Publish || r.plans == nil {
		return 0
	}
	published, err := r.plans.Publish(ctx, PlanPublishInput{TaskID: state.TaskID, Name: plan.Name, Kind: store.PlanKindSpec,
		Approval: store.PlanApprovalNone, Path: state.Artifact})
	if err != nil {
		log.Printf("refine %s: publishing %s as a plan: %v", state.ID, state.Artifact, err)
		return 0
	}
	if published.View.Plan.ID != plan.PlanID {
		plan.PlanID = published.View.Plan.ID
		if err := r.savePlan(state.ID, plan); err != nil {
			log.Printf("refine %s: keeping its plan: %v", state.ID, err)
		}
	}
	return published.View.Plan.LatestRevision
}

// planRoundRead publishes the text a round's critic is about to read, and
// records the revision that holds it.
func (r *RefineSteps) planRoundRead(ctx context.Context, state *refineState, round int) {
	revision := r.publishPlan(ctx, state)
	if revision == 0 {
		return
	}
	plan := r.loadPlan(state.ID)
	if plan.Rounds == nil {
		plan.Rounds = map[int]int{}
	}
	plan.Rounds[round] = revision
	if err := r.savePlan(state.ID, plan); err != nil {
		log.Printf("refine %s: keeping its plan: %v", state.ID, err)
	}
}

// planFindings puts a round's findings on the revision its critic read.
func (r *RefineSteps) planFindings(ctx context.Context, state *refineState, round refineRound) {
	plan := r.loadPlan(state.ID)
	revision := plan.Rounds[round.Number]
	if !plan.Publish || r.plans == nil || revision == 0 || len(round.Findings) == 0 {
		return
	}
	findings := make([]PlanCriticFinding, 0, len(round.Findings))
	for _, finding := range round.Findings {
		findings = append(findings, PlanCriticFinding{ID: finding.ID, Severity: finding.Severity, Title: finding.Title, Detail: finding.Detail, Quote: finding.Quote})
	}
	if _, err := r.plans.AddCriticFindings(ctx, plan.PlanID, revision, state.ID, round.Number, findings); err != nil {
		log.Printf("refine %s: the findings of round %d on its plan: %v", state.ID, round.Number, err)
	}
}

// planAnswered publishes the artifact as the author answered a round, and
// records on each finding how it was resolved.
func (r *RefineSteps) planAnswered(ctx context.Context, state *refineState, round refineRound) {
	if r.publishPlan(ctx, state) == 0 {
		return
	}
	plan := r.loadPlan(state.ID)
	for _, resolution := range round.Resolutions {
		err := r.plans.ResolveCriticFinding(ctx, plan.PlanID, state.ID, round.Number, strings.TrimSpace(resolution.Finding), resolution.How, resolution.Quote)
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			log.Printf("refine %s: resolving %s on its plan: %v", state.ID, resolution.Finding, err)
		}
	}
}

// planLine is the line a gate's body ends with: where the plan is, "" with
// none.
func (r *RefineSteps) planLine(state *refineState) string {
	plan := r.loadPlan(state.ID)
	if !plan.Publish || plan.PlanID == "" {
		return ""
	}
	return fmt.Sprintf("\nEvery round's text, with a diff between them and the critic's findings on each: [the plan](%s)\n", planURL(plan.PlanID))
}

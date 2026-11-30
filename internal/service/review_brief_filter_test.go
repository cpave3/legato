package service

import (
	"strings"
	"testing"
)

func TestABriefItemAboutThePipelineIsNoItem(t *testing.T) {
	t.Parallel()
	for _, title := range []string{
		// cpave3/legato#502, 2026-11-30.
		"Confirm Go and web CI finish successfully before merging",
		"Wait for CI",
		"Wait for the web check to finish",
		"Go CI was still pending at the approved head",
		"The e2e check was cancelled",
		"The web check is failing",
		"CI is still running",
		"Required checks have not finished",
		"Flaky web job on this PR",
		"Re-run the flaky e2e job",
		"Verify all checks are green",
		"Ensure the pipeline passes before merge",
		"Resolve conflicts with main",
		"PR has merge conflicts with main",
		"Branch is out of date with main",
		"Confirm the PR is mergeable",
		"Merge after #500",
		"Merge only after LEG-500 lands",
		"Do not merge until CI passes",
		"Hold the merge until #500 lands",
		"Confirm the merge order of the stack",
		"Branch protection still requires an approval before merging",
		"Branch protection blocks this PR",
		"A required review is still missing",
		"Needs an approving review before merging",
	} {
		if !briefItemIsPipelineState(SubmittedBriefItem{Kind: BriefKindUnverified, Title: title, Source: BriefSource{Type: BriefSourceDiff}}) {
			t.Errorf("kept %q", title)
		}
	}
}

func TestABriefItemAboutTheChangeIsKeptThoughItNamesThePipeline(t *testing.T) {
	t.Parallel()
	for _, title := range []string{
		"Branch protection requires signed commits after this change",
		"Branch protection requires another approval",
		"The new branch protection prevents emergency hotfixes",
		"Confirm the CI jobs finish before the new teardown deletes their workspace",
		"Confirm the new release job succeeds on a tag",
		"The new release job is flaky by design",
		"The stack conflicts with ADR 3",
		"The branch is behind a feature flag",
		"Wait for checks gives up after an hour",
		"Retry the upload job three times",
		"Resolve conflicts by taking the remote row",
		"Merge after CI changes the default for every repository",
		"Every PR now needs an approving review from an owner",
		"Required checks are pending until the stack's top builds",
		"The claimed CI time saving was never measured",
		"Lower stack layers no longer run the Go tests",
		"CI no longer runs the race detector",
		"CI jobs are cancelled on a new push",
		"Failing checks no longer block the steward",
		"A check item closes once its check passes, even a replied one",
		"The release job now holds a write token",
		"Migration 172 drops a column that old binaries still read",
		"Confirm the migration is safe before merging",
		"Back up the database before merging",
		"Merge conflict resolution dropped the retry",
		"Unknown mergeability now counts as approved",
		"The merge order of config layers changed",
		"Branch protection is switched off for release branches",
		"Approval withheld: the author is outside the repository",
		"The pending column is renamed in the API",
		"Check that the session token is never logged",
		"The build script deletes the cache folder",
		"Deviates from the ticket: no retry on conflict",
	} {
		if briefItemIsPipelineState(SubmittedBriefItem{Kind: BriefKindDecision, Title: title, Source: BriefSource{Type: BriefSourceDiff}}) {
			t.Errorf("dropped %q", title)
		}
	}
	// A finding of the review or a triage question is about the change,
	// whatever its words.
	for _, source := range []string{BriefSourceFinding, BriefSourceTriage} {
		if briefItemIsPipelineState(SubmittedBriefItem{Title: "Wait for CI", Source: BriefSource{Type: source, Ref: "f-1"}}) {
			t.Errorf("dropped an item from a %s", source)
		}
	}
}

func TestADroppedBriefItemIsLogged(t *testing.T) {
	logged := captureLog(t)
	sub, dropped := dropPipelineItems(BriefSubmission{Items: []SubmittedBriefItem{{Kind: BriefKindUnverified, Title: "Wait for CI"}}})
	logDroppedItems("rb-1", dropped)
	if len(sub.Items) != 0 || sub.Nothing == "" || !strings.Contains(logged.String(), `brief rb-1`) || !strings.Contains(logged.String(), `"Wait for CI"`) {
		t.Fatalf("submission %+v, logged %q", sub, logged.String())
	}
}

package service

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// A push to an approved pull request that only rebases it (LEG-1039): its
// commits are the ones approved, each with the same patch, on a newer base.
// The review engine judges each layer that moved by its own commits before a
// pass would start (carryRebase): when every one is rebase only, the
// approval is carried to the new heads with no reviewer; otherwise the pass
// starts as before, its brief holding each changed layer's range-diff.

// RebaseQuery is one layer's push after its approval: the head approved
// (OldHead), its head now (NewHead), GitHub's tip of its base branch now
// (Base), and for a layer stacked on another of the loop, the lower layer's
// approved head (OldBase), which was its base then.
type RebaseQuery struct {
	OldHead, NewHead, Base, OldBase string
}

// RebaseComparison is what a layer's push did to its commits. Same says it
// is a rebase only: as many commits, none a merge, each with the patch of
// the one approved in its place. Why says so, or what differs. RangeDiff is
// git range-diff of the two ranges when they differ, at most
// maxRangeDiffBytes of it.
type RebaseComparison struct {
	Same      bool
	Why       string
	RangeDiff string
}

// rebaseOnlyWhy is a rebase only's Why, which the carried pass records.
const rebaseOnlyWhy = "range-diff empty"

// maxRangeDiffBytes bounds a layer's range-diff in a reviewer's brief.
const maxRangeDiffBytes = 48 << 10

// Rebased compares a layer's commits before and after a push: those of
// oldBase..OldHead with those of newBase..NewHead, by git patch-id --stable
// in order. newBase is where NewHead leaves Base; oldBase is OldBase when it
// is an ancestor of OldHead, else where OldHead leaves Base (after a rebase
// onto a newer base, the old base is an ancestor of the new one). A commit
// not in the checkout is an error: nothing is judged.
func (c GitReviewCheckout) Rebased(ctx context.Context, dir string, q RebaseQuery) (RebaseComparison, error) {
	before, after, err := c.rebaseRanges(ctx, dir, q)
	if err != nil {
		return RebaseComparison{}, err
	}
	oldPatches, oldMerges, err := c.patches(ctx, dir, before)
	if err != nil {
		return RebaseComparison{}, err
	}
	newPatches, newMerges, err := c.patches(ctx, dir, after)
	if err != nil {
		return RebaseComparison{}, err
	}
	out := comparePatches(oldPatches, newPatches, oldMerges+newMerges)
	if out.Same {
		return out, nil
	}
	if out.RangeDiff, err = c.rangeDiff(ctx, dir, before, after); err != nil {
		return out, err
	}
	return out, nil
}

// rebaseRanges are the layer's ranges before and after the push:
// oldBase..OldHead and newBase..NewHead (Rebased).
func (c GitReviewCheckout) rebaseRanges(ctx context.Context, dir string, q RebaseQuery) (before, after string, err error) {
	for _, sha := range []string{q.OldHead, q.NewHead, q.Base} {
		if sha == "" {
			return "", "", fmt.Errorf("comparing a rebase needs both heads and the base")
		}
		if _, err := c.git(ctx, dir, "cat-file", "-e", sha+"^{commit}"); err != nil {
			return "", "", fmt.Errorf("%s is not in the checkout: %w", short(sha), err)
		}
	}
	newBase, err := c.mergeBase(ctx, dir, q.NewHead, q.Base)
	if err != nil {
		return "", "", err
	}
	oldBase, err := c.oldBase(ctx, dir, q)
	if err != nil {
		return "", "", err
	}
	return oldBase + ".." + q.OldHead, newBase + ".." + q.NewHead, nil
}

// oldBase is OldBase when it is an ancestor of OldHead, else where OldHead
// leaves Base.
func (c GitReviewCheckout) oldBase(ctx context.Context, dir string, q RebaseQuery) (string, error) {
	if q.OldBase != "" {
		// codeeval-ignore lost-errors/error-to-success: --is-ancestor exits 1 for "no", and the old base is then where the old head leaves the base, as for a bottom layer
		if _, err := c.git(ctx, dir, "merge-base", "--is-ancestor", q.OldBase, q.OldHead); err == nil {
			return q.OldBase, nil
		}
	}
	return c.mergeBase(ctx, dir, q.OldHead, q.Base)
}

// comparePatches judges two ranges' patch IDs, in order: the same when
// neither has a merge and every patch is the one in its place.
func comparePatches(before, after []string, merges int) RebaseComparison {
	switch {
	case merges > 0:
		return RebaseComparison{Why: "a merge commit is among them"}
	case len(before) != len(after):
		return RebaseComparison{Why: fmt.Sprintf("%s before and %d after", commitCount(len(before)), len(after))}
	}
	changed := 0
	for i := range before {
		if before[i] != after[i] {
			changed++
		}
	}
	if changed > 0 {
		return RebaseComparison{Why: fmt.Sprintf("the patch of %d of %d commits changed", changed, len(before))}
	}
	return RebaseComparison{Same: true, Why: rebaseOnlyWhy}
}

// rangeDiff is git range-diff of the two ranges, its commits paired however
// different, at most maxRangeDiffBytes.
func (c GitReviewCheckout) rangeDiff(ctx context.Context, dir, before, after string) (string, error) {
	diff, err := c.git(ctx, dir, "range-diff", "--no-color", "--creation-factor=100", before, after)
	if err != nil {
		return "", err
	}
	if len(diff) > maxRangeDiffBytes {
		diff = diff[:maxRangeDiffBytes] + "\n[range-diff cut at 48 KiB]\n"
	}
	return diff, nil
}

func commitCount(n int) string {
	if n == 1 {
		return "1 commit"
	}
	return fmt.Sprintf("%d commits", n)
}

func (c GitReviewCheckout) mergeBase(ctx context.Context, dir, a, b string) (string, error) {
	out, err := c.git(ctx, dir, "merge-base", a, b)
	if err != nil {
		return "", fmt.Errorf("%s and %s share no commit: %w", short(a), short(b), err)
	}
	return strings.TrimSpace(out), nil
}

// patches are the stable patch IDs of a range's commits, oldest first (""
// for a commit that changes nothing), and how many of them are merges.
func (c GitReviewCheckout) patches(ctx context.Context, dir, rng string) ([]string, int, error) {
	list, err := c.git(ctx, dir, "rev-list", "--reverse", "--topo-order", rng)
	if err != nil {
		return nil, 0, err
	}
	commits := strings.Fields(list)
	merges, err := c.git(ctx, dir, "rev-list", "--merges", "--count", rng)
	if err != nil {
		return nil, 0, err
	}
	if strings.TrimSpace(merges) != "0" {
		return commits, len(commits), nil
	}
	if len(commits) == 0 {
		return nil, 0, nil
	}
	// One log of the range, as patch-id reads it: "commit <sha>" then the
	// patch. The same flags on both sides, whatever the configuration.
	log, err := c.git(ctx, dir, "-c", "diff.noprefix=false", "-c", "diff.mnemonicPrefix=false", "log", "-p", "--reverse", "--topo-order",
		"--no-color", "--no-ext-diff", "--no-textconv", "--no-renames", "--format=commit %H", rng)
	if err != nil {
		return nil, 0, err
	}
	ids, err := c.gitIn(ctx, dir, log, "patch-id", "--stable")
	if err != nil {
		return nil, 0, err
	}
	byCommit := map[string]string{}
	for _, line := range strings.Split(ids, "\n") {
		if fields := strings.Fields(line); len(fields) == 2 {
			byCommit[fields[1]] = fields[0]
		}
	}
	out := make([]string, len(commits))
	for i, commit := range commits {
		out[i] = byCommit[commit]
	}
	return out, 0, nil
}

// gitIn is git with stdin.
func (GitReviewCheckout) gitIn(ctx context.Context, dir, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false"}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %v: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

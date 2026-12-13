package service

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/cpave3/legato/internal/engine/reviewscope"
	"github.com/cpave3/legato/internal/engine/store"
)

// ReviewFingerprinter is a ReviewCheckout that also reads what a pass
// records of each pull request it pins (LEG-1096): the base SHA, and each
// file's patch ID from it to the pinned head. A checkout that is not one
// pins no base SHA and records no fingerprints. Nothing reads either under
// the legato-v1 preset; the fingerprints Baseline module compares them
// (LEG-1097).
type ReviewFingerprinter interface {
	// MergeBase is the merge-base of a pull request's base and its head:
	// base is GitHub's tip of the base branch ("" when not read) and
	// branch its name, tried as origin's then a local branch when that
	// commit is not in the checkout.
	MergeBase(ctx context.Context, dir, base, branch, head string) (string, error)
	// Fingerprints are the files head changes from base, by patch ID.
	Fingerprints(ctx context.Context, dir, base, head string) ([]reviewscope.FileFingerprint, error)
}

// pinBase is a pinned pull request's base SHA, "" when the checkout does
// not read one or could not: the pass goes on without it.
func (s *ReviewPassService) pinBase(ctx context.Context, l ReviewLoop, dir string, pr ReviewGitHubPR) string {
	fp, ok := s.opts.Checkout.(ReviewFingerprinter)
	if !ok {
		return ""
	}
	sha, err := fp.MergeBase(ctx, dir, pr.BaseSHA, pr.Base, pr.HeadSHA)
	if err != nil {
		log.Printf("review passes: %s: no base SHA for #%d, so no fingerprints of it: %v", l.TaskID, pr.Number, err)
		return ""
	}
	return sha
}

// recordFingerprints reads and records the fingerprints of a pass already
// written (a carried pass's, or one whose Baseline module reads none):
// pinFingerprints then storeFingerprints.
func (s *ReviewPassService) recordFingerprints(ctx context.Context, l ReviewLoop, dir string, pass int, pinned []store.HandoffReviewPR) {
	if rows, ok := s.pinFingerprints(ctx, l, dir, pass, pinned); ok {
		s.storeFingerprints(ctx, l, pass, rows)
	}
}

// pinFingerprints are the patch ID of every file each pinned pull request
// changes from its base SHA, which the pass records and, when its Baseline
// module is a ReviewFingerprintReader, gives Baseline before the pass is
// written (LEG-1097); false when the checkout reads none. A failure is
// logged and the pass goes on: a pull request that could not be read is
// left out rather than failing the others.
func (s *ReviewPassService) pinFingerprints(ctx context.Context, l ReviewLoop, dir string, pass int, pinned []store.HandoffReviewPR) ([]store.ReviewPassFingerprint, bool) {
	fp, ok := s.opts.Checkout.(ReviewFingerprinter)
	if !ok {
		return nil, false
	}
	var rows []store.ReviewPassFingerprint
	for _, pr := range pinned {
		if pr.BaseSHA == "" {
			continue
		}
		files, err := fp.Fingerprints(ctx, dir, pr.BaseSHA, pr.HeadSHA)
		if err != nil {
			log.Printf("review passes: %s: pass %d: no fingerprints of #%d: %v", l.TaskID, pass, pr.Number, err)
			continue
		}
		rows = append(rows, fingerprintRows(pr, files)...)
	}
	return rows, true
}

// storeFingerprints records a written pass's fingerprints. A failure is
// logged: the pass goes on, and a later fingerprints Baseline compares
// nothing with it.
func (s *ReviewPassService) storeFingerprints(ctx context.Context, l ReviewLoop, pass int, rows []store.ReviewPassFingerprint) {
	if err := s.db.RecordReviewPassFingerprints(ctx, l.TaskID, pass, rows); err != nil {
		log.Printf("review passes: %s: pass %d: the fingerprints were not recorded: %v", l.TaskID, pass, err)
	}
}

// fingerprintRows are a pull request's fingerprints as the pass records
// them. A pull request read with no changed file (an empty diff) is one
// row with no path, so a later pass tells it from one never read: it was
// compared, with no file.
func fingerprintRows(pr store.HandoffReviewPR, files []reviewscope.FileFingerprint) []store.ReviewPassFingerprint {
	if len(files) == 0 {
		return []store.ReviewPassFingerprint{{PR: pr.Number, BaseSHA: pr.BaseSHA, HeadSHA: pr.HeadSHA}}
	}
	rows := make([]store.ReviewPassFingerprint, 0, len(files))
	for _, f := range files {
		rows = append(rows, store.ReviewPassFingerprint{PR: pr.Number, BaseSHA: pr.BaseSHA, HeadSHA: pr.HeadSHA,
			Path: f.Path, OldPath: f.OldPath, Status: f.Status, Binary: f.Binary, PatchID: f.PatchID})
	}
	return rows
}

// MergeBase is the merge-base of the first of base, origin's branch and the
// local branch that is a commit in the checkout, and head.
func (c GitReviewCheckout) MergeBase(ctx context.Context, dir, base, branch, head string) (string, error) {
	var tried []string
	for _, ref := range baseCandidates(base, branch) {
		// codeeval-ignore lost-errors/error-to-success: a candidate the checkout does not have is skipped for the next; none at all is the error below
		if _, err := c.git(ctx, dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err != nil {
			tried = append(tried, ref)
			continue
		}
		return c.mergeBase(ctx, dir, ref, head)
	}
	return "", fmt.Errorf("the checkout has none of %s", strings.Join(tried, ", "))
}

func baseCandidates(base, branch string) []string {
	var refs []string
	if isCommitID(base) {
		refs = append(refs, base)
	}
	if branch != "" {
		refs = append(refs, "refs/remotes/origin/"+branch, "refs/heads/"+branch)
	}
	return refs
}

// isCommitID is a full SHA-1 or SHA-256 commit ID: GitHub's word for the
// base is never handed to git as anything else.
func isCommitID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	return strings.Trim(s, "0123456789abcdef") == ""
}

// Fingerprints runs reviewscope.Fingerprints in the checkout.
func (c GitReviewCheckout) Fingerprints(ctx context.Context, dir, base, head string) ([]reviewscope.FileFingerprint, error) {
	return reviewscope.Fingerprints(ctx, checkoutGit{c: c, dir: dir}, base, head)
}

// checkoutGit is the checkout's git as reviewscope's runner.
type checkoutGit struct {
	c   GitReviewCheckout
	dir string
}

func (g checkoutGit) Git(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	out, err := g.c.gitIn(ctx, g.dir, string(stdin), args...)
	return []byte(out), err
}

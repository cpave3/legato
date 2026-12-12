package handofftest

import (
	"context"
	"reflect"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// LEG-1096: a pass pins each pull request's base SHA and records the patch
// ID of every file it changes from there, through the checkout.
func TestAPassRecordsItsBaseSHAAndFingerprints(t *testing.T) {
	t.Parallel()
	r := newReviewed(t, ReviewPassOptions{})
	r.worker.Checkout.Change("aaa111", "login.go", 1, 4)
	r.worker.Checkout.Change("aaa111", "auth/session.go", 2, 3)
	r.finish(t)
	ctx := context.Background()

	prs, err := r.worker.Store.ListHandoffReviewPRs(ctx, r.card, 1)
	if err != nil || len(prs) != 1 || prs[0].BaseSHA != "base-aaa111" {
		t.Fatalf("pins = %+v, %v; want base SHA base-aaa111", prs, err)
	}
	got, err := r.worker.Store.ReviewPassFingerprints(ctx, r.card, 1)
	if err != nil {
		t.Fatal(err)
	}
	want := []store.ReviewPassFingerprint{
		{PR: 7, BaseSHA: "base-aaa111", HeadSHA: "aaa111", Path: "auth/session.go", Status: "M", PatchID: "aaa111:auth/session.go"},
		{PR: 7, BaseSHA: "base-aaa111", HeadSHA: "aaa111", Path: "login.go", Status: "M", PatchID: "aaa111:login.go"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fingerprints = %+v\nwant %+v", got, want)
	}
}

// Fingerprints are read before a pass's row is written only when its
// preset's Baseline module reads them (the fingerprints module); under
// legato-v1 they are read once the row is written, so a start refused
// (another loop's PR, a slot taken since the check) runs no git for them.
func TestAPassReadsFingerprintsBeforeItsRowOnlyForABaselineThatReadsThem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		setup  func(*testing.T) reviewed
		before bool
	}{
		{"legato-v1", func(t *testing.T) reviewed { return newReviewed(t, ReviewPassOptions{}) }, false},
		{"fingerprints", newFingerprinted, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := tc.setup(t)
			r.worker.Checkout.Change("aaa111", "login.go", 1, 4)
			var reads, beforeRow int
			r.worker.Checkout.OnFingerprints(func(string) {
				reads++
				if _, err := r.worker.Store.GetHandoffReviewPass(context.Background(), r.card, 1); err != nil {
					beforeRow++
				}
			})
			r.finish(t)
			if reads != 1 || (beforeRow == 1) != tc.before {
				t.Fatalf("reads %d, of them before the row %d; want 1, before: %v", reads, beforeRow, tc.before)
			}
			if got, err := r.worker.Store.ReviewPassFingerprints(context.Background(), r.card, 1); err != nil || len(got) == 0 {
				t.Fatalf("fingerprints = %+v, %v", got, err)
			}
		})
	}
}

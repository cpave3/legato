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

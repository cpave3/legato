package service

import (
	"context"
	"testing"

	"github.com/cpave3/legato/internal/storetest"
)

// The gate on Done fails closed: when the review cannot be read, the move
// is refused, not let through.
func TestRefuseUnansweredReviewRefusesWhenTheReviewCannotBeRead(t *testing.T) {
	t.Parallel()
	db := storetest.New(t)
	ctx := context.Background()
	if _, err := db.DB().ExecContext(ctx, `ALTER TABLE review_loops RENAME TO review_loops_away`); err != nil {
		t.Fatal(err)
	}
	if err := RefuseUnansweredReview(ctx, db, "task-1"); err == nil {
		t.Fatal("Done let through with the review unreadable")
	}
}

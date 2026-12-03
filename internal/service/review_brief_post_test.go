package service

import (
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
)

// A brief's comment says when an outcome came over from an earlier
// revision, and when an item the operator decided on has changed since
// (LEG-775).
func TestABriefCommentSaysWhereAnEarlierOutcomeCameFrom(t *testing.T) {
	view := &ReviewBriefView{Heads: map[string]string{}}
	view.Revision = 3
	items := []ReviewBriefItemView{
		{Kind: BriefKindDecision, Title: "Carried", Outcome: BriefAcknowledged, CarriedRevision: 1},
		{Kind: BriefKindDecision, Title: "Given here", Outcome: BriefAcknowledged},
		{Kind: BriefKindDecision, Title: "Reopened", PriorOutcome: BriefFlagged, PriorRevision: 2},
	}
	body := briefCommentBody("acme/widget", view, items, 12, 12, false)
	for _, want := range []string{
		"_The operator acknowledged it in revision 1._",
		"_The operator acknowledged it._",
		"_The operator flagged it in revision 2; it has changed since._",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the comment lacks %q:\n%s", want, body)
		}
	}
}

// A brief's comment gives an item's recommendation on a line of its own,
// and an item with none has no such line (LEG-778).
func TestABriefCommentGivesAnItemsRecommendation(t *testing.T) {
	view := &ReviewBriefView{Heads: map[string]string{}}
	items := []ReviewBriefItemView{
		{Kind: BriefKindDecision, Title: "With", WhyHuman: "w", Check: "c", Recommendation: "Keep the default, @someone."},
		{Kind: BriefKindDecision, Title: "Without", WhyHuman: "w", Check: "c"},
	}
	body := briefCommentBody("acme/widget", view, items, 12, 12, false)
	if !strings.Contains(body, "**Recommendation:** Keep the default, @\u200bsomeone.\n") || strings.Count(body, "Recommendation:") != 1 {
		t.Fatalf("the comment:\n%s", body)
	}
	if got := briefItemView(store.ReviewBriefItem{Recommendation: "Do it."}); got.Recommendation != "Do it." {
		t.Fatalf("view %+v", got)
	}
}

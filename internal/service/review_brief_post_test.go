package service

import (
	"strings"
	"testing"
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

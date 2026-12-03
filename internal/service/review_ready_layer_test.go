package service

import (
	"strings"
	"testing"
)

// What the ready check makes of one open layer at the head its clean pass
// approved (LEG-777): the loop's own reviews of it, newest pass first, and
// what stands against them.
func TestReadyLayerRefusal(t *testing.T) {
	t.Parallel()
	approve := func(pass int, head string) readyReview {
		return readyReview{Pass: pass, Head: head, Event: ReviewApprove}
	}
	comment := func(pass int, head string) readyReview {
		return readyReview{Pass: pass, Head: head, Event: ReviewComment}
	}
	kept := func(pass int, head string) readyReview { return readyReview{Pass: pass, Head: head, Event: ReviewKept} }
	for _, tc := range []struct {
		name  string
		layer readyLayerFacts
		// refused is "" when the layer counts as approved, else what the
		// refusal must say.
		refused string
	}{
		{name: "the clean pass approved it", layer: readyLayerFacts{Reviews: []readyReview{approve(1, "aaa")}}},
		{name: "a later pass kept its approval", layer: readyLayerFacts{Reviews: []readyReview{kept(2, "aaa"), approve(1, "aaa")}}},
		{
			// A later pass commented on the unchanged layer (a check failed
			// then and has passed since): a COMMENT never withdraws an
			// approval.
			name:  "an earlier APPROVE at the same head stands after a COMMENT",
			layer: readyLayerFacts{Reviews: []readyReview{comment(3, "aaa"), approve(2, "aaa")}},
		},
		{
			name:    "an APPROVE at an earlier head does not count",
			layer:   readyLayerFacts{Reviews: []readyReview{comment(2, "aaa"), approve(1, "old")}},
			refused: "#7 has no approval from legato-reviews at aaa",
		},
		{
			name:    "only COMMENTs at the head",
			layer:   readyLayerFacts{Reviews: []readyReview{comment(2, "aaa"), comment(1, "aaa")}},
			refused: "#7 has no approval from legato-reviews at aaa",
		},
		{
			name:    "a failing counted check holds it, whatever approved it before",
			layer:   readyLayerFacts{Reviews: []readyReview{comment(3, "aaa"), approve(2, "aaa")}, FailingCheck: "ci/stack"},
			refused: "#7's counted check ci/stack fails at aaa",
		},
		{
			name:    "an outsider's clean COMMENT is a withheld approval",
			layer:   readyLayerFacts{Reviews: []readyReview{comment(1, "aaa")}, Outsider: true},
			refused: "#7's approval is withheld: its author is outside the repository",
		},
		{
			// legato-reviews never requests changes; a dismissal is what
			// overrides its APPROVE on GitHub.
			name:    "a dismissed approval",
			layer:   readyLayerFacts{Reviews: []readyReview{approve(1, "aaa")}, Dismissed: true},
			refused: "#7's approval at aaa was dismissed on GitHub",
		},
		{
			name:    "a held approval",
			layer:   readyLayerFacts{Reviews: []readyReview{approve(1, "aaa")}, Held: true},
			refused: "#7's approval is held",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.layer.Number, tc.layer.Head = 7, "aaa"
			got := readyLayerRefusal(tc.layer)
			if tc.refused == "" && got != "" {
				t.Fatalf("refused: %q", got)
			}
			if tc.refused != "" && !strings.Contains(got, tc.refused) {
				t.Fatalf("refusal %q; want it to say %q", got, tc.refused)
			}
			if tc.refused != "" && strings.Contains(got, "withheld or held") {
				t.Fatalf("refusal %q does not say why", got)
			}
		})
	}
}

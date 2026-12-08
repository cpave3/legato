package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/engine/store"
	"github.com/cpave3/legato/internal/service"
)

// The operator's human score (LEG-915): only the operator's web token sets
// one; the Reeve's and an integration's are refused before the handler.

type recordingHumanScorer struct{ set []service.HumanScore }

func (r *recordingHumanScorer) SetHumanScore(_ context.Context, h service.HumanScore) (*store.EvalScore, error) {
	switch h.RunID {
	case "nope":
		return nil, fmt.Errorf("%w: nope", service.ErrTraceRunNotFound)
	case "refused":
		return nil, fmt.Errorf("%w: no such label", service.ErrHumanScoreRefused)
	}
	r.set = append(r.set, h)
	return &store.EvalScore{RunID: h.RunID, ScorerName: h.Scorer, EvalName: h.Eval, Label: h.Label, Status: "scored", By: "human"}, nil
}

// tokenReeve knows one Reeve token.
type tokenReeve struct{ ReeveSessions }

func (tokenReeve) Authenticate(_ context.Context, token string) (service.ReeveIdentity, error) {
	if token == service.ReeveTokenPrefix+"known" {
		return service.ReeveIdentity{TaskID: "reeve-1"}, nil
	}
	return service.ReeveIdentity{}, errors.New("unknown")
}

func humanScoreCall(h http.Handler, runID, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, "/api/workflow-runs/"+runID+"/scores/human", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestOnlyTheOperatorsWebTokenSetsAHumanScore(t *testing.T) {
	t.Parallel()
	srv := New(&mockBoardService{columns: []service.Column{}, cards: map[string][]service.Card{}}, nil, nil, ":0")
	srv.SetAuthToken("web-token")
	srv.SetReeveService(tokenReeve{})
	srv.SetIntegrationAuth(fakeIntegrationAuth{"lgi_all": {Name: "argus", Scopes: []string{service.ScopeOwnerRead, service.ScopeDelegate, service.ScopeAttention}}})
	h := srv.Handler()
	body := `{"eval":"health","scorer":"operator","label":"good"}`
	if got := humanScoreCall(h, "run-1", "web-token", body); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without a scorer: %d", got.Code)
	}
	scorer := &recordingHumanScorer{}
	srv.SetHumanScorer(scorer)

	for _, token := range []string{service.ReeveTokenPrefix + "known", "lgi_all"} {
		if got := humanScoreCall(h, "run-1", token, body); got.Code != http.StatusForbidden {
			t.Errorf("token %s: %d %s; want refused", token, got.Code, got.Body)
		}
	}
	if len(scorer.set) != 0 {
		t.Fatalf("a refused token set %+v", scorer.set)
	}

	got := humanScoreCall(h, "run-1", "web-token", `{"eval":"health","scorer":"operator","step_path":"each/0/record","label":"good"}`)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"label":"good"`) {
		t.Fatalf("the operator: %d %s", got.Code, got.Body)
	}
	if len(scorer.set) != 1 || scorer.set[0] != (service.HumanScore{RunID: "run-1", Eval: "health", Scorer: "operator", StepPath: "each/0/record", Label: "good"}) {
		t.Fatalf("set %+v", scorer.set)
	}
	for runID, want := range map[string]int{"nope": http.StatusNotFound, "refused": http.StatusBadRequest} {
		if got := humanScoreCall(h, runID, "web-token", body); got.Code != want {
			t.Errorf("%s: %d, want %d", runID, got.Code, want)
		}
	}
	if got := humanScoreCall(h, "run-1", "web-token", `{"eval":`); got.Code != http.StatusBadRequest {
		t.Errorf("a body that does not parse: %d", got.Code)
	}
	if info := ClassifyRequest(httptest.NewRequest(http.MethodPut, "/api/workflow-runs/run-1/scores/human", nil)); info.Class != ClassNever || !info.Known {
		t.Errorf("the route is %+v, want never", info)
	}
}

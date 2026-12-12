package server

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// The operator's marks of captured review findings (LEG-1090): as a human
// score, only the operator's web token sets one.

type recordingFindingMarker struct{ set []service.FindingMark }

func (r *recordingFindingMarker) MarkFinding(_ context.Context, m service.FindingMark) (*service.ReviewFinding, error) {
	switch m.RunID {
	case "nope":
		return nil, fmt.Errorf("%w: nope", service.ErrTraceRunNotFound)
	case "refused":
		return nil, fmt.Errorf("%w: no such finding", service.ErrFindingMarkRefused)
	}
	r.set = append(r.set, m)
	return &service.ReviewFinding{StepPath: m.StepPath, Effect: m.Effect, Index: m.Index, Mark: m.Mark}, nil
}

func findingMarkCall(h http.Handler, runID, token, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPut, "/api/workflow-runs/"+runID+"/scores/findings", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestOnlyTheOperatorsWebTokenMarksAFinding(t *testing.T) {
	t.Parallel()
	srv := New(&mockBoardService{columns: []service.Column{}, cards: map[string][]service.Card{}}, nil, nil, ":0")
	srv.SetAuthToken("web-token")
	srv.SetReeveService(tokenReeve{})
	srv.SetIntegrationAuth(fakeIntegrationAuth{"lgi_all": {Name: "argus", Scopes: []string{service.ScopeOwnerRead, service.ScopeDelegate, service.ScopeAttention}}})
	h := srv.Handler()
	body := `{"step_path":"review/0/pass","effect":"github.pr.review:1:m","index":2,"digest":"sha256:d","mark":"real"}`
	if got := findingMarkCall(h, "run-1", "web-token", body); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without a marker: %d", got.Code)
	}
	marker := &recordingFindingMarker{}
	srv.SetFindingMarker(marker)
	for _, token := range []string{service.ReeveTokenPrefix + "known", "lgi_all"} {
		if got := findingMarkCall(h, "run-1", token, body); got.Code != http.StatusForbidden {
			t.Errorf("token %s: %d %s; want refused", token, got.Code, got.Body)
		}
	}
	if len(marker.set) != 0 {
		t.Fatalf("a refused token marked %+v", marker.set)
	}
	got := findingMarkCall(h, "run-1", "web-token", body)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"mark":"real"`) {
		t.Fatalf("the operator: %d %s", got.Code, got.Body)
	}
	want := service.FindingMark{RunID: "run-1", StepPath: "review/0/pass", Effect: "github.pr.review:1:m", Index: 2, Digest: "sha256:d", Mark: "real"}
	if len(marker.set) != 1 || marker.set[0] != want {
		t.Fatalf("set %+v", marker.set)
	}
	for runID, code := range map[string]int{"nope": http.StatusNotFound, "refused": http.StatusBadRequest} {
		if got := findingMarkCall(h, runID, "web-token", body); got.Code != code {
			t.Errorf("%s: %d, want %d", runID, got.Code, code)
		}
	}
	if info := ClassifyRequest(httptest.NewRequest(http.MethodPut, "/api/workflow-runs/run-1/scores/findings", nil)); info.Class != ClassNever || !info.Known {
		t.Errorf("the route is %+v, want never", info)
	}
}

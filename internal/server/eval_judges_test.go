package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// The judge picker reads GET /api/eval-judges: the agent tools whose
// adapters report the Judge capability, each with its blindness.
func TestTheEvalJudgesRouteListsTheToolsThatCanJudge(t *testing.T) {
	t.Parallel()
	srv := NewWithSwarm(nil, nil, nil, "", nil, nil, "")
	if got := agentUIRequest(srv, http.MethodGet, "/api/eval-judges"); got.Code != http.StatusServiceUnavailable {
		t.Errorf("without judges: %d", got.Code)
	}
	srv.SetEvalJudges(func() []service.JudgeTool {
		return []service.JudgeTool{{Agent: "sees-nothing", Blind: "full"}, {Agent: "sees-some", Blind: "partial", Reason: "state_folders_visible"}}
	})
	answer := agentUIRequest(srv, http.MethodGet, "/api/eval-judges")
	var body struct {
		Judges []map[string]string `json:"judges"`
	}
	if answer.Code != http.StatusOK || json.Unmarshal(answer.Body.Bytes(), &body) != nil || len(body.Judges) != 2 {
		t.Fatalf("%d %s", answer.Code, answer.Body.String())
	}
	if j := body.Judges[1]; j["agent"] != "sees-some" || j["blind"] != "partial" || j["reason"] != "state_folders_visible" {
		t.Errorf("partial judge = %v", j)
	}
	if _, has := body.Judges[0]["reason"]; has || body.Judges[0]["blind"] != "full" {
		t.Errorf("full judge = %v", body.Judges[0])
	}
	if got := agentUIRequest(srv, http.MethodPost, "/api/eval-judges"); got.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", got.Code)
	}
}

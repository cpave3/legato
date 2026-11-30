package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/cpave3/legato/internal/service"
)

// Parking lists first, needs the word that came with the list, and refuses
// what it cannot park; the measures are read beside it.
func TestParkAWorkItem(t *testing.T) {
	srv, db := conditionsServer(t)
	engine := service.NewWorkEngine(db, service.WorkEngineOptions{})
	srv.SetWorkItems(engine)
	post := func(task, body string) (int, service.WorkPark) {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/work-items/"+task+"/park", strings.NewReader(body))
		req.SetPathValue("task_id", task)
		srv.workParkHandler()(rec, req)
		var park service.WorkPark
		_ = json.Unmarshal(rec.Body.Bytes(), &park)
		return rec.Code, park
	}
	for _, tc := range []struct {
		task, body string
		want       int
	}{
		{"t2", `{}`, http.StatusBadRequest}, {"t2", `x`, http.StatusBadRequest}, {"away", `{"reason":"why"}`, http.StatusConflict},
		{"none", `{"reason":"why"}`, http.StatusNotFound}, {"t2", `{"reason":"why","confirm":"yes"}`, http.StatusConflict},
	} {
		if got, _ := post(tc.task, tc.body); got != tc.want {
			t.Errorf("%s %s: %d, want %d", tc.task, tc.body, got, tc.want)
		}
	}
	code, listed := post("t2", `{"reason":"Not now"}`)
	if code != http.StatusOK || listed.Parked || listed.Confirm == "" || listed.Stops == nil {
		t.Fatalf("listed: %d %+v", code, listed)
	}
	body, _ := json.Marshal(map[string]string{"reason": "Not now", "confirm": listed.Confirm})
	if code, parked := post("t2", string(body)); code != http.StatusOK || !parked.Parked {
		t.Fatalf("parked: %d %+v", code, parked)
	}
	if parks, err := db.ListWorkParks(context.Background(), []string{"t2"}); err != nil || len(parks) != 1 || parks[0].Reason != "Not now" {
		t.Errorf("kept %+v, %v", parks, err)
	}

	rec := httptest.NewRecorder()
	srv.workMeasuresHandler()(rec, httptest.NewRequest(http.MethodGet, "/api/work-items/measures?days=1000", nil))
	var measures service.WorkMeasures
	if err := json.Unmarshal(rec.Body.Bytes(), &measures); err != nil || rec.Code != http.StatusOK || measures.Days != service.WorkMeasureDaysMost {
		t.Errorf("measures: %d %+v, %v", rec.Code, measures, err)
	}
}

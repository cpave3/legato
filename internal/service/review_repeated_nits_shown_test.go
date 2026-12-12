package service

import (
	"reflect"
	"testing"
)

// The run page and Shipping list a pass's repeated nits under it, each
// with the earlier finding it repeats; they count in no pass's findings
// (LEG-1101).
func TestAPassListsItsRepeatedNits(t *testing.T) {
	t.Parallel()
	f, loop := passGivenFixture(t)
	f.exec(`INSERT INTO review_loop_findings (loop_id, id, pass, pr, severity, title, body, path, line, start_line, status)
		VALUES (?, 'f-1', 1, 7, 'nit', 'Name the retry', 'b', 'login.go', 20, 12, 'open')`, loop)
	f.exec(`INSERT INTO review_loop_findings (loop_id, id, pass, pr, severity, title, body, path, line, start_line, status, repeats)
		VALUES (?, 'f-2', 2, 7, 'nit', 'Name the retry again', 'b', 'login.go', 20, 10, 'repeated', 'f-1')`, loop)
	got := f.shipping()[loop].Passes
	if got[0].Findings != 1 || got[0].Repeated != nil {
		t.Errorf("pass 1: %+v", got[0])
	}
	want := []ReviewRepeatedNitView{{PR: 7, Title: "Name the retry again", Path: "login.go", StartLine: 10, Line: 20,
		Repeats: "f-1", RepeatsPass: 1, RepeatsTitle: "Name the retry"}}
	if got[1].Findings != 0 || !reflect.DeepEqual(got[1].Repeated, want) {
		t.Errorf("pass 2: findings %d, repeated %+v; want %+v", got[1].Findings, got[1].Repeated, want)
	}
}
